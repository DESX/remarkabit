package main

// A review (Markdown) as a sheet: its numbered findings, and the text around
// them. The numbers may be written as headings ("### 3. Title"), as a list
// ("3. text", "**3.** text") or bare at the start of a paragraph ("3 HIGH: text",
// only in sequence from 1). The first of these styles found, in that order, is
// the review's style; numbers in another style (steps inside a finding) are text.

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

type finding struct {
	Index   int    `json:"index"`   // position in the review, from 1: unique, what decisions refer to
	Item    string `json:"item"`    // the number as written (two lists in one review may both have a 1)
	Section string `json:"section"` // the heading above it, "" if none
	Title   string `json:"title"`   // its first sentence, short
	Text    string `json:"text"`    // all of it, plain text
}

type sheet struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`   // the file's name
	Sha256   string    `json:"sha256"` // of the file these findings were read from
	Title    string    `json:"title"`
	Intro    string    `json:"intro"` // text before the first finding
	Rest     string    `json:"rest"`  // text after or between findings that belongs to none
	Findings []finding `json:"findings"`
	// When this text was last known to be the review's current one (review.go).
	CurrentAt time.Time `json:"current_at"`
}

var (
	reHeading = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)\s*#*\s*$`)
	// "3. Title", "3) Title", "3: Title", or "Finding 3 Title" / "#3 Title";
	// not "3 things block the merge", which is a sentence.
	reNumHead  = regexp.MustCompile(`^(?:\*\*)?(?:(?:Finding\s+|#)(\d{1,3})(?:\*\*)?(?:[.):]\s*|\s+)|(\d{1,3})(?:\*\*)?[.):]\s*)(\S.*)$`)
	reNumList  = regexp.MustCompile(`^ {0,2}(\*\*)?(\d{1,3})[.)](\*\*)?\s+(\S.*)$`)
	reNumBare  = regexp.MustCompile(`^(\d{1,3}):?\s+(\S.*)$`)
	reFence    = regexp.MustCompile("^\\s*(```|~~~)")
	reBullet   = regexp.MustCompile(`^\s*[-*+]\s+`)
	reNested   = regexp.MustCompile(`^\s*\d{1,3}[.)]\s+`)
	reBold     = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reCode     = regexp.MustCompile("`([^`\n]+)`")
	reLink     = regexp.MustCompile(`!?\[([^\]\n]+)\]\((?:[^()\s]|\([^()\s]*\))+\)`)
	reSentence = regexp.MustCompile(`[.:;!?]\s`)
)

const (
	styleNone = iota
	styleHead
	styleList
	styleBare
)

// startOf reports whether line starts a finding in this style, with its number
// and the rest of the line. prev is the number of the finding before it.
func startOf(style int, line string, afterBlank bool, prev int) (n int, rest string, ok bool) {
	switch style {
	case styleHead:
		h := reHeading.FindStringSubmatch(line)
		if h == nil {
			return 0, "", false
		}
		m := reNumHead.FindStringSubmatch(h[2])
		if m == nil {
			return 0, "", false
		}
		n, _ = strconv.Atoi(m[1] + m[2])
		return n, m[3], true
	case styleList:
		m := reNumList.FindStringSubmatch(line)
		if m == nil {
			return 0, "", false
		}
		n, _ = strconv.Atoi(m[2])
		if m[1] != "" && m[3] == "" { // "**3. Title** text": keep the bold pair whole
			return n, "**" + m[4], true
		}
		return n, m[4], true
	case styleBare:
		m := reNumBare.FindStringSubmatch(line)
		if m == nil || !afterBlank {
			return 0, "", false
		}
		n, _ = strconv.Atoi(m[1])
		return n, m[2], n == prev+1
	}
	return 0, "", false
}

// eachLine calls f for every line, saying whether it is inside a code fence
// (the fence lines too) and whether it follows a blank line.
func eachLine(lines []string, f func(line string, fenced, afterBlank bool)) {
	fenced, blank := false, true
	for _, l := range lines {
		fence := reFence.MatchString(l)
		f(l, fenced || fence, blank)
		if fence {
			fenced = !fenced
		}
		blank = strings.TrimSpace(l) == ""
	}
}

func styleOf(lines []string) int {
	for _, style := range []int{styleHead, styleList, styleBare} {
		n, prev := 0, 0
		eachLine(lines, func(l string, fenced, afterBlank bool) {
			if fenced {
				return
			}
			if k, _, ok := startOf(style, l, afterBlank, prev); ok {
				n, prev = n+1, k
			}
		})
		// One bare number may be any sentence; two in sequence are a list.
		if n >= 2 || n == 1 && style != styleBare {
			return style
		}
	}
	return styleNone
}

// parseReview reads the findings; none is not an error (Findings is empty).
func parseReview(md string) sheet {
	md = strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\t", "    ")
	lines := strings.Split(md, "\n")
	style := styleOf(lines)
	s := sheet{Findings: []finding{}}
	var intro, rest, body []string
	cur, prev, label, level, section := (*finding)(nil), 0, 0, 0, ""
	flush := func() {
		if cur != nil {
			cur.Text = plainText(body)
			cur.Title = shortTitle(cur.Text)
			s.Findings = append(s.Findings, *cur)
		}
		cur, body = nil, nil
	}
	other := func(l string) {
		if len(s.Findings) == 0 {
			intro = append(intro, l)
		} else {
			rest = append(rest, l)
		}
	}
	eachLine(lines, func(l string, fenced, afterBlank bool) {
		if !fenced {
			if n, text, ok := startOf(style, l, afterBlank, prev); ok {
				flush()
				if n == prev { // Markdown lets a list number every item "1."
					label++
				} else {
					label = n
				}
				prev = n
				cur = &finding{Index: len(s.Findings) + 1, Item: strconv.Itoa(label), Section: section}
				if h := reHeading.FindStringSubmatch(l); h != nil {
					level = len(h[1])
				}
				body = []string{text}
				if style == styleHead {
					body = append(body, "")
				}
				return
			}
			if h := reHeading.FindStringSubmatch(l); h != nil {
				if style == styleHead && cur != nil && len(h[1]) > level {
					body = append(body, l) // a heading inside the finding
					return
				}
				flush()
				if s.Title == "" && len(s.Findings) == 0 {
					s.Title = strings.Join(strings.Fields(plainInline(h[2])), " ")
				} else {
					section = plainInline(h[2])
					other(l)
				}
				if style != styleBare { // numbering may start again under a new heading
					prev = 0
				}
				return
			}
			// In a list, a paragraph that is not indented ends the finding.
			if cur != nil && style != styleHead && afterBlank && strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "  ") {
				flush()
			}
		} else if cur != nil && style != styleHead && afterBlank && reFence.MatchString(l) && !strings.HasPrefix(l, "  ") {
			flush()
		}
		if cur != nil {
			body = append(body, l)
		} else {
			other(l)
		}
	})
	flush()
	s.Intro, s.Rest = plainText(intro), plainText(rest)
	return s
}

func plainInline(t string) string {
	t = reLink.ReplaceAllString(t, "$1")
	t = reBold.ReplaceAllString(t, "$1")
	return reCode.ReplaceAllString(t, "$1")
}

// plainText joins wrapped lines into paragraphs and drops the Markdown marks
// that read badly on paper; it never drops words. Code keeps its lines.
func plainText(lines []string) string {
	var out []string
	para := ""
	end := func() {
		if para != "" {
			out = append(out, plainInline(para))
		}
		para = ""
	}
	eachLine(lines, func(l string, fenced, _ bool) {
		t := strings.TrimSpace(l)
		switch {
		case fenced && reFence.MatchString(l):
			end()
		case fenced:
			out = append(out, strings.TrimRight(l, " "))
		case t == "":
			end()
		case reHeading.MatchString(l):
			end()
			out = append(out, plainInline(reHeading.FindStringSubmatch(l)[2]))
		case reBullet.MatchString(l):
			end()
			para = "• " + reBullet.ReplaceAllString(l, "")
		case reNested.MatchString(l):
			end()
			para = t
		case para == "":
			para = t
		default:
			para += " " + t
		}
	})
	end()
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// shortTitle is the first sentence, or its first 110 characters or so.
func shortTitle(text string) string {
	t, _, _ := strings.Cut(text, "\n")
	if len(t) > 24 {
		if m := reSentence.FindStringIndex(t[24:]); m != nil {
			t = t[:24+m[0]]
		}
	}
	r := []rune(t)
	if len(r) <= 110 {
		return t
	}
	t = string(r[:110])
	if i := strings.LastIndex(t, " "); i > 60 {
		t = t[:i]
	}
	return t + "…"
}
