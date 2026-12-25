package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrune(t *testing.T) {
	d := t.TempDir()
	now := time.Now()
	mk := func(name string, age time.Duration) string {
		p := filepath.Join(d, name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte("x"), 0o600)
		os.Chtimes(p, now.Add(-age), now.Add(-age))
		return p
	}
	old := mk("a/old.png", 40*24*time.Hour)
	fresh := mk("a/new.png", time.Hour)
	for i := 0; i < 5; i++ {
		mk(fmt.Sprintf("b/%d.json", i), time.Duration(i)*time.Hour)
	}
	n := prune([]pruneRule{{filepath.Join(d, "a", "*.png"), 30 * 24 * time.Hour, 0}, {filepath.Join(d, "b", "*"), 0, 3}}, now)
	if n != 3 {
		t.Errorf("removed %d", n)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("old kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("fresh removed")
	}
	for i := 0; i < 5; i++ {
		_, err := os.Stat(filepath.Join(d, "b", fmt.Sprintf("%d.json", i)))
		if (err == nil) != (i < 3) {
			t.Errorf("b/%d.json: %v", i, err)
		}
	}
}
