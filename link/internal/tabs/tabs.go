// Package tabs lets the link bridge talk to Claude Code sessions running in
// tmux windows on this machine: list the windows, type a prompt into one, and
// read back that session's reply from its transcript.
//
// The approach follows yak (voice/internal/claudeproc): nothing here starts or
// interrupts a Claude process. Text is typed into the pane as a person would,
// and the reply is read from the transcript Claude Code writes as it goes:
//
//	~/.claude/sessions/<pid>.json             pid, sessionId, cwd, tmux pane, busy/idle
//	~/.claude/projects/<cwd-slug>/<id>.jsonl  the transcript, one JSON entry per line
//
// The cwd slug is the cwd with every character outside [A-Za-z0-9] replaced
// by "-" ("/home/buk/repos/flags/.claude/x" -> "-home-buk-repos-flags--claude-x").
package tabs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Tab is one tmux window.
type Tab struct {
	Target string `json:"target"` // tmux window id, e.g. "@15": stable across renumbering and renames
	Name   string `json:"name"`   // window name
	Cwd    string `json:"cwd"`
	Claude bool   `json:"claude"` // pane runs Claude Code
}

// Reply is what a Claude session has answered to one prompt.
type Reply struct {
	State    string    `json:"state"`              // "working" (agent still busy), "done", or "unknown"
	Text     string    `json:"text"`               // the assistant's reply text so far / final (concatenated text blocks after our prompt)
	Files    []string  `json:"-"`                  // files the agent wrote or edited in the turn (absolute, as logged)
	Question *Question `json:"question,omitempty"` // state "asking": the menu the tab shows
	Cwd      string    `json:"-"`                  // the pane's working directory, for paths in Text
}

// Reply states.
const (
	StateWorking = "working"
	StateDone    = "done"
	StateUnknown = "unknown"
	StateAsking  = "asking" // the agent waits on a numbered menu (a permission prompt)
)

// Overridable for tests.
var (
	tmuxBin   = "tmux"
	claudeDir = defaultClaudeDir()
	// skew is how far before `since` a prompt's transcript timestamp may be
	// and still count: clocks are the same machine, but Claude Code stamps
	// the entry, not the moment tmux delivered the keys.
	skew = 5 * time.Second
	// enterDelay separates the literal text from Enter: Claude Code treats a
	// burst of characters as a paste and wants it to settle before submit.
	enterDelay = 300 * time.Millisecond
)

func defaultClaudeDir() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// ErrNotClaude is returned by Send for a pane that is not running Claude
// Code: typing there would run a shell command.
var ErrNotClaude = errors.New("tabs: target is not running Claude Code")

// ErrPrompt is returned by Send when the pane shows a menu or question:
// Enter would answer it (for a permission prompt, "yes").
var ErrPrompt = errors.New("tabs: pane is showing a menu or question")

// ErrDraft is returned by Send when the pane's input box already holds
// unsent text: ours would be appended to someone's draft.
var ErrDraft = errors.New("tabs: pane input box is not empty")

func tmux(args ...string) ([]byte, error) {
	cmd := exec.Command(tmuxBin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("tmux %s: %v: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// session is ~/.claude/sessions/<pid>.json.
type session struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Tmux      string `json:"tmux"`   // "main:@13.%13"
	Status    string `json:"status"` // "busy", "idle", ...
}

func alive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

// sessionsByPane maps tmux pane id ("%13") to the live Claude session in it.
func sessionsByPane() map[string]session {
	out := map[string]session{}
	files, _ := filepath.Glob(filepath.Join(claudeDir, "sessions", "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var s session
		if json.Unmarshal(b, &s) != nil || s.Tmux == "" || !alive(s.PID) {
			continue
		}
		if i := strings.LastIndex(s.Tmux, "."); i >= 0 {
			out[s.Tmux[i+1:]] = s
		}
	}
	return out
}

// pane is one tmux pane with what we know about it.
type pane struct {
	ID, WindowID, Name, Cwd, Cmd string
	Active                       bool
	Claude                       bool
	Sess                         session // zero if no session file
}

func listPanes(target string) ([]pane, error) {
	args := []string{"list-panes", "-F", "#{pane_id}\t#{window_id}\t#{window_name}\t#{pane_current_path}\t#{pane_current_command}\t#{pane_active}\t#{session_name}\t#{window_index}"}
	if target == "" {
		args = append(args, "-a")
	} else {
		args = append(args, "-t", target)
	}
	out, err := tmux(args...)
	if err != nil {
		return nil, err
	}
	sess := sessionsByPane()
	var ps []pane
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 6 {
			continue
		}
		p := pane{ID: f[0], WindowID: f[1], Name: f[2], Cwd: f[3], Cmd: f[4], Active: f[5] == "1"}
		if s, ok := sess[p.ID]; ok {
			p.Claude, p.Sess = true, s
			if s.Cwd != "" {
				p.Cwd = s.Cwd
			}
		} else if p.Cmd == "claude" {
			p.Claude = true
		}
		ps = append(ps, p)
	}
	return ps, nil
}

// List returns all tmux windows in all sessions, Claude windows first, each
// group in tmux order. A window with several panes is reported by its Claude
// pane if it has one, else its active pane.
func List() ([]Tab, error) {
	ps, err := listPanes("")
	if err != nil {
		return nil, err
	}
	var tabs []Tab
	at := map[string]int{}
	for _, p := range ps {
		t := Tab{Target: p.WindowID, Name: p.Name, Cwd: p.Cwd, Claude: p.Claude}
		i, seen := at[p.WindowID]
		if !seen {
			at[p.WindowID] = len(tabs)
			tabs = append(tabs, t)
			continue
		}
		if p.Claude && !tabs[i].Claude || p.Active && tabs[i].Claude == p.Claude {
			tabs[i] = t
		}
	}
	sort.SliceStable(tabs, func(i, j int) bool { return tabs[i].Claude && !tabs[j].Claude })
	return tabs, nil
}

// resolve finds the pane to talk to for a target: a window id ("@15"), a
// "session:index" window, or a pane id ("%15"). In a multi-pane window it
// prefers the Claude pane.
func resolve(target string) (pane, error) {
	if target == "" || strings.ContainsAny(target, " \t\n;") {
		return pane{}, fmt.Errorf("tabs: bad target %q", target)
	}
	ps, err := listPanes(target)
	if err != nil {
		return pane{}, err
	}
	if strings.HasPrefix(target, "%") {
		for _, p := range ps {
			if p.ID == target {
				return p, nil
			}
		}
		return pane{}, fmt.Errorf("tabs: no pane %s", target)
	}
	var best *pane
	for i := range ps {
		p := &ps[i]
		if best == nil || p.Claude && !best.Claude || p.Active && best.Claude == p.Claude {
			best = p
		}
	}
	if best == nil {
		return pane{}, fmt.Errorf("tabs: no window %s", target)
	}
	return *best, nil
}

// Clean is what Send actually types: control characters and newlines become
// spaces, runs of whitespace collapse, ends are trimmed.
func Clean(text string) string {
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

// Send types text literally into the target's Claude pane and presses Enter.
// It returns the moment just before typing, to pass to LatestReply as since.
// It refuses empty text, panes not running Claude Code, panes showing a menu,
// and panes whose input box already holds a draft.
func Send(target, text string) (time.Time, error) {
	text = Clean(text)
	if text == "" {
		return time.Time{}, errors.New("tabs: empty text")
	}
	p, err := resolve(target)
	if err != nil {
		return time.Time{}, err
	}
	if !p.Claude {
		return time.Time{}, ErrNotClaude
	}
	if scr, err := captureEsc(p.ID); err == nil {
		if menuShowing(ansiRe.ReplaceAllString(scr, "")) {
			return time.Time{}, ErrPrompt
		}
		if draftShowing(scr) {
			return time.Time{}, ErrDraft
		}
	}
	sent := time.Now()
	if _, err := tmux("send-keys", "-t", p.ID, "-l", "--", text); err != nil {
		return time.Time{}, err
	}
	time.Sleep(enterDelay)
	if _, err := tmux("send-keys", "-t", p.ID, "Enter"); err != nil {
		return time.Time{}, err
	}
	return sent, nil
}

// capture is the pane's visible screen, plain text.
func capture(paneID string) (string, error) {
	out, err := tmux("capture-pane", "-p", "-t", paneID)
	return string(out), err
}

// captureEsc is the pane's visible screen with colour escapes kept.
func captureEsc(paneID string) (string, error) {
	out, err := tmux("capture-pane", "-p", "-e", "-t", paneID)
	return string(out), err
}

func lastLines(screen string, n int) []string {
	lines := strings.Split(strings.TrimRight(screen, "\n "), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// menuShowing: the cues yak uses to spot a menu or confirmation (any case:
// the folder-trust prompt says "enter to confirm · esc to cancel").
func menuShowing(screen string) bool {
	s := strings.ToLower(strings.Join(lastLines(screen, 20), "\n"))
	for _, cue := range []string{"enter to confirm", "esc to cancel", "do you want to proceed?", "(y/n)", "[y/n]"} {
		if strings.Contains(s, cue) {
			return true
		}
	}
	return false
}

// draftShowing: the input box line ("❯ ...", between two rules) holds text
// someone typed. screen must be captured with escapes (capture-pane -e):
// Claude Code draws its placeholder and prompt suggestions ("Try ...",
// a guessed next prompt) dim (SGR 2), and those are not a draft.
func draftShowing(screen string) bool {
	lines := lastLines(screen, 30)
	for i := len(lines) - 1; i >= 0; i-- {
		l := undim(lines[i])
		l = strings.TrimSpace(ansiRe.ReplaceAllString(l, ""))
		if strings.HasPrefix(l, "❯") {
			return strings.TrimSpace(strings.TrimPrefix(l, "❯")) != ""
		}
	}
	return false
}

var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	dimRe  = regexp.MustCompile(`\x1b\[2m.*?(\x1b\[(0|22)?m|$)`)
)

// undim removes text drawn dim.
func undim(line string) string { return dimRe.ReplaceAllString(line, "") }

// busyShowing: Claude Code's footer says "esc to interrupt" while a turn runs.
func busyShowing(screen string) bool {
	return strings.Contains(strings.Join(lastLines(screen, 12), "\n"), "esc to interrupt")
}

var slugRe = regexp.MustCompile(`[^A-Za-z0-9]`)

// ProjectDir is where Claude Code keeps transcripts for sessions in cwd.
func ProjectDir(cwd string) string {
	return filepath.Join(claudeDir, "projects", slugRe.ReplaceAllString(cwd, "-"))
}

// LatestReply returns the reply to the prompt `sent` (as passed to Send;
// it is cleaned the same way) that was submitted at or after since.
//
// The transcript is found by content, not assumed: the pane's live session
// file is tried first, then every transcript in the cwd's project directory
// written since `since`. The first that holds a user prompt equal to (or
// containing) the sent text, stamped no earlier than since minus a few
// seconds, is the one; if several prompts match, the latest is used.
//
// State is "unknown" until the prompt shows up in a transcript (right after
// Send, or if the pane is gone). See turn for how "done" is decided.
func LatestReply(target, sent string, since time.Time) (Reply, error) {
	p, err := resolve(target)
	if err != nil {
		return Reply{State: StateUnknown}, err
	}
	var files []string
	if p.Sess.SessionID != "" {
		files = append(files, filepath.Join(ProjectDir(p.Cwd), p.Sess.SessionID+".jsonl"))
	}
	files = append(files, recentTranscripts(ProjectDir(p.Cwd), since.Add(-skew))...)
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f] {
			continue
		}
		seen[f] = true
		t, ok := findTurn(f, sent, since.Add(-skew))
		if !ok {
			continue
		}
		busy := busyUnknown
		if p.Sess.Status != "" && f == files[0] {
			if p.Sess.Status == "busy" {
				busy = busyYes
			} else {
				busy = busyNo
			}
		}
		var q *Question
		if scr, err := capture(p.ID); err == nil {
			if mq, ok := parseMenu(scr); ok {
				q = &mq
			}
			if busyShowing(scr) {
				busy = busyYes
			} else if busy == busyUnknown {
				busy = busyNo
			}
		}
		st := t.state(busy)
		if q != nil && st != StateDone {
			st = StateAsking
		} else {
			q = nil
		}
		return Reply{State: st, Text: t.text(), Files: t.files, Cwd: p.Cwd, Question: q}, nil
	}
	return Reply{State: StateUnknown}, nil
}

// recentTranscripts lists dir/*.jsonl modified at or after t, newest first.
func recentTranscripts(dir string, t time.Time) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	type fm struct {
		path string
		mod  time.Time
	}
	var fs []fm
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && !st.ModTime().Before(t) {
			fs = append(fs, fm{f, st.ModTime()})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].mod.After(fs[j].mod) })
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.path
	}
	return out
}
