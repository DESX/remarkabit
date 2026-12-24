package tabs

// Reading a Claude Code transcript (~/.claude/projects/<slug>/<session>.jsonl).
//
// What the format looks like (Claude Code 2.1.35x, checked against real
// transcripts on this machine):
//
//   - A typed prompt is an entry {"type":"user","message":{"content":"..."}},
//     content a string (or a list of {"type":"text"} blocks). Long or pasted
//     text may be wrapped, e.g. in <pasted_content id="...">...</pasted_content>,
//     so matching is by "contains" after whitespace is collapsed.
//   - A prompt typed while the agent is busy is first logged as
//     {"type":"queue-operation","operation":"enqueue","content":"..."}; it is
//     then fed into the running turn (as an attachment) or starts the next
//     turn as a normal user entry. Both are treated as our prompt.
//   - Tool results are "user" entries whose content holds tool_result blocks:
//     not prompts.
//   - Each assistant content block (thinking, text, tool_use) is its own
//     "assistant" entry, all carrying the message's stop_reason. So a thinking
//     block can say "end_turn" before the text arrives: an end_turn entry
//     only means the end if its last block is text.
//   - When a turn finishes, Claude Code writes {"type":"system",
//     "subtype":"stop_hook_summary"} and then {"type":"system",
//     "subtype":"turn_duration"}. turn_duration is the authoritative "done".
//   - An interrupt is a user entry "[Request interrupted by user...]".
//   - Entries with "isSidechain":true belong to subagents and are skipped.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
)

type entry struct {
	Type        string    `json:"type"`
	Subtype     string    `json:"subtype"`
	Operation   string    `json:"operation"`
	Content     string    `json:"content"` // queue-operation
	UUID        string    `json:"uuid"`
	Timestamp   time.Time `json:"timestamp"`
	IsSidechain bool      `json:"isSidechain"`
	IsMeta      bool      `json:"isMeta"`
	Message     struct {
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
	} `json:"message"`
}

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`  // tool_use
	Input json.RawMessage `json:"input"` // tool_use
}

// writtenFile is the file a Write/Edit tool_use block writes, or "".
func (b *block) writtenFile() string {
	if b.Type != "tool_use" || (b.Name != "Write" && b.Name != "Edit" && b.Name != "MultiEdit") {
		return ""
	}
	var in struct {
		FilePath string `json:"file_path"`
	}
	json.Unmarshal(b.Input, &in)
	return in.FilePath
}

func (e *entry) blocks() []block {
	var bs []block
	if json.Unmarshal(e.Message.Content, &bs) == nil {
		return bs
	}
	var s string
	if json.Unmarshal(e.Message.Content, &s) == nil {
		return []block{{Type: "text", Text: s}}
	}
	return nil
}

// promptText is the text of a user-typed prompt, or "" if e is not one.
func (e *entry) promptText() string {
	switch {
	case e.IsSidechain:
		return ""
	case e.Type == "queue-operation" && e.Operation == "enqueue":
		return e.Content
	case e.Type != "user" || e.IsMeta:
		return ""
	}
	var parts []string
	for _, b := range e.blocks() {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "tool_result":
			return ""
		}
	}
	return strings.Join(parts, "\n")
}

// turn is what followed our prompt in a transcript.
type turn struct {
	texts   []string
	files   []string // files the agent wrote or edited in this turn, in order
	ended   bool     // turn_duration, an interrupt, or the next prompt
	endText bool     // the last assistant entry was end_turn and ended in text
}

type busyState int

const (
	busyUnknown busyState = iota
	busyYes
	busyNo
)

// state combines the transcript with the live busy signal (session file
// status and the pane's "esc to interrupt" footer):
//
//   - done:    the transcript closed the turn (turn_duration, interrupt, or a
//     later prompt began a new turn); or the last assistant entry is a final
//     end_turn text and the session is not busy.
//   - working: anything else once our prompt is in the transcript.
func (t *turn) state(busy busyState) string {
	if t.ended || t.endText && busy != busyYes {
		return StateDone
	}
	return StateWorking
}

func (t *turn) text() string { return strings.TrimSpace(strings.Join(t.texts, "\n\n")) }

// norm collapses whitespace so text matches whatever Send typed.
func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

// parseTurn scans transcript lines for the latest prompt containing sent with
// a timestamp at or after cutoff, and collects what came after it.
func parseTurn(r io.Reader, sent string, cutoff time.Time) (turn, bool) {
	needle := norm(Clean(sent))
	var (
		t     turn
		found bool
		seen  = map[string]bool{}
	)
	if needle == "" {
		return t, false
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var e entry
		if json.Unmarshal(line, &e) != nil || e.IsSidechain {
			continue
		}
		if p := e.promptText(); p != "" {
			if !e.Timestamp.Before(cutoff) && strings.Contains(norm(p), needle) {
				// Latest match wins: a queued prompt is logged as enqueue
				// and may come back as the user entry starting the next turn.
				t, found, seen = turn{}, true, map[string]bool{}
				continue
			}
			if found && e.Type == "user" {
				// Any other prompt or an interrupt: our turn is over.
				t.ended = true
			}
			continue
		}
		if !found || t.ended {
			continue
		}
		switch e.Type {
		case "system":
			if e.Subtype == "turn_duration" {
				t.ended = true
			}
		case "assistant":
			if e.UUID != "" {
				if seen[e.UUID] {
					continue
				}
				seen[e.UUID] = true
			}
			bs := e.blocks()
			for _, b := range bs {
				if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
					t.texts = append(t.texts, b.Text)
				}
				if f := b.writtenFile(); f != "" {
					t.files = append(t.files, f)
				}
			}
			if len(bs) > 0 {
				t.endText = e.Message.StopReason == "end_turn" && bs[len(bs)-1].Type == "text"
			}
		}
	}
	return t, found
}

// findTurn reads the transcript from its end backwards in growing chunks
// (transcripts reach hundreds of MB), until the prompt is found or the chunk
// reaches entries older than cutoff.
func findTurn(path, sent string, cutoff time.Time) (turn, bool) {
	f, err := os.Open(path)
	if err != nil {
		return turn{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return turn{}, false
	}
	size := st.Size()
	for n := int64(1 << 20); ; n *= 4 {
		off := size - n
		if off < 0 {
			off = 0
		}
		buf := make([]byte, size-off)
		if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
			return turn{}, false
		}
		if off > 0 {
			// Drop the partial first line.
			if i := bytes.IndexByte(buf, '\n'); i >= 0 {
				buf = buf[i+1:]
			}
		}
		if t, ok := parseTurn(bytes.NewReader(buf), sent, cutoff); ok {
			return t, true
		}
		if off == 0 || firstTimestamp(buf).Before(cutoff) {
			return turn{}, false
		}
	}
}

// firstTimestamp is the timestamp of the first entry in buf that has one.
func firstTimestamp(buf []byte) time.Time {
	sc := bufio.NewScanner(bytes.NewReader(buf))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var e struct {
			Timestamp time.Time `json:"timestamp"`
		}
		if json.Unmarshal(sc.Bytes(), &e) == nil && !e.Timestamp.IsZero() {
			return e.Timestamp
		}
	}
	return time.Time{}
}
