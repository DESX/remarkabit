package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestLiveAskAppliedWithoutPolling: an ask's block reaches the diagram with
// no app polling chat.reply (review finding 4). A throwaway Claude Code tmux
// window; opt in with TABS_LIVE=1.
func TestLiveAskAppliedWithoutPolling(t *testing.T) {
	if os.Getenv("TABS_LIVE") == "" {
		t.Skip("set TABS_LIVE=1 to run against a throwaway tmux window")
	}
	dir := t.TempDir()
	out, err := exec.Command("tmux", "new-window", "-d", "-P", "-F", "#{window_id}", "-n", "diag-test", "-c", dir, "claude --permission-mode default").Output()
	if err != nil {
		t.Fatal(err)
	}
	win := strings.TrimSpace(string(out))
	defer exec.Command("tmux", "kill-window", "-t", win).Run()
	capture := func() string {
		b, _ := exec.Command("tmux", "capture-pane", "-p", "-t", win).Output()
		return string(b)
	}
	ready := false
	for i := 0; i < 60 && !ready; i++ {
		time.Sleep(time.Second)
		scr := capture()
		switch {
		case strings.Contains(scr, "Yes, I trust"):
			exec.Command("tmux", "send-keys", "-t", win, "Down").Run()
			time.Sleep(300 * time.Millisecond)
			exec.Command("tmux", "send-keys", "-t", win, "Enter").Run()
			time.Sleep(2 * time.Second)
		case strings.Contains(scr, "❯") && !strings.Contains(scr, "esc to cancel"):
			ready = true
		}
	}
	time.Sleep(3 * time.Second) // the session file
	sharedHome(t)
	diagramEdit(ops(t, `[{"op":"add","item":{"id":"a1","by":"agent","kind":"rect","x":100,"y":100,"w":300,"h":150,"label":"Idea"}}]`))
	if _, err := diagramAsk(win, nil, "Add a box labeled Done to the right of Idea, and a connector from Idea to it."); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 150; i++ {
		time.Sleep(time.Second)
		_, d, _, _, _ := loadDiagram()
		for _, it := range d["items"].([]any) {
			if m := it.(map[string]any); m["label"] == "Done" {
				t.Logf("applied after %d s with nobody polling: %s", i+1, ids(d))
				return
			}
		}
	}
	t.Fatalf("not applied; screen:\n%s", capture())
}
