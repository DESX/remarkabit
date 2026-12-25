// rmctl drives the tablet through the local rmlink-bridge.
//
//	rmctl keygen               create the first shared key (if none)
//	rmctl status | ping        connection state, versions of agent and apps / round trip through Cloudflare
//	rmctl deploy <dir> [name]  send an app bundle (e.g. build/maze)
//	rmctl restart              restart the reMarkable UI with xovi
//	rmctl logs [lines]         xochitl log
//	rmctl update-agent [--force] <file>  new link agent, on trial until it has reached this PC
//	rmctl rotate               new key, pushed over the encrypted link
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	out, err := try(method, path, body)
	if err != nil {
		die("%v", err)
	}
	return out
}

func try(method, path string, body any) (map[string]any, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, "http://bridge"+path, r)
	resp, err := client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("bridge not reachable (is remarkabit-bridge.service running?): %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%v", out["error"])
	}
	return out, nil
}

func call(m wire.Msg, timeout int) map[string]any {
	d, err := tryCall(m, timeout)
	if err != nil {
		die("%v", err)
	}
	return d
}

// tabletError is the tablet's own answer that it did not do it. After any other
// error it may have: only the reply is missing.
type tabletError struct{ reason any }

func (e tabletError) Error() string { return fmt.Sprintf("tablet: %v", e.reason) }

func tryCall(m wire.Msg, timeout int) (map[string]any, error) {
	out, err := try("POST", "/call?timeout="+strconv.Itoa(timeout), m)
	if err != nil {
		return nil, err
	}
	if ok, _ := out["ok"].(bool); !ok {
		return nil, tabletError{out["error"]}
	}
	d, _ := out["data"].(map[string]any)
	return d, nil
}

// status is the bridge's view plus, if a tablet is connected, its state now
// (the bridge itself only knows what the tablet said when it connected).
func status() map[string]any {
	st := do("GET", "/status", nil)
	if on, _ := st["connected"].(bool); on {
		if d, err := tryCall(wire.Msg{Type: "status"}, 10); err != nil {
			st["tablet_error"] = err.Error()
		} else {
			st["tablet"] = d
			delete(st, "hello")
		}
	}
	return st
}

// updateAgent sends a new link agent and waits until the tablet has either kept
// it or gone back to the old one. The tablet decides by itself; stopping rmctl
// or losing the connection here changes nothing there.
func updateAgent(file string, force bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		die("%v", err)
	}
	h := sha256.Sum256(b)
	sha := hex.EncodeToString(h[:])
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(b)
	zw.Close()
	before := call(wire.Msg{Type: "status"}, 30)
	if before["agent_update"] == nil {
		die("the tablet's agent (version %v) cannot update itself yet: install this one once over USB (scripts/link-provision.sh)", before["agent"])
	}
	data, _ := json.Marshal(map[string]any{"size": len(b), "sha256": sha, "force": force})
	r, err := tryCall(wire.Msg{Type: "update_agent", Data: data, Blob: gz.Bytes()}, 240)
	lost := err
	secs, _ := r["trial_seconds"].(float64)
	switch {
	case errors.As(err, new(tabletError)):
		die("not updated, agent %v keeps running: %v", before["agent"], err)
	case err != nil:
		secs = 300 // the launcher's default
		fmt.Printf("no reply to the update (%v); asking the tablet what became of it\n", err)
	default:
		fmt.Printf("agent %v sent (%d bytes) and checked; the tablet tries it for up to %.0f s\n", r["version"], len(b), secs)
	}
	for end := time.Now().Add(time.Duration(secs)*time.Second + 90*time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		st, err := tryCall(wire.Msg{Type: "status"}, 10)
		if err != nil {
			continue // between two agents
		}
		up, _ := st["agent_update"].(map[string]any)
		switch {
		case st["agent_sha256"] == sha && up["on_trial"] == false:
			fmt.Printf("updated: agent %v -> %v\n", before["agent"], st["agent"])
			return
		case st["agent_sha256"] != sha && st["agent_started"] != before["agent_started"]:
			die("not updated, the tablet runs agent %v: %v", st["agent"], up["last"])
		case lost != nil && st["agent_started"] == before["agent_started"] && up["ready"] == true:
			// Still the same run, and nothing staged. The tablet does one command at a
			// time, so it is not still checking the new agent either.
			die("not updated, agent %v keeps running: the new one did not arrive whole or was refused, and the reply was lost: %v", st["agent"], lost)
		}
	}
	die("the tablet has not come back yet (asleep or offline?). It keeps the new agent only if that reached this PC, else the old one: see rmctl status")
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
		die("usage: rmctl keygen|status|ping|deploy <dir> [name]|restart|logs [n]|update-agent [--force] <file>|rotate|revoke")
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
		show(status())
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
	case "update-agent":
		args := os.Args[2:]
		force := len(args) > 0 && args[0] == "--force"
		if force {
			args = args[1:]
		}
		if len(args) != 1 {
			die("usage: rmctl update-agent [--force] <file>   (make update-agent builds and sends it)")
		}
		updateAgent(args[0], force)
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
