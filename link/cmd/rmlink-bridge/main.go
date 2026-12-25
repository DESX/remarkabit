// rmlink-bridge runs on the mini-PC behind a Cloudflare Tunnel. The tablet's
// agent dials in to /ws; local tools (rmctl) drive it over a Unix socket that
// is never exposed through the tunnel.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"remarkabit/link/internal/tabs"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"remarkabit/link/internal/secure"
	"remarkabit/link/internal/wire"
)

type agent struct {
	conn   *wire.Conn
	keyID  string
	since  time.Time
	remote string
	hello  json.RawMessage
}

type bridge struct {
	keyDir string

	mu      sync.Mutex
	keys    []secure.Key
	cur     *agent
	pending map[string]chan wire.Msg
	changed chan struct{} // closed and replaced whenever cur changes
}

func (b *bridge) loadKeys() error {
	ents, err := os.ReadDir(b.keyDir)
	if err != nil {
		return err
	}
	var keys []secure.Key
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".key") {
			continue
		}
		k, err := secure.LoadKey(filepath.Join(b.keyDir, e.Name()))
		if err != nil {
			return err
		}
		keys = append(keys, k)
	}
	b.mu.Lock()
	b.keys = keys
	cur := b.cur
	b.mu.Unlock()
	// A connected tablet whose key is gone is cut off at once.
	if cur != nil && cur.conn != nil && !hasKey(keys, cur.keyID) {
		log.Printf("key %s no longer accepted: closing the connection from %s", cur.keyID, cur.remote)
		cur.conn.Close()
	}
	if len(keys) == 0 {
		return fmt.Errorf("no *.key files in %s: no tablet is accepted (rmctl keygen, then scripts/link-provision.sh over USB)", b.keyDir)
	}
	return nil
}

func hasKey(keys []secure.Key, id string) bool {
	for _, k := range keys {
		if k.ID() == id {
			return true
		}
	}
	return false
}

// revoke stops accepting every key now (a lost or stolen tablet): the key
// files move to keys/revoked/, and the connection, if any, is closed. The
// tablet can be paired again only over USB (rmctl keygen, link-provision.sh).
func (b *bridge) revoke() (int, error) {
	dir := filepath.Join(b.keyDir, "revoked")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	ents, err := os.ReadDir(b.keyDir)
	if err != nil {
		return 0, err
	}
	n := 0
	stamp := time.Now().Format("20060102-150405")
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".key") {
			continue
		}
		if err := os.Rename(filepath.Join(b.keyDir, e.Name()), filepath.Join(dir, e.Name()+"."+stamp)); err != nil {
			return n, err
		}
		n++
	}
	b.loadKeys() // now none: closes the connection
	b.mu.Lock()
	cur := b.cur
	b.mu.Unlock()
	if cur != nil && cur.conn != nil {
		cur.conn.Close()
	}
	log.Printf("revoked %d key(s): no tablet is accepted now", n)
	return n, nil
}

func (b *bridge) keysSnapshot() []secure.Key {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]secure.Key(nil), b.keys...)
}

func (b *bridge) setAgent(a *agent) {
	b.mu.Lock()
	old := b.cur
	b.cur = a
	close(b.changed)
	b.changed = make(chan struct{})
	b.mu.Unlock()
	if old != nil && old != a {
		old.conn.Close()
	}
}

func (b *bridge) handleWS(w http.ResponseWriter, r *http.Request) {
	keys := b.keysSnapshot()
	remote := r.Header.Get("Cf-Connecting-Ip")
	if remote == "" {
		remote = r.RemoteAddr
	}
	c, ki, hello, err := wire.Accept(w, r, keys)
	if err != nil {
		log.Printf("rejected connection from %s: %v", remote, err)
		return
	}
	a := &agent{conn: c, keyID: keys[ki].ID(), since: time.Now(), remote: remote, hello: hello.Data}
	log.Printf("agent connected from %s (key %s) %s", remote, a.keyID, hello.Data)
	b.setAgent(a)
	for {
		m, err := c.Recv()
		if err != nil {
			log.Printf("agent from %s disconnected: %v", remote, err)
			break
		}
		b.mu.Lock()
		ch := b.pending[m.ID]
		delete(b.pending, m.ID)
		b.mu.Unlock()
		if ch != nil {
			ch <- m
			continue
		}
		if isAppCall(m) {
			go b.handleApp(c, m)
		} else if strings.HasPrefix(m.Type, "app.") && time.Since(lastStray) > time.Minute {
			lastStray = time.Now()
			log.Printf("dropped a stray %s reply from the agent (ok %v, %q)", m.Type, m.OK, m.Error)
		}
	}
	c.Close()
	b.mu.Lock()
	if b.cur == a {
		b.cur = nil
		close(b.changed)
		b.changed = make(chan struct{})
	}
	b.mu.Unlock()
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var errNoAgent = errors.New("tablet is not connected")

func (b *bridge) call(ctx context.Context, m wire.Msg) (wire.Msg, error) {
	m.ID = newID()
	ch := make(chan wire.Msg, 1)
	b.mu.Lock()
	a := b.cur
	if a == nil {
		b.mu.Unlock()
		return wire.Msg{}, errNoAgent
	}
	b.pending[m.ID] = ch
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.pending, m.ID); b.mu.Unlock() }()
	if err := a.conn.Send(m); err != nil {
		return wire.Msg{}, err
	}
	select {
	case r := <-ch:
		return r, nil
	case <-a.conn.Done():
		return wire.Msg{}, errors.New("tablet disconnected before replying")
	case <-ctx.Done():
		return wire.Msg{}, ctx.Err()
	}
}

// waitForKey waits until an agent authenticated with key id is connected.
func (b *bridge) waitForKey(ctx context.Context, id string) error {
	for {
		b.mu.Lock()
		ok := b.cur != nil && b.cur.keyID == id
		ch := b.changed
		b.mu.Unlock()
		if ok {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// rotate: new key -> accepted by the bridge -> sent to the tablet over the
// current encrypted session -> tablet reconnects with it -> old keys deleted.
func (b *bridge) rotate(ctx context.Context) (map[string]any, error) {
	nk, err := secure.NewKey()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(b.keyDir, nk.ID()+".key")
	if err := secure.SaveKey(path, nk); err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.keys = append(b.keys, nk)
	b.mu.Unlock()
	r, err := b.call(ctx, wire.Msg{Type: "set_key", Blob: nk[:]})
	if err == nil && !r.OK {
		err = errors.New(r.Error)
	}
	if err != nil {
		return nil, fmt.Errorf("tablet did not take the new key (old key still valid, new key %s kept): %w", nk.ID(), err)
	}
	wctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := b.waitForKey(wctx, nk.ID()); err != nil {
		return nil, fmt.Errorf("tablet stored key %s but has not reconnected with it yet; old key still valid: %w", nk.ID(), err)
	}
	var removed []string
	ents, _ := os.ReadDir(b.keyDir)
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".key") && e.Name() != nk.ID()+".key" {
			os.Remove(filepath.Join(b.keyDir, e.Name()))
			removed = append(removed, strings.TrimSuffix(e.Name(), ".key"))
		}
	}
	b.mu.Lock()
	b.keys = []secure.Key{nk}
	b.mu.Unlock()
	sort.Strings(removed)
	return map[string]any{"new_key": nk.ID(), "removed": removed}, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (b *bridge) control() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		var ids []string
		for _, k := range b.keys {
			ids = append(ids, k.ID())
		}
		st := map[string]any{"connected": b.cur != nil, "accepted_keys": ids}
		if a := b.cur; a != nil {
			st["since"] = a.since.Format(time.RFC3339)
			st["remote"] = a.remote
			st["key"] = a.keyID
			st["hello"] = a.hello
		}
		writeJSON(w, 200, st)
	})
	mux.HandleFunc("/call", func(w http.ResponseWriter, r *http.Request) {
		var m wire.Msg
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, wire.MaxFrame)).Decode(&m); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		timeout := 60 * time.Second
		if s, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && s > 0 {
			timeout = time.Duration(s) * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		reply, err := b.call(ctx, m)
		if err != nil {
			writeJSON(w, 502, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, reply)
	})
	mux.HandleFunc("/rotate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]string{"error": "POST only"})
			return
		}
		res, err := b.rotate(r.Context())
		if err != nil {
			writeJSON(w, 502, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, res)
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]string{"error": "POST only"})
			return
		}
		n, err := b.revoke()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"revoked": n, "accepted": 0})
	})
	mux.HandleFunc("/reload-keys", func(w http.ResponseWriter, r *http.Request) {
		if err := b.loadKeys(); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"keys": len(b.keysSnapshot())})
	})
	return mux
}

func main() {
	home, _ := os.UserHomeDir()
	cfg := filepath.Join(home, ".config", "remarkabit")
	listen := flag.String("listen", "127.0.0.1:8895", "public listener (the tunnel's origin)")
	keyDir := flag.String("keys", filepath.Join(cfg, "keys"), "directory of accepted *.key files")
	sock := flag.String("control", filepath.Join(cfg, "bridge.sock"), "local control socket")
	flag.StringVar(&reviewDir, "reviews", reviewDir, "directory of reviews (*.md) for the review sheet")
	flag.StringVar(&decisionDir, "decisions", decisionDir, "directory the review sheet's decisions are written to")
	flag.Parse()

	b := &bridge{keyDir: *keyDir, pending: map[string]chan wire.Msg{}, changed: make(chan struct{})}
	if err := b.loadKeys(); err != nil {
		log.Print(err) // keep running: the control socket still works, and no tablet gets in
	}
	go pruneDaily()

	os.Remove(*sock)
	old := syscallUmask(0o177)
	ln, err := net.Listen("unix", *sock)
	syscallUmask(old)
	if err != nil {
		log.Fatal(err)
	}
	go func() { log.Fatal(http.Serve(ln, b.control())) }()

	pub := http.NewServeMux()
	pub.HandleFunc("/ws", b.handleWS)
	pub.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	srv := &http.Server{Addr: *listen, Handler: pub, ReadHeaderTimeout: 10 * time.Second}
	tabs.KeepFailedScreen(filepath.Join(cfg, "send-failed.screen"))
	log.Printf("rmlink-bridge on %s, control %s, %d key(s)", *listen, *sock, len(b.keysSnapshot()))
	log.Fatal(srv.ListenAndServe())
}

var lastStray time.Time

// isAppCall: m is an app's call from the tablet, not a reply. A reply (the
// agent answering one of ours late, or answering our reply to a call it had
// given up on as an unknown command) must never be answered: the two sides
// would bounce it back and forth for ever. App calls always carry data.
func isAppCall(m wire.Msg) bool {
	return strings.HasPrefix(m.Type, "app.") && !m.OK && m.Error == "" && len(m.Data) > 0
}
