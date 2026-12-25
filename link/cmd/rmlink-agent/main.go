// rmlink-agent runs on the reMarkable. It dials the bridge through Cloudflare
// (any network: home Wi-Fi, a phone hotspot) and serves a fixed set of
// commands. There is deliberately no "run a shell command".
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"remarkabit/link/internal/secure"
	"remarkabit/link/internal/wire"
)

const agentVersion = "1"

var (
	confDir  = flag.String("config", "/home/root/.config/remarkabit", "config directory (link.json, link.key)")
	appsRoot = flag.String("apps", "/home/root/xovi/exthome/appload", "AppLoad application directory")
	appAddr  = flag.String("app-api", "127.0.0.1:8896", "local HTTP API for apps on the tablet (empty: off)")
	once     = flag.Bool("once", false, "connect, send hello, wait for one ping round, exit (for testing)")
)

type config struct {
	URL string `json:"url"`
}

func loadConfig() (config, secure.Key, error) {
	var c config
	b, err := os.ReadFile(filepath.Join(*confDir, "link.json"))
	if err != nil {
		return c, secure.Key{}, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, secure.Key{}, err
	}
	k, err := secure.LoadKey(filepath.Join(*confDir, "link.key"))
	return c, k, err
}

func readFirstLine(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
}

func osVersion() string {
	b, _ := os.ReadFile("/usr/share/remarkable/update.conf")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "REMARKABLE_RELEASE_VERSION="); ok {
			return v
		}
	}
	return ""
}

func battery() string {
	m, _ := filepath.Glob("/sys/class/power_supply/*/capacity")
	for _, p := range m {
		if !strings.Contains(p, "usb") {
			return readFirstLine(p)
		}
	}
	return ""
}

func status() map[string]any {
	var apps []string
	ents, _ := os.ReadDir(*appsRoot)
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			apps = append(apps, e.Name())
		}
	}
	host, _ := os.Hostname()
	return map[string]any{
		"host": host, "os": osVersion(), "battery": battery(), "apps": apps,
		"uptime": readFirstLine("/proc/uptime"), "agent": agentVersion,
		"time": time.Now().UTC().Format(time.RFC3339),
	}
}

var appName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}$`)

// extract unpacks a .tar.gz of regular files and directories into dir,
// refusing absolute paths, "..", links and anything else unusual.
func extract(blob []byte, dir string) error {
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return err
	}
	tr := tar.NewReader(zr)
	total := int64(0)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(h.Name)
		if name == "." {
			continue
		}
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("unsafe path %q", h.Name)
		}
		dst := filepath.Join(dir, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += h.Size
			if total > 200<<20 {
				return errors.New("bundle too large")
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(tr, h.Size))
			f.Close()
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported entry %q (type %c)", h.Name, h.Typeflag)
		}
	}
}

func deploy(name string, blob []byte) error {
	if !appName.MatchString(name) {
		return fmt.Errorf("bad app name %q", name)
	}
	if err := os.MkdirAll(*appsRoot, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(*appsRoot, ".incoming-"+name+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := extract(blob, tmp); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(tmp, "manifest.json")); err != nil {
		if _, err2 := os.Stat(filepath.Join(tmp, "external.manifest.json")); err2 != nil {
			return errors.New("bundle has no manifest.json")
		}
	}
	final := filepath.Join(*appsRoot, name)
	old := filepath.Join(*appsRoot, ".old-"+name)
	os.RemoveAll(old)
	if _, err := os.Stat(final); err == nil {
		if err := os.Rename(final, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Rename(old, final)
		return err
	}
	os.RemoveAll(old)
	return nil
}

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

type errRekey struct{}

func (errRekey) Error() string { return "key changed" }

func handle(c *wire.Conn, m wire.Msg) error {
	reply := wire.Msg{Type: m.Type, ID: m.ID, OK: true}
	var after error
	set := func(v any) { reply.Data, _ = json.Marshal(v) }
	fail := func(err error) { reply.OK, reply.Error = false, err.Error() }
	switch m.Type {
	case "ping":
		set(map[string]string{"pong": time.Now().UTC().Format(time.RFC3339Nano)})
	case "status":
		set(status())
	case "deploy":
		var d struct {
			Name string `json:"name"`
		}
		json.Unmarshal(m.Data, &d)
		if err := deploy(d.Name, m.Blob); err != nil {
			fail(err)
		} else {
			set(map[string]string{"deployed": d.Name})
		}
	case "restart":
		out, err := run(90*time.Second, "/home/root/xovi/start")
		if err != nil {
			fail(fmt.Errorf("%v: %s", err, out))
		}
		st, _ := run(10*time.Second, "systemctl", "is-active", "xochitl")
		set(map[string]string{"xochitl": strings.TrimSpace(st)})
	case "logs":
		var d struct {
			Lines int `json:"lines"`
		}
		json.Unmarshal(m.Data, &d)
		if d.Lines <= 0 || d.Lines > 2000 {
			d.Lines = 100
		}
		out, err := run(20*time.Second, "journalctl", "-u", "xochitl", "-n", fmt.Sprint(d.Lines*4), "--no-pager", "-o", "short-iso")
		var keep []string
		for _, l := range strings.Split(out, "\n") {
			if !strings.Contains(l, "Hashed derived") {
				keep = append(keep, l)
			}
		}
		if len(keep) > d.Lines {
			keep = keep[len(keep)-d.Lines:]
		}
		if err != nil {
			fail(err)
		}
		set(map[string]string{"log": strings.Join(keep, "\n")})
	case "set_key":
		if len(m.Blob) != secure.KeySize {
			fail(errors.New("bad key length"))
			break
		}
		var k secure.Key
		copy(k[:], m.Blob)
		if err := secure.SaveKey(filepath.Join(*confDir, "link.key"), k); err != nil {
			fail(err)
			break
		}
		set(map[string]string{"key": k.ID()})
		after = errRekey{}
	default:
		fail(fmt.Errorf("unknown command %q", m.Type))
	}
	if err := c.Send(reply); err != nil {
		return err
	}
	return after
}

func session(ctx context.Context) error {
	cfg, k, err := loadConfig()
	if err != nil {
		return err
	}
	c, err := wire.Dial(ctx, cfg.URL, k, status())
	if err != nil {
		return err
	}
	defer c.Close()
	log.Printf("connected to %s with key %s", cfg.URL, k.ID())
	setLink(c)
	defer setLink(nil)
	for {
		m, err := c.Recv()
		if err != nil {
			return err
		}
		if calls.Deliver(m) {
			continue // a reply to an app call
		}
		if strings.HasPrefix(m.Type, "app.") || m.OK || m.Error != "" {
			continue // a late reply to an app call that gave up: never answer a reply
		}
		if err := handle(c, m); err != nil {
			if _, ok := err.(errRekey); ok {
				log.Printf("key rotated; reconnecting")
				time.Sleep(500 * time.Millisecond)
				return nil
			}
			return err
		}
		if *once && m.Type == "ping" {
			return nil
		}
	}
}

func main() {
	flag.Parse()
	log.SetFlags(0)
	if *appAddr != "" && !*once {
		go serveApps(*appAddr)
	}
	backoff := time.Second
	for {
		start := time.Now()
		err := session(context.Background())
		if *once {
			if err != nil {
				log.Fatal(err)
			}
			return
		}
		if err != nil {
			log.Printf("link: %v", err)
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		time.Sleep(backoff)
		if backoff < time.Minute {
			backoff *= 2
		}
	}
}
