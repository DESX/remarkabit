package tabs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestFindTurn(t *testing.T) {
	cases := []struct {
		file, sent string
		since      time.Time
		busy       busyState
		found      bool
		state      string
		text       string
	}{
		// Latest matching prompt after since; thinking, tool_use, sidechain
		// and the duplicate entry skipped; stops at the next prompt.
		{"done.jsonl", "Reply with just the word pong", at("2026-01-01T12:00:00Z"), busyYes, true, StateDone, "Checking.\n\npong"},
		// An older identical prompt does not count once since is past it.
		{"done.jsonl", "Reply with just the word pong", at("2026-01-01T12:05:00Z"), busyNo, false, "", ""},
		// Before since only by less than the skew: still matched.
		{"done.jsonl", "Reply with just the word pong", at("2026-01-01T12:00:04Z"), busyNo, true, StateDone, "Checking.\n\npong"},
		// Newlines in what was sent, wrapped in pasted_content in the file.
		{"working.jsonl", "list the\nfiles", at("2026-01-01T12:00:00Z"), busyNo, true, StateWorking, ""},
		// end_turn text, no turn_duration yet: done only if not busy.
		{"endtext.jsonl", "hello there", at("2026-01-01T12:00:00Z"), busyNo, true, StateDone, "Hi."},
		{"endtext.jsonl", "hello there", at("2026-01-01T12:00:00Z"), busyYes, true, StateWorking, "Hi."},
		{"endtext.jsonl", "hello there", at("2026-01-01T12:00:00Z"), busyUnknown, true, StateDone, "Hi."},
		// A prompt queued while busy: matched via queue-operation.
		{"queued.jsonl", "also say pong", at("2026-01-01T12:00:00Z"), busyNo, true, StateDone, "Done, and pong."},
		// An interrupt ends the turn.
		{"interrupted.jsonl", "do the thing", at("2026-01-01T12:00:00Z"), busyNo, true, StateDone, "Starting."},
		{"done.jsonl", "never sent", at("2026-01-01T00:00:00Z"), busyNo, false, "", ""},
	}
	for i, c := range cases {
		t.Run(fmt.Sprintf("%d_%s", i, c.file), func(t *testing.T) {
			tr, ok := findTurn(filepath.Join("testdata", c.file), c.sent, c.since.Add(-skew))
			if ok != c.found {
				t.Fatalf("found = %v, want %v", ok, c.found)
			}
			if !ok {
				return
			}
			if got := tr.state(c.busy); got != c.state {
				t.Errorf("state = %q, want %q", got, c.state)
			}
			if got := tr.text(); got != c.text {
				t.Errorf("text = %q, want %q", got, c.text)
			}
		})
	}
}

// findTurn reads big files from the end in chunks; a prompt far from the end
// is still found, and the search stops early once entries predate cutoff.
func TestFindTurnLargeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.jsonl")
	var b strings.Builder
	b.WriteString(`{"type":"user","uuid":"u1","timestamp":"2026-01-01T12:00:00.000Z","message":{"content":"needle prompt"}}` + "\n")
	b.WriteString(`{"type":"assistant","uuid":"a1","timestamp":"2026-01-01T12:00:01.000Z","message":{"stop_reason":"tool_use","content":[{"type":"text","text":"first"}]}}` + "\n")
	pad := strings.Repeat("x", 1000)
	for i := 0; i < 3000; i++ { // ~3 MB of tool output
		fmt.Fprintf(&b, `{"type":"user","uuid":"r%d","timestamp":"2026-01-01T12:00:02.000Z","message":{"content":[{"type":"tool_result","content":"%s"}]}}`+"\n", i, pad)
	}
	b.WriteString(`{"type":"assistant","uuid":"a2","timestamp":"2026-01-01T12:00:03.000Z","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"last"}]}}` + "\n")
	b.WriteString(`{"type":"system","subtype":"turn_duration","uuid":"s1","timestamp":"2026-01-01T12:00:03.100Z"}` + "\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, ok := findTurn(path, "needle prompt", at("2026-01-01T11:59:00Z"))
	if !ok || tr.state(busyNo) != StateDone || tr.text() != "first\n\nlast" {
		t.Fatalf("got ok=%v state=%q text=%q", ok, tr.state(busyNo), tr.text())
	}
	if _, ok := findTurn(path, "needle prompt", at("2026-01-01T12:00:02Z")); ok {
		t.Fatal("matched a prompt older than cutoff")
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"  hello\n\tworld \r\n": "hello world",
		"a\x1b[31mb\x07c":       "a [31mb c",
		"\n\n":                  "",
		"ünïcode ok":            "ünïcode ok",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProjectDir(t *testing.T) {
	old := claudeDir
	claudeDir = "/c"
	defer func() { claudeDir = old }()
	if got, want := ProjectDir("/home/u/repos/flags/.claude/worktrees/x_y"), "/c/projects/-home-u-repos-flags--claude-worktrees-x-y"; got != want {
		t.Errorf("ProjectDir = %q, want %q", got, want)
	}
}

func TestScreenCues(t *testing.T) {
	idle := "output\n────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	busy := "output\n────\n❯ \n────\n  ⏵⏵ bypass permissions on · esc to interrupt\n"
	draft := "output\n────\n\x1b[39m❯\u00a0half typed\n────\n  footer\n"
	placeholder := "output\n────\n\x1b[39m❯\u00a0\x1b[2mTry \"fix lint errors\"\x1b[0m\n────\n  footer\n"
	menu := "Do you want to proceed?\n ❯ 1. Yes\n   2. No\nEsc to cancel\n"
	if busyShowing(idle) || !busyShowing(busy) {
		t.Error("busyShowing")
	}
	if draftShowing(idle) || draftShowing(busy) || draftShowing(placeholder) || !draftShowing(draft) {
		t.Error("draftShowing")
	}
	if menuShowing(idle) || !menuShowing(menu) {
		t.Error("menuShowing")
	}
}

// TestLive drives a real throwaway Claude Code window. Opt in with
// TABS_LIVE=1; it never touches existing windows.
func TestLive(t *testing.T) {
	if os.Getenv("TABS_LIVE") == "" {
		t.Skip("set TABS_LIVE=1 to run against a throwaway tmux window")
	}
	dir := os.Getenv("TABS_LIVE_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	out, err := tmux("new-window", "-d", "-P", "-F", "#{window_id}", "-n", "tabs-test", "-c", dir, "claude --permission-mode default")
	if err != nil {
		t.Fatal(err)
	}
	win := strings.TrimSpace(string(out))
	defer tmux("kill-window", "-t", win)
	t.Logf("window %s in %s", win, dir)

	// Wait for the input box; accept the folder-trust prompt if shown.
	ready := false
	for i := 0; i < 60 && !ready; i++ {
		time.Sleep(time.Second)
		scr, _ := capture(win)
		switch {
		case strings.Contains(scr, "Trust this folder?") && strings.Contains(scr, "Yes, I trust"):
			// Default is "No, exit": move to "Yes" first.
			tmux("send-keys", "-t", win, "Down")
			time.Sleep(300 * time.Millisecond)
			tmux("send-keys", "-t", win, "Enter")
			time.Sleep(2 * time.Second)
		case strings.Contains(scr, "❯") && !menuShowing(scr):
			ready = true
		}
	}
	if !ready {
		scr, _ := capture(win)
		t.Fatalf("claude never became ready:\n%s", scr)
	}
	time.Sleep(2 * time.Second) // let the session file appear

	tabs, err := List()
	if err != nil {
		t.Fatal(err)
	}
	var tab *Tab
	for i := range tabs {
		if tabs[i].Target == win {
			tab = &tabs[i]
		}
	}
	if tab == nil || !tab.Claude {
		t.Fatalf("window %s not listed as Claude: %+v", win, tabs)
	}

	const prompt = "Reply with just the word pong"
	since, err := Send(win, prompt)
	if err != nil {
		t.Fatal(err)
	}
	var r Reply
	for i := 0; i < 120; i++ {
		time.Sleep(time.Second)
		if r, err = LatestReply(win, prompt, since); err != nil {
			t.Fatal(err)
		}
		if r.State == StateDone {
			break
		}
	}
	t.Logf("reply: %+v", r)
	if r.State != StateDone || !strings.Contains(strings.ToLower(r.Text), "pong") {
		t.Fatalf("got %+v", r)
	}

	// A permission question, answered by id: "No" (the last choice). Only the
	// number key goes in; the command must not run.
	const ask = "Use the Bash tool to run exactly: date > made-by-test.txt"
	if since, err = Send(win, ask); err != nil {
		t.Fatal(err)
	}
	var q *Question
	for i := 0; i < 90 && q == nil; i++ {
		time.Sleep(time.Second)
		if r, err = LatestReply(win, ask, since); err != nil {
			t.Fatal(err)
		}
		q = r.Question
	}
	if q == nil || !q.Whole || !strings.Contains(q.Text, "made-by-test.txt") {
		t.Fatalf("no whole question: %+v", r)
	}
	t.Logf("question %s: %q %+v", q.ID, q.Text, q.Options)
	if _, err := Send(win, "hello"); !errors.Is(err, ErrPrompt) {
		t.Errorf("Send over a menu: %v", err)
	}
	no := q.Options[len(q.Options)-1]
	if !strings.HasPrefix(no.Label, "No") {
		t.Fatalf("last choice is %q", no.Label)
	}
	if err := Answer(win, no.N, "0000000000000000"); err == nil {
		t.Error("answered with a wrong id")
	}
	if err := Answer(win, no.N, q.ID); err != nil {
		t.Fatal(err)
	}
	if err := Answer(win, no.N, q.ID); err == nil {
		t.Error("answered the same question twice")
	}
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(filepath.Join(dir, "made-by-test.txt")); err == nil {
		t.Error("the command ran though the answer was No")
	}
	if _, err := Send(win, "/clear"); !errors.Is(err, ErrCommand) {
		t.Errorf("slash command: %v", err)
	}
}

func TestTurnCollectsWrittenFiles(t *testing.T) {
	log := `{"type":"user","timestamp":"2026-12-24T10:00:00Z","message":{"content":"draw me a box"}}
{"type":"assistant","uuid":"a1","timestamp":"2026-12-24T10:00:01Z","message":{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"Write","input":{"file_path":"/home/u/box.svg","content":"<svg/>"}}]}}
{"type":"assistant","uuid":"a2","timestamp":"2026-12-24T10:00:02Z","message":{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/home/u/other.png"}}]}}
{"type":"assistant","uuid":"a3","timestamp":"2026-12-24T10:00:03Z","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"Done: box.svg"}]}}
{"type":"system","subtype":"turn_duration","timestamp":"2026-12-24T10:00:04Z"}
`
	tr, ok := parseTurn(strings.NewReader(log), "draw me a box", time.Time{})
	if !ok || tr.state(busyNo) != StateDone {
		t.Fatalf("turn not found or not done: %+v", tr)
	}
	if len(tr.files) != 1 || tr.files[0] != "/home/u/box.svg" {
		t.Errorf("files: %q (want only the written box.svg)", tr.files)
	}
}
