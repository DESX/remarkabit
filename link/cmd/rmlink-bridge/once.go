package main

// Request ids (rid) from the apps: a retried chat.send, diagram.ask or
// diagram.edit with the same rid returns the first call's result instead of
// typing or applying it again (review finding 7). A call still running is
// waited for. A call that failed is forgotten, so a retry tries again: every
// failure of these calls happens before anything was typed or saved.

import (
	"errors"
	"sync"
	"time"
)

type onceEntry struct {
	done chan struct{}
	val  any
	err  error
	at   time.Time
}

var onceCalls struct {
	mu sync.Mutex
	m  map[string]*onceEntry
}

const onceKeep = 30 * time.Minute

// once runs f for (kind, rid) at most once while it succeeds; an empty rid
// always runs f.
func once(kind, rid string, f func() (any, error)) (any, error) {
	if rid == "" {
		return f()
	}
	if len(rid) > 64 {
		return nil, errors.New("rid too long")
	}
	key := kind + "\x00" + rid
	onceCalls.mu.Lock()
	if onceCalls.m == nil {
		onceCalls.m = map[string]*onceEntry{}
	}
	for k, e := range onceCalls.m {
		select {
		case <-e.done:
			if time.Since(e.at) > onceKeep {
				delete(onceCalls.m, k)
			}
		default:
		}
	}
	if e, ok := onceCalls.m[key]; ok {
		onceCalls.mu.Unlock()
		<-e.done
		return e.val, e.err
	}
	e := &onceEntry{done: make(chan struct{}), at: time.Now()}
	onceCalls.m[key] = e
	onceCalls.mu.Unlock()
	e.val, e.err = f()
	e.at = time.Now()
	if e.err != nil {
		onceCalls.mu.Lock()
		delete(onceCalls.m, key)
		onceCalls.mu.Unlock()
	}
	close(e.done)
	return e.val, e.err
}
