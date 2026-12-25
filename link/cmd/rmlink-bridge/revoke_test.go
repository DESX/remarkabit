package main

import (
	"os"
	"path/filepath"
	"testing"

	"remarkabit/link/internal/secure"
	"remarkabit/link/internal/wire"
)

func TestRevokeAndReload(t *testing.T) {
	d := t.TempDir()
	k, _ := secure.NewKey()
	secure.SaveKey(filepath.Join(d, k.ID()+".key"), k)
	b := &bridge{keyDir: d, pending: map[string]chan wire.Msg{}, changed: make(chan struct{})}
	if err := b.loadKeys(); err != nil || len(b.keysSnapshot()) != 1 {
		t.Fatal(err)
	}
	// The only key deleted: reload accepts none (it used to keep the old one).
	os.Remove(filepath.Join(d, k.ID()+".key"))
	b.loadKeys()
	if n := len(b.keysSnapshot()); n != 0 {
		t.Errorf("still accepting %d key(s)", n)
	}
	k2, _ := secure.NewKey()
	secure.SaveKey(filepath.Join(d, k2.ID()+".key"), k2)
	b.loadKeys()
	n, err := b.revoke()
	if err != nil || n != 1 || len(b.keysSnapshot()) != 0 {
		t.Fatalf("revoke: %d %v, accepting %d", n, err, len(b.keysSnapshot()))
	}
	if m, _ := filepath.Glob(filepath.Join(d, "revoked", k2.ID()+".key.*")); len(m) != 1 {
		t.Error("revoked key not kept aside")
	}
}
