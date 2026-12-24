package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func tgz(t *testing.T, entries ...*tar.Header) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size = 1
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte("x"))
		}
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

func TestExtractRefusesEscapes(t *testing.T) {
	bad := map[string]*tar.Header{
		"dotdot":   {Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644},
		"nested":   {Name: "ui/../../evil", Typeflag: tar.TypeReg, Mode: 0o644},
		"absolute": {Name: "/tmp/evil", Typeflag: tar.TypeReg, Mode: 0o644},
		"symlink":  {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc"},
		"hardlink": {Name: "hl", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"},
	}
	for name, h := range bad {
		parent := t.TempDir()
		dir := filepath.Join(parent, "app")
		os.Mkdir(dir, 0o755)
		if err := extract(tgz(t, h), dir); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Stat(filepath.Join(parent, "evil")); err == nil {
			t.Errorf("%s: wrote outside the target", name)
		}
	}
	dir := t.TempDir()
	ok := tgz(t, &tar.Header{Name: "ui", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "ui/main.qml", Typeflag: tar.TypeReg, Mode: 0o644})
	if err := extract(ok, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ui/main.qml")); err != nil {
		t.Fatal(err)
	}
}
