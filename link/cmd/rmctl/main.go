// rmctl drives the tablet through the local rmlink-bridge.
//
//	rmctl keygen               create the first shared key (if none)
//	rmctl status | ping        connection state / round trip through Cloudflare
//	rmctl deploy <dir> [name]  send an app bundle (e.g. build/maze)
//	rmctl restart              restart the reMarkable UI with xovi
//	rmctl logs [lines]         xochitl log
//	rmctl rotate               new key, pushed over the encrypted link
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"remarkabit/link/internal/secure"
	"remarkabit/link/internal/wire"
)

var cfgDir = func() string { h, _ := os.UserHomeDir(); return filepath.Join(h, ".config", "remarkabit") }()

func client() *http.Client {
	sock := filepath.Join(cfgDir, "bridge.sock")
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}, Timeout: 5 * time.Minute}
}

func die(f string, a ...any) { fmt.Fprintf(os.Stderr, "rmctl: "+f+"\n", a...); os.Exit(1) }

func do(method, path string, body any) map[string]any {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, "http://bridge"+path, r)
	resp, err := client().Do(req)
	if err != nil {
		die("bridge not reachable (is remarkabit-bridge.service running?): %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 {
		die("%v", out["error"])
	}
	return out
}

func call(m wire.Msg, timeout int) map[string]any {
	out := do("POST", "/call?timeout="+strconv.Itoa(timeout), m)
	if ok, _ := out["ok"].(bool); !ok {
		die("tablet: %v", out["error"])
	}
	d, _ := out["data"].(map[string]any)
	return d
}

func show(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

func bundle(dir string) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("%s: only files and directories can be deployed", p)
		}
		h, _ := tar.FileInfoHeader(info, "")
		h.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(tw, f)
			return err
		}
		return nil
	})
	if err != nil {
		die("%v", err)
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

func main() {
	if len(os.Args) < 2 {
		die("usage: rmctl keygen|status|ping|deploy <dir> [name]|restart|logs [n]|rotate|revoke")
	}
	switch os.Args[1] {
	case "keygen":
		dir := filepath.Join(cfgDir, "keys")
		if m, _ := filepath.Glob(filepath.Join(dir, "*.key")); len(m) > 0 {
			fmt.Println("key already exists:", m[0])
			return
		}
		k, err := secure.NewKey()
		if err != nil {
			die("%v", err)
		}
		if err := secure.SaveKey(filepath.Join(dir, k.ID()+".key"), k); err != nil {
			die("%v", err)
		}
		fmt.Println("created key", k.ID())
	case "status":
		show(do("GET", "/status", nil))
	case "ping":
		t := time.Now()
		d := call(wire.Msg{Type: "ping"}, 30)
		fmt.Printf("pong from tablet at %v, round trip %v\n", d["pong"], time.Since(t).Round(time.Millisecond))
	case "deploy":
		if len(os.Args) < 3 {
			die("usage: rmctl deploy <dir> [name]")
		}
		dir := os.Args[2]
		name := filepath.Base(filepath.Clean(dir))
		if len(os.Args) > 3 {
			name = os.Args[3]
		}
		data, _ := json.Marshal(map[string]string{"name": name})
		b := bundle(dir)
		t := time.Now()
		call(wire.Msg{Type: "deploy", Data: data, Blob: b}, 120)
		fmt.Printf("deployed %s (%d bytes) in %v\n", name, len(b), time.Since(t).Round(time.Millisecond))
	case "restart":
		show(call(wire.Msg{Type: "restart"}, 120))
	case "logs":
		n := 100
		if len(os.Args) > 2 {
			n, _ = strconv.Atoi(os.Args[2])
		}
		data, _ := json.Marshal(map[string]int{"lines": n})
		fmt.Println(call(wire.Msg{Type: "logs", Data: data}, 30)["log"])
	case "rotate":
		show(do("POST", "/rotate", nil))
	case "revoke":
		// A lost tablet: stop accepting its key now, online or not.
		show(do("POST", "/revoke", nil))
		fmt.Println("No tablet is accepted now. To pair one again: rmctl keygen, then scripts/link-provision.sh over USB.")
	default:
		die("unknown command %q", os.Args[1])
	}
}
