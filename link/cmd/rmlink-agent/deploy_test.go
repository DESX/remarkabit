package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func bundleOf(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

func withApps(t *testing.T) string {
	dir := t.TempDir()
	old := *appsRoot
	*appsRoot = dir
	t.Cleanup(func() { *appsRoot = old })
	return dir
}

func read(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func entries(t *testing.T, dir string) []string {
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func testDeployReplaces(t *testing.T) {
	root := withApps(t)
	if err := deploy("maze", bundleOf(t, map[string]string{"manifest.json": "{}", "ui/main.qml": "v1"})); err != nil {
		t.Fatal(err)
	}
	if err := deploy("maze", bundleOf(t, map[string]string{"manifest.json": "{}", "ui/main.qml": "v2", "ui/new.qml": "n"})); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(root, "maze/ui/main.qml")) != "v2" || read(t, filepath.Join(root, "maze/ui/new.qml")) != "n" {
		t.Fatal("not replaced")
	}
	if got := entries(t, root); len(got) != 1 || got[0] != "maze" {
		t.Fatalf("leftovers: %v", got)
	}
	if fi, _ := os.Stat(filepath.Join(root, "maze")); fi.Mode().Perm() != 0o755 {
		t.Fatalf("app dir mode %v", fi.Mode().Perm())
	}
}

func TestDeployAtomicSwap(t *testing.T) {
	swaps := 0
	exchangeDirs = func(a, b string) error { swaps++; return exchange(a, b) }
	defer func() { exchangeDirs = exchange }()
	if err := exchange(t.TempDir(), t.TempDir()); err != nil {
		t.Skipf("no RENAME_EXCHANGE on this filesystem: %v", err)
	}
	testDeployReplaces(t)
	if swaps != 1 {
		t.Fatalf("swaps %d", swaps)
	}
}

func TestDeployFallbackWithoutExchange(t *testing.T) {
	exchangeDirs = func(a, b string) error { return syscall.ENOSYS }
	defer func() { exchangeDirs = exchange }()
	testDeployReplaces(t)
}

func TestDeployBadBundleKeepsOldApp(t *testing.T) {
	root := withApps(t)
	if err := deploy("maze", bundleOf(t, map[string]string{"manifest.json": "{}", "ui/main.qml": "v1"})); err != nil {
		t.Fatal(err)
	}
	if err := deploy("maze", bundleOf(t, map[string]string{"ui/main.qml": "v2"})); err == nil {
		t.Fatal("bundle without manifest accepted")
	}
	if err := deploy("maze", []byte("not gzip")); err == nil {
		t.Fatal("garbage accepted")
	}
	if read(t, filepath.Join(root, "maze/ui/main.qml")) != "v1" {
		t.Fatal("old app damaged by a failed deploy")
	}
	if got := entries(t, root); len(got) != 1 {
		t.Fatalf("leftovers: %v", got)
	}
}

// A power cut in the fallback path, between moving the old app aside and
// moving the new one in: the old app comes back, and half-extracted temp dirs go.
func TestRecoverAfterPowerCut(t *testing.T) {
	root := withApps(t)
	os.MkdirAll(filepath.Join(root, ".old-maze/ui"), 0o755)
	os.WriteFile(filepath.Join(root, ".old-maze/ui/main.qml"), []byte("old"), 0o644)
	os.MkdirAll(filepath.Join(root, ".incoming-maze-123/ui"), 0o755)
	os.WriteFile(filepath.Join(root, ".incoming-maze-123/ui/main.qml"), []byte("half"), 0o644)
	// Both present (cut after the new one arrived): the old copy is dropped.
	os.MkdirAll(filepath.Join(root, "chat"), 0o755)
	os.WriteFile(filepath.Join(root, "chat/x"), []byte("new"), 0o644)
	os.MkdirAll(filepath.Join(root, ".old-chat"), 0o755)
	recoverApps(root)
	if read(t, filepath.Join(root, "maze/ui/main.qml")) != "old" {
		t.Fatal("old app not restored")
	}
	if read(t, filepath.Join(root, "chat/x")) != "new" {
		t.Fatal("new app touched")
	}
	got := entries(t, root)
	if len(got) != 2 || got[0] != "chat" || got[1] != "maze" {
		t.Fatalf("after recovery: %v", got)
	}
}
