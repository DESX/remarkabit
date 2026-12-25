package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"remarkabit/link/internal/tabs"
)

func TestSendCodes(t *testing.T) {
	for want, err := range map[string]error{
		"busy": tabs.ErrBusy, "draft": tabs.ErrDraft, "prompt": tabs.ErrPrompt, "notready": tabs.ErrNotReady,
		"changed": tabs.ErrChanged, "command": tabs.ErrCommand, "gone": fmt.Errorf("%w %q", errNoTab, "@9"),
		"unread": fmt.Errorf("%w: timeout", errUnread), "": errors.New("tmux send-keys: exit status 1"),
	} {
		if got := sendCode(err); got != want {
			t.Errorf("%v: code %q, want %q", err, got, want)
		}
	}
}

// chat.send to a tab that cannot take it: an app that asks for refusals gets
// the reason and the text back; an older app gets an error, never an ok answer.
func TestChatSendRefusals(t *testing.T) {
	bin := t.TempDir()
	sh := `#!/bin/bash
[ "$1" = list-panes ] && printf '%%1\t@1\tw\t/tmp\tclaude\t1\tmain\t0\t1\n'
[ "$1" = send-keys ] && echo typed >>` + bin + `/keys
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	b := &bridge{}
	call := func(body string) (map[string]any, error) {
		v, err := b.appCall("app.chat.send", json.RawMessage(body))
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(v)
		m := map[string]any{}
		json.Unmarshal(raw, &m)
		return m, nil
	}
	// No session file for the pane: not verified to run Claude Code.
	for i := 0; i < 2; i++ { // a refusal is not remembered as the rid's result
		m, err := call(`{"target":"@1","text":"hello","rid":"ns1","refusals":true}`)
		if err != nil || m["notSent"] != "gone" || m["text"] != "hello" || m["shown"] != "hello" || m["tab"] != "w" || m["since"] != nil {
			t.Fatalf("refusal: %v %v", m, err)
		}
	}
	if m, err := call(`{"target":"@1","text":"hello","rid":"ns1"}`); err == nil || !errors.Is(err, tabs.ErrNotClaude) {
		t.Errorf("an older app got %v %v", m, err)
	}
	if m, err := call(`{"target":"@1","tab":"other","text":"hello","refusals":true}`); err != nil || m["notSent"] != "gone" || m["text"] != "" {
		t.Errorf("another tab under the same id: %v %v", m, err)
	}
	if m, err := call(`{"target":"@7","text":"hello","refusals":true}`); err != nil || m["notSent"] != "gone" {
		t.Errorf("closed tab: %v %v", m, err)
	}
	if _, err := os.Stat(bin + "/keys"); err == nil {
		t.Error("something was typed")
	}
}
