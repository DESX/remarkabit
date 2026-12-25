package tabs

// Questions a Claude Code tab is asking (permission prompts and other numbered
// menus), so pen chat can show them on the tablet and answer them.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Question is a numbered menu showing in a tab.
type Question struct {
	ID      string   `json:"id"`      // hash of the full text, every option, and the lines above the menu
	Text    string   `json:"text"`    // all that is asked, e.g. "Read file  Read(/x.png)  Do you want to proceed?"
	Options []Option `json:"options"` // the numbered choices
	Whole   bool     `json:"whole"`   // the whole question was on screen (false: its top had scrolled off)
}

type Option struct {
	N     int    `json:"n"`
	Label string `json:"label"`
}

var (
	optionRe = regexp.MustCompile(`^\s*(?:❯\s*)?(\d)\.\s+(.*\S)\s*$`)
	ruleRe   = regexp.MustCompile(`^\s*[─╌━═-]{8,}\s*$`)
)

// parseMenu finds a numbered menu at the bottom of a screen: the options and
// all the text above them back to the solid rule that starts the menu box.
// If no such rule is on screen, the question's top is cut off: Whole is false
// and the question must not be answered from elsewhere.
func parseMenu(screen string) (Question, bool) {
	if !menuShowing(screen) {
		return Question{}, false
	}
	lines := strings.Split(strings.TrimRight(screen, "\n "), "\n")
	first, last := -1, -1
	var opts []Option
	for i, l := range lines {
		m := optionRe.FindStringSubmatch(l)
		switch {
		case m != nil:
			n := int(m[1][0] - '0')
			if len(opts) > 0 && n != opts[len(opts)-1].N+1 {
				first, opts = -1, nil // numbering restarted: an older list, not the menu
			}
			if first < 0 {
				first = i
			}
			opts = append(opts, Option{N: n, Label: m[2]})
			last = i
		case len(opts) > 0 && last == i-1 && strings.HasPrefix(l, "      ") && strings.TrimSpace(l) != "":
			opts[len(opts)-1].Label += " " + strings.TrimSpace(l) // a wrapped label
			last = i
		}
	}
	if len(opts) < 2 || opts[0].N != 1 {
		return Question{}, false
	}
	var text []string
	top := -1
	for i := first - 1; i >= 0; i-- {
		if ruleRe.MatchString(lines[i]) {
			if strings.Contains(lines[i], "╌") {
				continue // a dashed rule separates the tool from the question
			}
			top = i // a solid rule starts the menu box
			break
		}
		if l := strings.TrimSpace(lines[i]); l != "" {
			text = append([]string{l}, text...)
		}
	}
	for i, t := range text {
		text[i] = strings.Join(strings.Fields(strings.Trim(t, "│ ")), " ") // screen padding and box edges
	}
	q := Question{Text: strings.Join(text, "  "), Options: opts, Whole: top >= 0}
	// The id covers what is asked, every choice, and a few lines of the
	// conversation above the menu, so that a second identical question (after
	// the first was answered) usually gets a new id.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", q.Text)
	for _, o := range opts {
		fmt.Fprintf(h, "%d\x00%s\x00", o.N, o.Label)
	}
	ctx := 0
	for i := top - 1; i >= 0 && ctx < 8; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			fmt.Fprintf(h, "%s\x00", l)
			ctx++
		}
	}
	q.ID = hex.EncodeToString(h.Sum(nil))[:16]
	return q, true
}

// Fits says whether pen chat's question card as first deployed (text cut
// after 6 lines, buttons of fixed height) shows all of q: whole, short text,
// short labels, at most 4 choices. Older apps may answer only such questions.
func (q Question) Fits() bool {
	if !q.Whole || len([]rune(q.Text)) > 260 || len(q.Options) > 4 {
		return false
	}
	for _, o := range q.Options {
		if len([]rune(o.Label)) > 100 {
			return false
		}
	}
	return true
}

// Current is the question the target's tab shows now, if any.
func Current(target string) (Question, bool, error) {
	p, err := resolve(target)
	if err != nil {
		return Question{}, false, err
	}
	scr, err := capture(p.ID)
	if err != nil {
		return Question{}, false, err
	}
	q, ok := parseMenu(scr)
	return q, ok, nil
}

var (
	answeredMu sync.Mutex
	answered   = map[string]time.Time{} // question ids answered from here
)

// Answer picks option n of the question showing in target, which must be the
// very question the caller saw: same id (full text, every option, context).
// It presses only the number key, which answers Claude Code's menus; it never
// presses Enter, so it cannot confirm a different menu that has just appeared.
// A question id is answered at most once: an identical question that follows
// must be answered on the PC.
func Answer(target string, n int, id string) error {
	if id == "" {
		return errors.New("no question id")
	}
	answeredMu.Lock()
	for k, t := range answered {
		if time.Since(t) > time.Hour {
			delete(answered, k)
		}
	}
	_, done := answered[id]
	answeredMu.Unlock()
	if done {
		return errors.New("that question was answered already; look at the PC")
	}
	p, err := resolve(target)
	if err != nil {
		return err
	}
	if !p.Verified {
		return ErrNotClaude
	}
	scr, err := capture(p.ID)
	if err != nil {
		return err
	}
	q, ok := parseMenu(scr)
	if !ok {
		return errors.New("the tab is not asking anything now")
	}
	if q.ID != id {
		return errors.New("the tab is asking something else now; look again")
	}
	if !q.Whole {
		return errors.New("the question is too long to answer from here; answer it on the PC")
	}
	if n < 1 || n > len(q.Options) || q.Options[n-1].N != n {
		return fmt.Errorf("no choice %d", n)
	}
	answeredMu.Lock()
	answered[id] = time.Now()
	answeredMu.Unlock()
	if _, err := tmux("send-keys", "-t", p.ID, fmt.Sprint(n)); err != nil {
		return err
	}
	for i := 0; i < 10; i++ {
		time.Sleep(150 * time.Millisecond)
		scr, err = capture(p.ID)
		if err != nil {
			return err
		}
		if q2, ok := parseMenu(scr); !ok || q2.ID != id {
			return nil // answered
		}
	}
	return errors.New("the tab did not take the answer; look at the PC")
}
