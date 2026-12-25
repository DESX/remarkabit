package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Claude that reads the handwriting gets Read and nothing else.
func TestTranscribeArgsAreStrict(t *testing.T) {
	args := transcribeArgs("/x/ink.png")
	at := map[string]int{}
	for i, a := range args {
		at[a] = i
	}
	sep, ok := at["--"]
	if !ok || !strings.Contains(args[len(args)-1], "/x/ink.png") || sep != len(args)-2 {
		t.Fatalf("the prompt must come last, after --: %q", args)
	}
	if i, ok := at["--tools"]; !ok || i > sep || args[i+1] != "Read" {
		t.Errorf("--tools Read missing: %q", args)
	}
	for _, f := range []string{"--restricted", "--strict-mcp-config", "--safe-mode", "-p"} {
		if i, ok := at[f]; !ok || i > sep {
			t.Errorf("%s missing: %q", f, args)
		}
	}
	for _, f := range []string{"--allowedTools", "--allowed-tools", "--dangerously-skip-permissions", "--permission-mode", "--add-dir", "--mcp-config", "--settings"} {
		if _, ok := at[f]; ok {
			t.Errorf("%s must not be passed: %q", f, args)
		}
	}
}

// Every way the bridge starts a program goes through a reviewed list: a new
// claude call must get the same treatment as transcribe.
func TestOnlyReviewedClaudeCalls(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		n += strings.Count(string(b), "claudeBin()")
	}
	if n != 2 { // its definition's use in transcribe, and nothing else
		t.Errorf("claudeBin() is used %d times: give any new claude call strict arguments and a test", n)
	}
}

// The review sheet's mark reader is started the same way.
func TestMarkReaderArgsAreStrict(t *testing.T) {
	args := inkArgs(markPrompt, "/x/mark.png")
	if strings.Join(args[:len(args)-1], " ") != strings.Join(transcribeArgs("/x/ink.png")[:len(args)-1], " ") {
		t.Errorf("marks: %q", args)
	}
	if !strings.Contains(args[len(args)-1], "/x/mark.png") {
		t.Errorf("prompt %q", args[len(args)-1])
	}
}
