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
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"remarkabit/link/internal/secure"
	"remarkabit/link/internal/wire"
)

var (
	confDir   = flag.String("config", "/home/root/.config/remarkabit", "config directory (link.json, link.key)")
	appsRoot  = flag.String("apps", "/home/root/xovi/exthome/appload", "AppLoad application directory")
	appAddr   = flag.String("app-api", "127.0.0.1:8896", "local HTTP API for apps on the tablet (empty: off)")
	selfTestF = flag.Bool("selftest", false, "load the config, print the version, exit (how a new agent is checked)")
	once      = flag.Bool("once", false, "connect, send hello, wait for one ping round, exit (for testing)")

	bootScript = flag.String("boot-script", "/home/root/remarkabit/boot.sh", "the boot breaker (its 'status' allows restarts)")
	xoviStart  = flag.String("xovi-start", "/home/root/xovi/start", "restarts xochitl with xovi")
	penDev     = flag.String("pen", "/dev/input/event1", "pen digitizer input device (empty: not watched, restarts refused)")
	touchDev   = flag.String("touch", "/dev/input/event2", "touchscreen input device (empty: not watched, restarts refused)")
)

var restarts = &guard{
	breaker: bootStatus,
	starts:  journalStarts,
	mono:    monoNow,
	wall:    time.Now,
	input:   newActivity(time.Now()),
	start:   startXovi,
}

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
	apps := map[string]string{} // name -> build id
	ents, _ := os.ReadDir(*appsRoot)
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			id := readFirstLine(filepath.Join(*appsRoot, e.Name(), "build-id")) // scripts/build-app.sh
			if id == "" {
				id = "unknown"
			}
			apps[e.Name()] = id
		}
	}
	host, _ := os.Hostname()
	xovi := "armed"
	if err := bootStatus(); err != nil {
		xovi = err.Error()
	}
	return map[string]any{
		"host": host, "os": osVersion(), "battery": battery(), "apps": apps, "xovi": xovi,
		"uptime": readFirstLine("/proc/uptime"), "agent": agentVersion,
		"agent_sha256": agentSHA(), "agent_started": startedAt, "agent_update": updateStatus(),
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
			if err == nil {
				err = f.Sync() // on disk before the app is renamed into place
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported entry %q (type %c)", h.Name, h.Typeflag)
		}
	}
}

// syncDir fsyncs a directory, so renames and new entries in it are on disk.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// syncTree fsyncs every directory under root (the files are synced as written).
func syncTree(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return syncDir(p)
		}
		return nil
	})
}

// exchangeDirs swaps two directories atomically; a variable for tests.
var exchangeDirs = exchange

var deployMu sync.Mutex

// recoverApps finishes what an interrupted deploy (a power cut) left in root:
// an app moved aside by the two-rename fallback comes back if the new one never
// arrived, and leftover temporary directories go.
func recoverApps(root string) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		p := filepath.Join(root, e.Name())
		switch {
		case strings.HasPrefix(e.Name(), ".old-"):
			final := filepath.Join(root, strings.TrimPrefix(e.Name(), ".old-"))
			if _, err := os.Lstat(final); errors.Is(err, fs.ErrNotExist) && appName.MatchString(filepath.Base(final)) {
				if err := os.Rename(p, final); err == nil {
					log.Printf("deploy: restored %s after an interrupted deploy", filepath.Base(final))
					syncDir(root)
					continue
				}
			}
			os.RemoveAll(p)
		case strings.HasPrefix(e.Name(), ".incoming-"):
			os.RemoveAll(p)
		}
	}
}

// deploy installs an app bundle so that, even across a power cut, the app is
// either the old one or the new one: the bundle is extracted into a temporary
// directory next to the app and synced, then swapped in with one atomic rename.
func deploy(name string, blob []byte) error {
	if !appName.MatchString(name) {
		return fmt.Errorf("bad app name %q", name)
	}
	deployMu.Lock()
	defer deployMu.Unlock()
	if err := os.MkdirAll(*appsRoot, 0o755); err != nil {
		return err
	}
	recoverApps(*appsRoot)
	tmp, err := os.MkdirTemp(*appsRoot, ".incoming-"+name+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) // after a swap it holds the old app
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := extract(blob, tmp); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(tmp, "manifest.json")); err != nil {
		if _, err2 := os.Stat(filepath.Join(tmp, "external.manifest.json")); err2 != nil {
			return errors.New("bundle has no manifest.json")
		}
	}
	if err := syncTree(tmp); err != nil {
		return err
	}
	final := filepath.Join(*appsRoot, name)
	if _, err := os.Lstat(final); errors.Is(err, fs.ErrNotExist) {
		if err := os.Rename(tmp, final); err != nil {
			return err
		}
		return syncDir(*appsRoot)
	}
	err = exchangeDirs(tmp, final)
	if err == nil {
		return syncDir(*appsRoot)
	}
	if !errors.Is(err, syscall.ENOSYS) && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.EOPNOTSUPP) {
		return err
	}
	// No atomic swap here: move the old app aside first; recoverApps puts it
	// back if the power goes before the new one is in place.
	old := filepath.Join(*appsRoot, ".old-"+name)
	os.RemoveAll(old)
	if err := os.Rename(final, old); err != nil {
		return err
	}
	if err := syncDir(*appsRoot); err != nil {
		os.Rename(old, final)
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Rename(old, final)
		return err
	}
	if err := syncDir(*appsRoot); err != nil {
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
		// {"force": true} skips only the pen/touch check, never the budget or the breaker.
		var d struct {
			Force bool `json:"force"`
		}
		json.Unmarshal(m.Data, &d)
		st, err := restarts.restart(d.Force)
		if err != nil {
			fail(err)
		}
		if st != "" {
			set(map[string]string{"xochitl": st})
		}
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
	case "update_agent":
		var d updateReq
		json.Unmarshal(m.Data, &d)
		st, err := stageAgent(d, m.Blob)
		if err != nil {
			fail(err)
			break
		}
		set(map[string]any{"version": st.Version, "trial_seconds": trialSeconds()})
		after = errHandover{st.Version}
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
		if e, ok := after.(errHandover); ok {
			// The new agent is staged: without the handover this one would run on and
			// refuse every update. The PC learns the outcome from the next status.
			log.Printf("update: the reply was lost: %v", err)
			return e
		}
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
	if onTrial() {
		go confirmTrial(c)
	}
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
			if e, ok := err.(errHandover); ok {
				time.Sleep(500 * time.Millisecond) // let the reply leave
				c.Close()
				handOver(e)
			}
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
	if *selfTestF {
		if err := selftest(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *appAddr != "" && !*once {
		go serveApps(*appAddr)
	}
	recoverApps(*appsRoot)
	if !*once {
		for _, w := range []struct {
			path, dev string
			f         eventFeeder
		}{{*penDev, "pen", &penParser{}}, {*touchDev, "touchscreen", touchParser{}}} {
			if w.path == "" {
				restarts.input.setErr(w.dev, errors.New("no input device given"))
				continue
			}
			go watchInput(w.path, w.dev, w.f, restarts.input)
		}
	}
	startInk(*penDev, *touchDev)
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
