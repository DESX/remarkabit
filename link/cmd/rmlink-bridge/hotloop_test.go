package main

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Review finding 10: an app that still shows the previous turn's text (have)
// while its own turn has no text yet must not get an answer at once.
func TestReplyWaitsWhenTextIsEmpty(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	os.WriteFile(d+"/tmux", []byte("#!/bin/bash\ncase $1 in\nlist-panes) printf '%%1\\t@1\\tw\\t/w\\tclaude\\t1\\tmain\\t0\\t1\\n';;\ncapture-pane) printf 'x\\n────────────\\n❯ \\n────────────\\n esc to interrupt\\n';;\nesac\n"), 0o755)
	t.Setenv("PATH", d+":"+os.Getenv("PATH"))
	b := &bridge{}
	raw, _ := json.Marshal(map[string]any{"target": "@1", "sent": "my prompt", "since": time.Now().UnixMilli(), "wait": 2, "have": "text of the previous turn"})
	start, n := time.Now(), 0
	for time.Since(start) < 3*time.Second {
		if _, err := b.appCall("app.chat.reply", raw); err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n > 2 {
		t.Errorf("%d replies in 3 s with wait=2", n)
	}
}
