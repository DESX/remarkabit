package tabs

// Findings 1 and 2 of the 2026-12-24 review: answering questions and typing
// into tabs must fail closed. A fake tmux and a fake /proc stand in for the PC.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeTmux: list-panes prints $D/panes; capture-pane prints $D/screen, or
// $D/screen.N for the Nth capture and later if present; it fails if $D/fail
// exists; send-keys appends its arguments to $D/keys.
func fakeTmux(t *testing.T, panes string) string {
	d := t.TempDir()
	sh := "#!/bin/bash\nD=" + d + `
case $1 in
list-panes) cat $D/panes;;
capture-pane) n=$(cat $D/n 2>/dev/null || echo 0); n=$((n+1)); echo $n >$D/n; if [ -e $D/fail ]; then echo boom >&2; exit 1; fi; f=$D/screen; for i in $(seq $n); do [ -e $D/screen.$i ] && f=$D/screen.$i; done; cat $f;;
send-keys) echo "$*" >>$D/keys;;
esac
`
	must(t, os.WriteFile(d+"/tmux", []byte(sh), 0o755))
	must(t, os.WriteFile(d+"/panes", []byte(panes), 0o644))
	oldT, oldC, oldP := tmuxBin, claudeDir, procDir
	tmuxBin, claudeDir, procDir = d+"/tmux", d+"/claude", d+"/proc"
	t.Cleanup(func() { tmuxBin, claudeDir, procDir = oldT, oldC, oldP })
	return d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fakeProc writes /proc/<pid>/stat with a parent and a start time.
func fakeProc(t *testing.T, d string, pid, ppid int, start string) {
	dir := fmt.Sprintf("%s/proc/%d", d, pid)
	must(t, os.MkdirAll(dir, 0o755))
	f := []string{"S", fmt.Sprint(ppid)}
	for i := 5; i <= 21; i++ {
		f = append(f, "0")
	}
	f = append(f, start, "0")
	must(t, os.WriteFile(dir+"/stat", []byte(fmt.Sprintf("%d (claude) %s\n", pid, strings.Join(f, " "))), 0o644))
}

// claudeAt sets up pane %1 (pane pid 100) running claude, with a session file
// for process pid started at start; the process exists in the fake /proc
// started at procStart, as a child of the pane.
func claudeAt(t *testing.T, cmd string, pid int, start, procStart string) string {
	d := fakeTmux(t, fmt.Sprintf("%%1\t@1\tw\t/tmp\t%s\t1\tmain\t0\t100\n", cmd))
	fakeProc(t, d, 100, 1, "5")
	fakeProc(t, d, pid, 100, procStart)
	must(t, os.MkdirAll(d+"/claude/sessions", 0o755))
	// alive() asks the real kernel: use this test's own pid.
	must(t, os.WriteFile(d+"/claude/sessions/x.json", []byte(fmt.Sprintf(
		`{"pid":%d,"procStart":%q,"sessionId":"s","cwd":"/tmp","tmux":"main:@1.%%1","status":"idle"}`, pid, start)), 0o644))
	return d
}

func keysSent(d string) string { b, _ := os.ReadFile(d + "/keys"); return string(b) }

const (
	idleScreen = "out\n────────────\n❯ \n────────────\n  footer\n"
	menuScreen = "● Bash(rm a)\n────────────\nBash command\n  rm a\nDo you want to proceed?\n❯ 1. Yes\n  2. No\nEsc to cancel\n"
)

func typed(text string) string {
	return "out\n────────────\n❯ " + text + "\n────────────\n  footer\n"
}

func verified(t *testing.T) string {
	pid := os.Getpid()
	return claudeAt(t, "claude", pid, "777", "777")
}

func TestSendTypesAndEnters(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen.1", []byte(idleScreen), 0o644))
	must(t, os.WriteFile(d+"/screen.2", []byte(typed("hello there")), 0o644))
	if _, err := Send("@1", "hello there"); err != nil {
		t.Fatal(err)
	}
	if k := keysSent(d); !strings.Contains(k, "hello there") || !strings.HasSuffix(k, "Enter\n") {
		t.Errorf("keys %q", k)
	}
}

func TestSendRefusesReusedPid(t *testing.T) {
	// A session file from before a reboot: its pid now belongs to another process.
	d := claudeAt(t, "claude", os.Getpid(), "777", "999")
	must(t, os.WriteFile(d+"/screen", []byte(idleScreen), 0o644))
	if _, err := Send("@1", "echo ran-in-a-shell"); !errors.Is(err, ErrNotClaude) {
		t.Errorf("err %v", err)
	}
	if k := keysSent(d); k != "" {
		t.Errorf("typed %q", k)
	}
}

func TestSendRefusesShellPane(t *testing.T) {
	d := claudeAt(t, "bash", os.Getpid(), "777", "777")
	must(t, os.WriteFile(d+"/screen", []byte("buk@pc:~$ \n"), 0o644))
	if _, err := Send("@1", "echo hi"); !errors.Is(err, ErrNotClaude) {
		t.Errorf("err %v", err)
	}
	if keysSent(d) != "" {
		t.Error("typed into a shell")
	}
}

func TestSendRefusesSessionOutsidePane(t *testing.T) {
	d := verified(t)
	fakeProc(t, d, os.Getpid(), 4242, "777") // parent is not the pane
	must(t, os.WriteFile(d+"/screen", []byte(idleScreen), 0o644))
	if _, err := Send("@1", "hi"); !errors.Is(err, ErrNotClaude) {
		t.Errorf("err %v", err)
	}
}

func TestSendNoEnterWhenMenuAppears(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen.1", []byte(idleScreen), 0o644))
	must(t, os.WriteFile(d+"/screen.2", []byte(menuScreen), 0o644))
	if _, err := Send("@1", "please do 1 thing"); !errors.Is(err, ErrChanged) {
		t.Errorf("err %v", err)
	}
	if strings.Contains(keysSent(d), "Enter") {
		t.Errorf("pressed Enter: %q", keysSent(d))
	}
}

func TestSendFailsClosedWithoutScreen(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/fail", nil, 0o644))
	if _, err := Send("@1", "hello"); err == nil {
		t.Error("typed without seeing the screen")
	}
	if keysSent(d) != "" {
		t.Errorf("typed %q", keysSent(d))
	}
}

func TestSendRefusesCommands(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen", []byte(idleScreen), 0o644))
	for _, s := range []string{"! touch /tmp/pwned", "/clear", "# remember", "  !x"} {
		if _, err := Send("@1", s); !errors.Is(err, ErrCommand) {
			t.Errorf("%q: err %v", s, err)
		}
	}
	if keysSent(d) != "" {
		t.Errorf("typed %q", keysSent(d))
	}
}

func TestSendRefusesBusy(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen", []byte("● working\n────────────\n❯ \n────────────\n  esc to interrupt\n"), 0o644))
	if _, err := Send("@1", "hello"); !errors.Is(err, ErrBusy) {
		t.Errorf("err %v", err)
	}
}

func TestSendNoEnterWhenTextDiffers(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen.1", []byte(idleScreen), 0o644))
	must(t, os.WriteFile(d+"/screen.2", []byte(typed("someone else's words")), 0o644))
	if _, err := Send("@1", "hello"); !errors.Is(err, ErrChanged) || strings.Contains(keysSent(d), "Enter") {
		t.Errorf("err %v keys %q", err, keysSent(d))
	}
}

func longQuestion(head string) string {
	s := "────────────\nBash command\n  " + head + "\n"
	for i := 0; i < 12; i++ {
		s += fmt.Sprintf("  echo step %d\n", i)
	}
	return s + "Do you want to proceed?\n❯ 1. Yes\n  2. No\nEsc to cancel\n"
}

func TestQuestionIDCoversWholeText(t *testing.T) {
	a, _ := parseMenu(longQuestion("ls"))
	b, _ := parseMenu(longQuestion("rm -rf ~/work"))
	if a.ID == b.ID || !strings.Contains(b.Text, "rm -rf ~/work") {
		t.Fatalf("same id for different commands, or head dropped: %q", b.Text)
	}
	if a.Fits() != (len(a.Text) <= 260) {
		t.Error("Fits")
	}
	d := verified(t)
	must(t, os.WriteFile(d+"/screen", []byte(longQuestion("rm -rf ~/work")), 0o644))
	if err := Answer("@1", 1, a.ID); err == nil || keysSent(d) != "" {
		t.Errorf("answered the ls question while rm shows: %v %q", err, keysSent(d))
	}
}

func TestQuestionCutOffNotAnswerable(t *testing.T) {
	scr := strings.SplitN(longQuestion("rm -rf ~/work"), "\n", 4)[3] // no rule, no head
	q, ok := parseMenu(scr)
	if !ok || q.Whole || q.Fits() {
		t.Fatalf("ok %v whole %v", ok, q.Whole)
	}
	d := verified(t)
	must(t, os.WriteFile(d+"/screen", []byte(scr), 0o644))
	if err := Answer("@1", 1, q.ID); err == nil || keysSent(d) != "" {
		t.Errorf("answered a cut-off question: %v", err)
	}
}

func TestQuestionOptionsCompared(t *testing.T) {
	saw := "────────────\nBash command\n  rm a\nDo you want to proceed?\n❯ 1. Yes\n  2. No\nEsc to cancel\n"
	now := "────────────\nBash command\n  rm a\nDo you want to proceed?\n❯ 1. Yes\n  2. Yes, and don't ask again for rm\n  3. No\nEsc to cancel\n"
	q, _ := parseMenu(saw)
	d := verified(t)
	must(t, os.WriteFile(d+"/screen", []byte(now), 0o644))
	if err := Answer("@1", 2, q.ID); err == nil || keysSent(d) != "" {
		t.Errorf("tapping 2=No sent %q (%v)", keysSent(d), err)
	}
}

func TestAnswerNeverEntersAndOnlyOnce(t *testing.T) {
	q, _ := parseMenu(menuScreen)
	d := verified(t)
	// The menu stays (an identical question took its place): no Enter, an error.
	must(t, os.WriteFile(d+"/screen", []byte(menuScreen), 0o644))
	if err := Answer("@1", 1, q.ID); err == nil {
		t.Error("no error though the menu stayed")
	}
	if k := keysSent(d); k != "send-keys -t %1 1\n" {
		t.Errorf("keys %q", k)
	}
	if err := Answer("@1", 1, q.ID); err == nil || strings.Count(keysSent(d), "\n") != 1 {
		t.Errorf("answered the same question id twice: %v", err)
	}
}

func TestAnswerOK(t *testing.T) {
	scr := strings.Replace(menuScreen, "rm a", "rm b", 2)
	q, _ := parseMenu(scr)
	d := verified(t)
	must(t, os.WriteFile(d+"/screen.1", []byte(scr), 0o644))
	must(t, os.WriteFile(d+"/screen.2", []byte(idleScreen), 0o644))
	if err := Answer("@1", 2, q.ID); err != nil {
		t.Fatal(err)
	}
	if k := keysSent(d); k != "send-keys -t %1 2\n" {
		t.Errorf("keys %q", k)
	}
}

func TestSendLongTextShownAsPaste(t *testing.T) {
	d := verified(t)
	long := strings.Repeat("word ", 100)
	must(t, os.WriteFile(d+"/screen.1", []byte(idleScreen), 0o644))
	must(t, os.WriteFile(d+"/screen.2", []byte(typed("[Pasted text #3 +2 lines]")), 0o644))
	if _, err := Send("@1", long); err != nil || !strings.HasSuffix(keysSent(d), "Enter\n") {
		t.Errorf("err %v keys %q", err, keysSent(d))
	}
	if promptShowing(typed("[Pasted text #3]"), "short") {
		t.Error("a paste placeholder for a short text")
	}
	if !promptShowing("x\n────────────\n❯ a very long wo\n  rd here\n────────────\n", "a very long word here") {
		t.Error("a word split by wrapping")
	}
}

// 2026-12-24: a send looked once, 300 ms after typing, gave up, and left the
// text in the box, where it stopped every later send.
func TestSendWaitsForSlowDrawing(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen.1", []byte(idleScreen), 0o644))
	must(t, os.WriteFile(d+"/screen.4", []byte(typed("writing test")), 0o644))
	if _, err := Send("@1", "writing test"); err != nil || !strings.HasSuffix(keysSent(d), "Enter\n") {
		t.Errorf("err %v keys %q", err, keysSent(d))
	}
}

func TestSendFinishesItsOwnLeftover(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen", []byte(typed("\u00a0writing test")), 0o644))
	if _, err := Send("@1", "writing test"); err != nil {
		t.Fatal(err)
	}
	if k := keysSent(d); strings.Contains(k, "writing") || strings.Count(k, "Enter") != 1 {
		t.Errorf("keys %q: want Enter alone", k)
	}
	if _, err := Send("@1", "something else"); !errors.Is(err, ErrDraft) {
		t.Errorf("another text over a draft: %v", err)
	}
}

func TestSendClearsOnlyItsOwnText(t *testing.T) {
	old := drawWait
	drawWait = 200 * time.Millisecond
	defer func() { drawWait = old }()
	for box, cleared := range map[string]bool{"\u00a0writing te": true, "writing test and my own words": false, "mine": false} {
		d := verified(t)
		must(t, os.WriteFile(d+"/screen.1", []byte("❯ writing test\n"+idleScreen), 0o644))
		must(t, os.WriteFile(d+"/screen.2", []byte("❯ writing test\n"+typed(box)), 0o644))
		_, err := Send("@1", "writing test")
		if k := keysSent(d); !errors.Is(err, ErrChanged) || strings.Contains(k, "Enter") || strings.Contains(k, "C-u") != cleared {
			t.Errorf("box %q: err %v keys %q, want cleared %v", box, err, k, cleared)
		}
	}
}

// Unsent text in the tab's input box is never typed over or cleared, busy or not.
func TestSendLeavesADraftAlone(t *testing.T) {
	for _, foot := range []string{"  footer", "  esc to interrupt"} {
		d := verified(t)
		must(t, os.WriteFile(d+"/screen", []byte("out\n────────────\n❯ half a thought\n────────────\n"+foot+"\n"), 0o644))
		if _, err := Send("@1", "hello"); !errors.Is(err, ErrDraft) || keysSent(d) != "" {
			t.Errorf("err %v keys %q", err, keysSent(d))
		}
	}
}

func TestSendNotReady(t *testing.T) {
	d := verified(t)
	must(t, os.WriteFile(d+"/screen", []byte("redrawing\n"), 0o644))
	if _, err := Send("@1", "hello"); !errors.Is(err, ErrNotReady) || keysSent(d) != "" {
		t.Errorf("err %v keys %q", err, keysSent(d))
	}
}
