// Package secure holds remarkabit's link cryptography.
//
// One long-term shared secret (32 random bytes, hex in a key file) is never
// sent anywhere. From it we derive, with HMAC-SHA256 as a PRF:
//
//   - an auth token, sent in the Authorization header over TLS and compared in
//     constant time by the bridge. Cloudflare terminates TLS, so it can see this
//     token; on its own the token only opens a WebSocket that cannot do anything.
//   - an encryption key, from which each connection derives a fresh session key
//     using a client nonce (header) and a server nonce (first message).
//
// Every frame is AES-256-GCM sealed with the session key and a per-direction
// sequence number as nonce, so frames cannot be read, forged, reordered or
// replayed (within or across sessions) by anything between the two ends.
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const KeySize = 32

type Key [KeySize]byte

func NewKey() (Key, error) {
	var k Key
	_, err := rand.Read(k[:])
	return k, err
}

func prf(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

// ID is a short public identifier for a key (safe to log).
func (k Key) ID() string { return hex.EncodeToString(prf(k[:], []byte("remarkabit/v1/id"))[:4]) }

// AuthToken is what the client sends in the Authorization header.
func (k Key) AuthToken() string {
	return hex.EncodeToString(prf(k[:], []byte("remarkabit/v1/auth")))
}

func (k Key) encKey() []byte { return prf(k[:], []byte("remarkabit/v1/enc")) }

func (k Key) Hex() string { return hex.EncodeToString(k[:]) }

func ParseKey(s string) (Key, error) {
	var k Key
	b, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != KeySize {
		return k, errors.New("key must be 64 hex characters")
	}
	copy(k[:], b)
	return k, nil
}

func LoadKey(path string) (Key, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Key{}, err
	}
	k, err := ParseKey(string(b))
	if err != nil {
		return Key{}, fmt.Errorf("%s: %w", path, err)
	}
	return k, nil
}

// SaveKey writes the key atomically with mode 0600.
func SaveKey(path string, k Key) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(k.Hex()+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// MatchToken returns the index of the key whose auth token equals tok, or -1.
// Every key is compared, in constant time, whatever the outcome.
func MatchToken(keys []Key, tok string) int {
	got, err := hex.DecodeString(tok)
	if err != nil || len(got) != sha256.Size {
		return -1
	}
	match := -1
	for i, k := range keys {
		want, _ := hex.DecodeString(k.AuthToken())
		if subtle.ConstantTimeCompare(got, want) == 1 {
			match = i
		}
	}
	return match
}

func Nonce() ([]byte, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return b, err
}

// Direction of a frame; each side seals with its own and opens with the other.
const (
	ClientToServer byte = 'C'
	ServerToClient byte = 'S'
)

var aad = []byte("remarkabit/v1/frame")

// Session seals outgoing frames and opens incoming ones for one connection.
type Session struct {
	aead          cipher.AEAD
	send, recv    byte
	sendSeq, next uint64
}

// NewSession derives the session key. isServer picks the directions.
func NewSession(k Key, clientNonce, serverNonce []byte, isServer bool) (*Session, error) {
	if len(clientNonce) != 32 || len(serverNonce) != 32 {
		return nil, errors.New("bad nonce length")
	}
	sk := prf(k.encKey(), []byte("session"), clientNonce, serverNonce)
	block, err := aes.NewCipher(sk)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &Session{aead: aead, send: ClientToServer, recv: ServerToClient}
	if isServer {
		s.send, s.recv = ServerToClient, ClientToServer
	}
	return s, nil
}

func nonceFor(dir byte, seq uint64) []byte {
	n := make([]byte, 12)
	n[0] = dir
	binary.BigEndian.PutUint64(n[4:], seq)
	return n
}

// Seal returns seq(8) || ciphertext. Not safe for concurrent use.
func (s *Session) Seal(plain []byte) []byte {
	seq := s.sendSeq
	s.sendSeq++
	out := make([]byte, 8, 8+len(plain)+s.aead.Overhead())
	binary.BigEndian.PutUint64(out, seq)
	return s.aead.Seal(out, nonceFor(s.send, seq), plain, aad)
}

// Open checks the frame's sequence number (must be exactly the next one) and
// authenticity, and returns the plaintext. Not safe for concurrent use.
func (s *Session) Open(frame []byte) ([]byte, error) {
	if len(frame) < 8+s.aead.Overhead() {
		return nil, errors.New("short frame")
	}
	seq := binary.BigEndian.Uint64(frame)
	if seq != s.next {
		return nil, fmt.Errorf("out-of-order frame %d, want %d", seq, s.next)
	}
	plain, err := s.aead.Open(nil, nonceFor(s.recv, seq), frame[8:], aad)
	if err != nil {
		return nil, errors.New("frame failed authentication")
	}
	s.next++
	return plain, nil
}
