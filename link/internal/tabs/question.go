package tabs

// Questions a Claude Code tab is asking (permission prompts and other numbered
// menus), so pen chat can show them on the tablet and answer them.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Question is a numbered menu showing in a tab.
type Question struct {
	Text    string   `json:"text"`    // what is asked, e.g. "Read file  Read(/x.png)  Do you want to proceed?"
	Options []Option `json:"options"` // the numbered choices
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
// the text above them back to the previous blank-separated block start or rule.
func parseMenu(screen string) (Question, bool) {
	if !menuShowing(screen) {
		return Question{}, false
	}
	lines := lastLines(screen, 40)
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
	for i := first - 1; i >= 0 && len(text) < 12; i-- {
		l := strings.TrimSpace(lines[i])
		if ruleRe.MatchString(lines[i]) {
			if strings.Contains(lines[i], "╌") {
				continue // a dashed rule separates the tool from the question
			}
			break // a solid rule starts the menu box
		}
		if l != "" {
			text = append([]string{l}, text...)
		}
	}
	for i, t := range text {
		text[i] = strings.Join(strings.Fields(strings.Trim(t, "│ ")), " ") // screen padding and box edges
	}
	return Question{Text: strings.Join(text, "  "), Options: opts}, true
}

// Answer picks option n of the question showing in target, which must still
// be the question the caller saw (text). The number key moves the menu to that
// option; Enter is pressed only once the menu shows it chosen.
func Answer(target string, n int, text string) error {
	p, err := resolve(target)
	if err != nil {
		return err
	}
	scr, err := capture(p.ID)
	if err != nil {
		return err
	}
	q, ok := parseMenu(scr)
	if !ok {
		return errors.New("the tab is not asking anything now")
	}
	if q.Text != text {
		return errors.New("the tab is asking something else now; look again")
	}
	if n < 1 || n > len(q.Options) || q.Options[n-1].N != n {
		return fmt.Errorf("no choice %d", n)
	}
	if _, err := tmux("send-keys", "-t", p.ID, fmt.Sprint(n)); err != nil {
		return err
	}
	for i := 0; i < 10; i++ {
		time.Sleep(150 * time.Millisecond)
		scr, err = capture(p.ID)
		if err != nil {
			return err
		}
		q2, ok := parseMenu(scr)
		if !ok || q2.Text != text {
			return nil // the number key answered it by itself
		}
		if selected(scr, n) {
			_, err := tmux("send-keys", "-t", p.ID, "Enter")
			return err
		}
	}
	return errors.New("the menu did not move to that choice")
}

// selected: the menu's cursor (❯) is on option n.
func selected(screen string, n int) bool {
	for _, l := range lastLines(screen, 40) {
		if m := optionRe.FindStringSubmatch(l); m != nil && strings.Contains(l, "❯") {
			return int(m[1][0]-'0') == n
		}
	}
	return false
}
