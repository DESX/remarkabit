package wire

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
)

// Calls matches replies to requests on a Conn, so either end can make calls
// while also serving the other end's. Request IDs are random, so a reader can
// tell a reply (its ID is pending here) from a new request.
type Calls struct {
	mu      sync.Mutex
	pending map[string]chan Msg
}

func NewID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Call sends m with a fresh ID and waits for the reply.
func (cs *Calls) Call(ctx context.Context, c *Conn, m Msg) (Msg, error) {
	m.ID = NewID()
	ch := make(chan Msg, 1)
	cs.mu.Lock()
	if cs.pending == nil {
		cs.pending = map[string]chan Msg{}
	}
	cs.pending[m.ID] = ch
	cs.mu.Unlock()
	defer func() { cs.mu.Lock(); delete(cs.pending, m.ID); cs.mu.Unlock() }()
	if err := c.Send(m); err != nil {
		return Msg{}, err
	}
	select {
	case r := <-ch:
		return r, nil
	case <-c.Done():
		return Msg{}, errors.New("connection closed before the reply")
	case <-ctx.Done():
		return Msg{}, ctx.Err()
	}
}

// Deliver hands m to the call waiting for it; false if m is not a reply.
func (cs *Calls) Deliver(m Msg) bool {
	cs.mu.Lock()
	ch := cs.pending[m.ID]
	delete(cs.pending, m.ID)
	cs.mu.Unlock()
	if ch == nil {
		return false
	}
	ch <- m
	return true
}
