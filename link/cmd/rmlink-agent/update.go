package main

// The agent updates itself over the link ("update_agent", rmctl update-agent).
//
// This side only receives and checks: size, SHA-256, a program for this
// processor, and a self-test run (-selftest) that must report a version and that
// it can be updated in turn. The checked file is synced and renamed to
// rmlink-agent.next, and the agent exits. The launcher (device/agent-run.sh),
// which is never updated over the link, then runs it on trial, and replaces the
// old agent only after the new one has reached the PC (confirmTrial).
//
// It adds no power to the link: whoever holds the key can already deploy apps,
// which are programs too. The file must come sealed with that key.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"remarkabit/link/internal/wire"
)

// agentVersion is set by scripts/build-agent.sh (-X main.agentVersion=...).
var agentVersion = "dev"

const maxAgentSize = 40 << 20

var startedAt = time.Now().UTC().Format(time.RFC3339Nano) // tells one run of the agent from the next

// agentSHA is the SHA-256 of the running program.
var agentSHA = sync.OnceValue(func() string {
	b, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return ""
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
})

func updateFile(suffix string) string {
	return filepath.Join(os.Getenv("RMLINK_DIR"), "rmlink-agent"+suffix)
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// onTrial: this is a new agent that the launcher has not kept yet.
func onTrial() bool { return os.Getenv("RMLINK_TRIAL") != "" && exists(updateFile(".trying")) }

// updatable is nil if a new agent can be taken now.
func updatable() error {
	switch {
	case os.Getenv("RMLINK_LAUNCHER") == "" || os.Getenv("RMLINK_DIR") == "":
		return errors.New("the agent was not started by agent-run.sh; install it once over USB (scripts/link-provision.sh)")
	case exists(updateFile(".trying")):
		return errors.New("a new agent is on trial")
	case exists(updateFile(".next")):
		return errors.New("a new agent is about to be tried")
	}
	return nil
}

func updateStatus() map[string]any {
	st := map[string]any{"ready": true, "on_trial": onTrial()}
	if err := updatable(); err != nil {
		st["ready"], st["why"] = false, err.Error()
	}
	if os.Getenv("RMLINK_DIR") != "" {
		if r := readFirstLine(filepath.Join(os.Getenv("RMLINK_DIR"), "update-result")); r != "" {
			st["last"] = r
		}
	}
	return st
}

type selfTest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Updates bool   `json:"updates"`
}

// selftest is what -selftest does: load the config and key, say who we are, and
// nothing else (no device, port or connection is touched).
func selftest() error {
	if _, _, err := loadConfig(); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(selfTest{"rmlink-agent", agentVersion, true})
}

func checkArch(b []byte) error {
	f, err := elf.NewFile(bytes.NewReader(b))
	if err != nil {
		return errors.New("not a whole Linux program")
	}
	want := map[string]elf.Machine{"arm": elf.EM_ARM, "arm64": elf.EM_AARCH64, "amd64": elf.EM_X86_64}[runtime.GOARCH]
	if f.Machine != want {
		return fmt.Errorf("built for another processor (%v, this one is %v)", f.Machine, want)
	}
	return nil
}

func runSelftest(path string) (selfTest, error) {
	var st selfTest
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out []byte
	var err error
	for i := 0; i < 5; i++ {
		cmd := exec.CommandContext(ctx, path, "-config", *confDir, "-selftest")
		cmd.Env = []string{} // in particular not RMLINK_TRIAL
		cmd.WaitDelay = time.Second
		// ETXTBSY: a process started at the same moment still holds the file open.
		if out, err = cmd.Output(); !errors.Is(err, syscall.ETXTBSY) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if ctx.Err() != nil {
		return st, errors.New("its self-test did not finish in 20 s")
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			err = fmt.Errorf("%v: %s", err, strings.SplitN(string(ee.Stderr), "\n", 2)[0])
		}
		return st, fmt.Errorf("its self-test failed: %v", err)
	}
	if json.Unmarshal(out, &st) != nil || st.Name != "rmlink-agent" || st.Version == "" {
		return st, errors.New("its self-test did not report a link agent's version")
	}
	if !st.Updates {
		return st, errors.New("it could not be updated over the link again")
	}
	return st, nil
}

type updateReq struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Force  bool   `json:"force"` // skips only the pen/touch check
}

var updateMu sync.Mutex

// stageAgent checks a new agent (gzip) and leaves it as rmlink-agent.next. On
// any error nothing has changed.
func stageAgent(d updateReq, gz []byte) (st selfTest, err error) {
	updateMu.Lock()
	defer updateMu.Unlock()
	if err := updatable(); err != nil {
		return st, err
	}
	if !d.Force {
		if err := restarts.input.busy(time.Now(), idleFor); err != nil {
			return st, err
		}
	}
	if d.Size <= 0 || d.Size > maxAgentSize {
		return st, fmt.Errorf("bad size %d", d.Size)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return st, fmt.Errorf("damaged on the way: %v", err)
	}
	b, err := io.ReadAll(io.LimitReader(zr, d.Size+1))
	if err != nil {
		return st, fmt.Errorf("damaged on the way: %v", err)
	}
	if int64(len(b)) != d.Size {
		return st, fmt.Errorf("wrong size: not the %d bytes announced", d.Size)
	}
	if s := sha256.Sum256(b); hex.EncodeToString(s[:]) != d.SHA256 {
		return st, errors.New("wrong SHA-256")
	}
	if d.SHA256 == agentSHA() {
		return st, errors.New("this very agent is already running")
	}
	if err := checkArch(b); err != nil {
		return st, err
	}
	dir := os.Getenv("RMLINK_DIR")
	f, err := os.CreateTemp(dir, ".incoming-agent-")
	if err != nil {
		return st, err
	}
	defer os.Remove(f.Name()) // gone already after the rename
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0o755)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return st, fmt.Errorf("could not store it: %w", err)
	}
	if st, err = runSelftest(f.Name()); err != nil {
		return st, err
	}
	next := updateFile(".next")
	if err := os.Rename(f.Name(), next); err != nil {
		return st, err
	}
	if err := syncDir(dir); err != nil {
		os.Remove(next)
		return st, err
	}
	return st, nil
}

func trialSeconds() int {
	n, _ := strconv.Atoi(os.Getenv("RMLINK_TRIAL_SECONDS"))
	return n
}

// errHandover ends this agent so that the launcher tries the new one.
type errHandover struct{ version string }

func (e errHandover) Error() string { return "handing over to agent " + e.version }

func handOver(e errHandover) {
	log.Print(e)
	inkRec.flush()
	os.Exit(0)
}

// confirmTrial tells the launcher that this agent, on trial, works: the PC
// answered a request over the encrypted link (any answer does, it is sealed with
// the shared key), and the apps' local API, which also carries the pen, is up.
func confirmTrial(c *wire.Conn) {
	ask := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		// A call the bridge does not know: it answers with an error and does nothing.
		if _, err := calls.Call(ctx, c, wire.Msg{Type: "app.link.check", Data: json.RawMessage("{}")}); err != nil {
			return fmt.Errorf("no answer from the PC: %w", err)
		}
		if *appAddr == "" {
			return nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+*appAddr+"/health", nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return fmt.Errorf("app API: %w", err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("app API: HTTP %d", resp.StatusCode)
		}
		return nil
	}
	for {
		err := ask()
		if err == nil {
			err = os.WriteFile(updateFile(".ok"), nil, 0o600)
		}
		if err == nil {
			log.Printf("trial: the PC answered; agent %s can stay", agentVersion)
			return
		}
		log.Printf("trial: %v", err)
		select {
		case <-c.Done():
			return // the next connection tries again
		case <-time.After(2 * time.Second):
		}
	}
}
