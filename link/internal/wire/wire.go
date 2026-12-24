// Package wire is the remarkabit link protocol over a WebSocket.
//
// Handshake:
//  1. Client connects with headers
//     Authorization: Bearer <hex auth token>   (derived from the shared key)
//     X-Rmlink-Nonce: <hex 32-byte client nonce>
//     The server checks the token in constant time before upgrading.
//  2. Server sends one plaintext text message {"v":1,"server_nonce":"<hex>"}.
//  3. Both derive the session key. Every further message is a binary frame
//     sealed by secure.Session, carrying a JSON Msg.
//  4. The client's first sealed message must be {"type":"hello"}; until it
//     arrives the server treats the connection as unauthenticated.
package wire

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"remarkabit/link/internal/secure"
)

const (
	Version      = 1
	MaxFrame     = 64 << 20
	PingInterval = 25 * time.Second // Cloudflare drops idle WebSockets after ~100 s
	ReadTimeout  = 75 * time.Second
	NonceHeader  = "X-Rmlink-Nonce"
)

type Msg struct {
	Type  string          `json:"type"`
	ID    string          `json:"id,omitempty"`
	OK    bool            `json:"ok,omitempty"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Blob  []byte          `json:"blob,omitempty"`
}

type serverHello struct {
	V           int    `json:"v"`
	ServerNonce string `json:"server_nonce"`
}

type Conn struct {
	ws    *websocket.Conn
	sess  *secure.Session
	wmu   sync.Mutex
	rmu   sync.Mutex
	done  chan struct{}
	close sync.Once
}

func newConn(ws *websocket.Conn, s *secure.Session) *Conn {
	c := &Conn{ws: ws, sess: s, done: make(chan struct{})}
	ws.SetReadLimit(MaxFrame)
	ws.SetReadDeadline(time.Now().Add(ReadTimeout))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(ReadTimeout)) })
	go c.keepalive()
	return c
}

func (c *Conn) keepalive() {
	t := time.NewTicker(PingInterval)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)); err != nil {
				c.Close()
				return
			}
		}
	}
}

func (c *Conn) Send(m Msg) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.ws.SetWriteDeadline(time.Now().Add(60 * time.Second))
	return c.ws.WriteMessage(websocket.BinaryMessage, c.sess.Seal(b))
}

// Recv returns the next message. Any frame that fails authentication or
// arrives out of order is fatal for the connection.
func (c *Conn) Recv() (Msg, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	kind, frame, err := c.ws.ReadMessage()
	if err != nil {
		return Msg{}, err
	}
	c.ws.SetReadDeadline(time.Now().Add(ReadTimeout))
	if kind != websocket.BinaryMessage {
		c.Close()
		return Msg{}, errors.New("unexpected non-binary frame")
	}
	plain, err := c.sess.Open(frame)
	if err != nil {
		c.Close()
		return Msg{}, err
	}
	var m Msg
	if err := json.Unmarshal(plain, &m); err != nil {
		c.Close()
		return Msg{}, err
	}
	return m, nil
}

func (c *Conn) Close() error {
	c.close.Do(func() { close(c.done) })
	return c.ws.Close()
}

func (c *Conn) Done() <-chan struct{} { return c.done }

// Dial connects as the client (the tablet) and completes the handshake,
// including sending hello with the given data.
func Dial(ctx context.Context, url string, k secure.Key, hello any) (*Conn, error) {
	cn, err := secure.Nonce()
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+k.AuthToken())
	h.Set(NonceHeader, hex.EncodeToString(cn))
	d := websocket.Dialer{HandshakeTimeout: 20 * time.Second}
	ws, resp, err := d.DialContext(ctx, url, h)
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("dial: %w (HTTP %d)", err, resp.StatusCode)
		}
		return nil, fmt.Errorf("dial: %w", err)
	}
	ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	var sh serverHello
	if err := ws.ReadJSON(&sh); err != nil {
		ws.Close()
		return nil, fmt.Errorf("server hello: %w", err)
	}
	sn, err := hex.DecodeString(sh.ServerNonce)
	if err != nil || sh.V != Version {
		ws.Close()
		return nil, errors.New("bad server hello")
	}
	s, err := secure.NewSession(k, cn, sn, false)
	if err != nil {
		ws.Close()
		return nil, err
	}
	c := newConn(ws, s)
	data, _ := json.Marshal(hello)
	if err := c.Send(Msg{Type: "hello", Data: data}); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  32 << 10,
	WriteBufferSize: 32 << 10,
	// The tablet agent is not a browser; there is no Origin to check.
	CheckOrigin: func(*http.Request) bool { return true },
}

// Accept authenticates and upgrades a request, completes the handshake and
// waits for the client's sealed hello. It returns the index of the key used.
// On failure it has already written an HTTP error (or closed the socket).
func Accept(w http.ResponseWriter, r *http.Request, keys []secure.Key) (*Conn, int, Msg, error) {
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	ki := -1
	if len(auth) > len(prefix) && auth[:len(prefix)] == prefix {
		ki = secure.MatchToken(keys, auth[len(prefix):])
	}
	cn, nerr := hex.DecodeString(r.Header.Get(NonceHeader))
	if ki < 0 || nerr != nil || len(cn) != 32 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, -1, Msg{}, errors.New("bad credentials")
	}
	sn, err := secure.Nonce()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, -1, Msg{}, err
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return nil, -1, Msg{}, err
	}
	if err := ws.WriteJSON(serverHello{V: Version, ServerNonce: hex.EncodeToString(sn)}); err != nil {
		ws.Close()
		return nil, -1, Msg{}, err
	}
	s, err := secure.NewSession(keys[ki], cn, sn, true)
	if err != nil {
		ws.Close()
		return nil, -1, Msg{}, err
	}
	c := newConn(ws, s)
	ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	hello, err := c.Recv()
	if err != nil || hello.Type != "hello" {
		c.Close()
		return nil, -1, Msg{}, fmt.Errorf("no valid hello: %v", err)
	}
	return c, ki, hello, nil
}
