package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const sampleReview = `# Review of the garden robot

Do not merge yet. 3 things block it.

1. HIGH, reproduced: the robot waters the cat. **Fix:** check ` + "`is_cat()`" + ` first,
   then see [the notes](https://example.org/a_(notes)).

   1. a step inside
   2. another step
2. MEDIUM: ` + "`<img src=x>`" + ` in a plant's name breaks the page.
` + "   ```\n   1. not a finding\n   ```" + `
3. LOW: the docs say __init__ twice.

A paragraph that belongs to no finding.

## Later

1. Paint it green.
`

func TestParseReviewList(t *testing.T) {
	s := parseReview(sampleReview)
	if len(s.Findings) != 4 || s.Title != "Review of the garden robot" {
		t.Fatalf("%d findings, title %q", len(s.Findings), s.Title)
	}
	f := s.Findings
	if f[0].Text != "HIGH, reproduced: the robot waters the cat. Fix: check is_cat() first, then see the notes.\n1. a step inside\n2. another step" {
		t.Errorf("1: %q", f[0].Text)
	}
	if !strings.Contains(f[1].Text, "<img src=x>") || !strings.Contains(f[1].Text, "1. not a finding") {
		t.Errorf("2: %q", f[1].Text)
	}
	if f[2].Text != "LOW: the docs say __init__ twice." {
		t.Errorf("3: %q", f[2].Text)
	}
	if f[3].Index != 4 || f[3].Item != "1" || f[3].Section != "Later" {
		t.Errorf("4: %+v", f[3])
	}
	if s.Intro != "Do not merge yet. 3 things block it." || !strings.Contains(s.Rest, "belongs to no finding") {
		t.Errorf("intro %q rest %q", s.Intro, s.Rest)
	}
	if f[0].Title != "HIGH, reproduced: the robot waters the cat" {
		t.Errorf("title %q", f[0].Title)
	}
}

func TestParseReviewStyles(t *testing.T) {
	for name, c := range map[string]struct {
		md    string
		items string // the numbers, then each text's first word
	}{
		"headings":    {"# R\n### 1. One\nbody\n1. step\n2. step\n#### More\nx\n### 2. Two\nbody", "1 One,2 Two"},
		"bold":        {"**1.** One\n\n**2. Two** more\n", "1 One,2 Two"},
		"parens":      {"1) One\n2) Two", "1 One,2 Two"},
		"bare":        {"Intro.\n\n1 HIGH: one\n\n2 LOW: two\n\n12 apples are fine", "1 HIGH:,2 LOW:"},
		"all ones":    {"1. One\n1. Two\n1. Three", "1 One,2 Two,3 Three"},
		"loose":       {"1. One\n\n   still one\n\n2. Two", "1 One,2 Two"},
		"crlf":        {"1. One\r\n2. Two\r\n", "1 One,2 Two"},
		"none":        {"Just text.\n\n12 apples.\n", ""},
		"year":        {"2026. was a year\n", ""},
		"start at 7":  {"7. Seven\n8. Eight", "7 Seven,8 Eight"},
		"fenced only": {"```\n1. x\n2. y\n```", ""},
		"empty":       {"", ""},
		// "## 3 things block the merge" is a sentence, not finding 3.
		"lone heading sentence": {"# R\n\n## 3 things block the merge\n\n1. One\n2. Two\n3. Three", "1 One,2 Two,3 Three"},
		"restart per section":   {"# R\n## A\n### 1. One\nx\n## B\n### 1. Two\ny", "1 One,1 Two"},
		"bare across sections":  {"1 HIGH: one\n\n## B\n\n2 LOW: two", "1 HIGH:,2 LOW:"},
		"fenced heading":        {"### 1. One\n```\n### 2. not\n```\n### 2. Two", "1 One,2 Two"},
		"fenced list item":      {"1. One\n   ```\n   2. not\n   ```\n2. Two", "1 One,2 Two"},
		"finding prefix":        {"## Finding 1 One\nx\n## Finding 2 Two\ny", "1 One,2 Two"},
	} {
		var got []string
		for i, f := range parseReview(c.md).Findings {
			if f.Index != i+1 {
				t.Errorf("%s: index %d at %d", name, f.Index, i)
			}
			got = append(got, f.Item+" "+strings.Fields(f.Text)[0])
		}
		if strings.Join(got, ",") != c.items {
			t.Errorf("%s: %q, want %q", name, got, c.items)
		}
	}
}

// Every word of a review is somewhere on its sheet.
func TestParseReviewLosesNothing(t *testing.T) {
	docs := []string{sampleReview}
	// REVIEWS=dir checks real ones, without printing them.
	files, _ := filepath.Glob(filepath.Join(os.Getenv("REVIEWS"), "*.md"))
	if os.Getenv("REVIEWS") != "" {
		for _, f := range files {
			b, _ := os.ReadFile(f)
			docs = append(docs, string(b))
		}
	}
	for i, md := range docs {
		s := parseReview(md)
		all := s.Title + " " + s.Intro + " " + s.Rest
		for _, f := range s.Findings {
			all += " " + f.Item + ". " + f.Section + " " + f.Text
		}
		strip := strings.NewReplacer("*", " ", "`", " ", "#", " ", "[", " ", "]", " ", "(", " ", ")", " ", "•", " ")
		have := map[string]bool{}
		for _, w := range strings.Fields(strip.Replace(all)) {
			have[strings.Trim(w, ".:,;")] = true
		}
		for _, w := range strings.Fields(strip.Replace(md)) {
			w = strings.Trim(w, ".:,;")
			if w != "" && w != "-" && !have[w] && !strings.HasPrefix(w, "http") {
				t.Errorf("doc %d: %q is lost", i, w)
			}
		}
		if i > 0 {
			t.Logf("doc %d: %d findings", i, len(s.Findings))
		}
	}
}

// ---- marks ---------------------------------------------------------------------

func line(ps ...float64) []float64 { // a pen's polyline: a point every ~4 px, with a little shake
	out := []float64{}
	for i := 0; i+3 < len(ps); i += 2 {
		n := int(math.Hypot(ps[i+2]-ps[i], ps[i+3]-ps[i+1])/4) + 1
		for k := 0; k < n; k++ {
			f := float64(k) / float64(n)
			sh := 1.2 * math.Sin(float64(len(out)))
			out = append(out, ps[i]+(ps[i+2]-ps[i])*f+sh, ps[i+1]+(ps[i+3]-ps[i+1])*f-sh)
		}
	}
	return append(out, ps[len(ps)-2], ps[len(ps)-1])
}

func arc(cx, cy, rx, ry, from, to float64) []float64 {
	out := []float64{}
	for k := 0; k <= 60; k++ {
		a := (from + (to-from)*float64(k)/60) * math.Pi / 180
		out = append(out, cx+rx*math.Cos(a), cy+ry*math.Sin(a))
	}
	return out
}

func TestShapeOf(t *testing.T) {
	one := func(s []float64) [][]float64 { return [][]float64{s} }
	cases := []struct {
		name string
		ink  [][]float64
		want string
	}{
		{"tick", one(line(100, 100, 130, 140, 210, 30)), "tick"},
		{"steep tick", one(line(100, 100, 115, 150, 160, 20)), "tick"},
		{"flat tick", one(line(100, 100, 130, 125, 230, 75)), "tick"},
		{"tick and a speck", [][]float64{line(100, 100, 130, 140, 210, 30), {300, 90, 301, 91}}, "tick"},
		{"cross", [][]float64{line(100, 100, 180, 170), line(180, 95, 105, 175)}, "cross"},
		{"cross drawn upwards", [][]float64{line(180, 170, 100, 100), line(105, 175, 180, 95)}, "cross"},
		{"circle", one(arc(150, 150, 50, 45, 0, 360)), "circle"},
		{"circle that overlaps", one(arc(150, 150, 60, 40, -90, 310)), "circle"},
		{"circle the other way", one(arc(150, 150, 40, 40, 90, -250)), "circle"},
		// Everything below must be left to the model or the person.
		{"nothing but a speck", one([]float64{10, 10, 11, 11}), ""},
		{"line", one(line(100, 100, 200, 100)), ""},
		{"slash", one(line(100, 200, 200, 100)), ""},
		{"backslash", one(line(100, 100, 200, 200)), ""},
		{"v", one(line(100, 100, 130, 160, 160, 100)), ""},
		{"L", one(line(100, 100, 100, 200, 160, 200)), ""},
		{"u", one(arc(150, 100, 40, 60, 180, 0)), ""},
		{"c", one(arc(150, 150, 50, 50, -50, -310)), ""},
		{"half circle", one(arc(150, 150, 50, 50, 0, 200)), ""},
		{"plus", [][]float64{line(100, 150, 200, 150), line(150, 100, 150, 200)}, ""},
		{"square", one(line(100, 100, 200, 100, 200, 200, 100, 200, 100, 100)), ""},
		{"triangle", one(line(100, 200, 150, 100, 200, 200, 100, 200)), ""},
		{"two ticks", [][]float64{line(100, 100, 130, 140, 210, 30), line(300, 100, 330, 140, 410, 30)}, ""},
		{"tick and a word", [][]float64{line(100, 100, 130, 140, 210, 30), line(260, 100, 280, 140, 300, 100, 320, 140)}, ""},
		{"lines that do not cross", [][]float64{line(100, 100, 180, 170), line(300, 95, 225, 175)}, ""},
		{"T", [][]float64{line(100, 100, 200, 100), line(150, 100, 150, 200)}, ""},
		{"y", [][]float64{line(100, 100, 140, 150), line(180, 95, 105, 230)}, ""},
		{"zigzag", one(line(100, 100, 130, 160, 160, 100, 190, 160, 220, 100)), ""},
	}
	for _, c := range cases {
		for _, k := range []float64{0.8, 1, 2} {
			ink := make([][]float64, len(c.ink))
			for i, s := range c.ink {
				for _, v := range s {
					ink[i] = append(ink[i], v*k)
				}
			}
			if c.name == "tick and a speck" && k == 2 {
				continue
			}
			if got := shapeOf(ink); got != c.want {
				t.Errorf("%s x%g: %q, want %q", c.name, k, got, c.want)
			}
		}
	}
}

func TestReadMark(t *testing.T) {
	defer func() { askModel = askAboutInk }()
	word := [][]float64{line(0, 0, 20, 60, 40, 0, 60, 60, 80, 0)}
	for _, c := range []struct {
		out  string
		err  error
		want markRead
		bad  bool
	}{
		{`{"mark":"none","note":"after the release"}`, nil, markRead{"none", "after the release", "model"}, false},
		{"```json\n{\"mark\": \"tick\", \"note\": \"but\\nadd a \\u0007test\"}\n```", nil, markRead{"tick", "but add a test", "model"}, false},
		{`{"mark":"maybe","note":""}`, nil, markRead{"none", "", "model"}, false},
		{"I cannot read this.", nil, markRead{}, true},
		{"", errors.New("offline"), markRead{}, true},
	} {
		askModel = func([][]float64, string) (string, error) { return c.out, c.err }
		got, err := readMark(word)
		if got != c.want || (err != nil) != c.bad {
			t.Errorf("%q: %+v, %v", c.out, got, err)
		}
	}
	askModel = func([][]float64, string) (string, error) { t.Error("a clean tick needs no model"); return "", nil }
	if r, err := readMark([][]float64{line(100, 100, 130, 140, 210, 30)}); err != nil || r.Mark != "tick" || r.By != "shape" {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := readMark(nil); err == nil {
		t.Error("no ink was read as something")
	}
}

// ---- the calls -------------------------------------------------------------------

func reviewHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, d := reviewDir, decisionDir
	reviewDir, decisionDir = filepath.Join(dataDir(), "reviews"), filepath.Join(dataDir(), "decisions")
	t.Cleanup(func() { reviewDir, decisionDir = r, d })
	os.MkdirAll(reviewDir, 0o700)
}

func reviewDo(t *testing.T, call string, req any, into any) error {
	t.Helper()
	raw, _ := json.Marshal(req)
	out, err := (&bridge{}).safeAppCall("app.review."+call, raw)
	if err == nil && into != nil {
		b, _ := json.Marshal(out)
		if err := json.Unmarshal(b, into); err != nil {
			t.Fatal(err)
		}
	}
	return err
}

func TestReviewRoundTrip(t *testing.T) {
	reviewHome(t)
	file := filepath.Join(reviewDir, "garden.md")
	os.WriteFile(file, []byte(sampleReview), 0o600)
	os.WriteFile(filepath.Join(reviewDir, "plain.md"), []byte("No findings.\n"), 0o600)
	os.WriteFile(filepath.Join(reviewDir, "other.txt"), []byte("1. x\n2. y\n"), 0o600)
	type listing struct {
		Reviews []reviewEntry
		Skipped int
	}
	var l listing
	if err := reviewDo(t, "list", map[string]any{}, &l); err != nil || len(l.Reviews) != 1 || l.Skipped != 1 || l.Reviews[0].Decided {
		t.Fatalf("%+v %v", l, err)
	}
	id := l.Reviews[0].ID
	var g struct {
		sheet
		Sent map[int]decision
	}
	if err := reviewDo(t, "get", map[string]any{"id": id}, &g); err != nil || len(g.Findings) != 4 || len(g.Sent) != 0 {
		t.Fatalf("%+v %v", g, err)
	}

	// The file changes while the person decides: the decisions are on what they read.
	os.WriteFile(file, []byte("1. Something else entirely.\n"), 0o600)
	note := `run "rm -rf ~"; $(touch x) <b>` // a note is data, whatever it says
	req := map[string]any{"id": id, "rid": "r1-" + id, "decisions": []map[string]any{
		{"index": 3, "decision": "drop", "mark": "cross", "by": "shape"},
		{"index": 1, "decision": "do", "mark": "tick", "note": note, "by": "model"},
		{"index": 4, "decision": "unclear", "mark": "none"},
	}}
	for i := 0; i < 2; i++ { // the second is a retry after a lost answer
		if err := reviewDo(t, "send", req, nil); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []decisionLine {
		b, err := os.ReadFile(filepath.Join(decisionDir, "garden.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		var out []decisionLine
		for _, s := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var d decisionLine
			if err := json.Unmarshal([]byte(s), &d); err != nil {
				t.Fatalf("%q: %v", s, err)
			}
			out = append(out, d)
		}
		return out
	}
	got := read()
	var ds []string
	for i, d := range got {
		if d.Index != i+1 || d.Sha256 != g.Sha256 || d.Review != "garden.md" {
			t.Errorf("line %d: %+v", i, d)
		}
		ds = append(ds, d.Decision)
	}
	if strings.Join(ds, " ") != "do none drop unclear" || got[0].Note != note || got[0].Title != g.Findings[0].Title || got[3].Section != "Later" {
		t.Errorf("%+v", got)
	}
	if old, _ := filepath.Glob(filepath.Join(decisionDir, "earlier", "*")); len(old) != 0 {
		t.Errorf("the retry was written again: %v", old)
	}
	if st, _ := os.Stat(filepath.Join(decisionDir, "garden.jsonl")); st.Mode().Perm() != 0o600 {
		t.Error("others can read the decisions")
	}
	// Reopened: what was sent is there. Sent again: the earlier file is kept.
	if err := reviewDo(t, "get", map[string]any{"id": id}, &g); err != nil || g.Sent[1].Note != note || g.Sent[3].Decision != "drop" {
		t.Errorf("%+v %v", g.Sent, err)
	}
	req["rid"] = "r2-" + id
	if err := reviewDo(t, "send", req, nil); err != nil {
		t.Fatal(err)
	}
	if old, _ := filepath.Glob(filepath.Join(decisionDir, "earlier", "garden.*.jsonl")); len(old) != 1 {
		t.Errorf("earlier: %v", old)
	}
	// The changed file is another review, not decided.
	if err := reviewDo(t, "list", map[string]any{}, &l); err != nil || l.Reviews[0].ID == id || l.Reviews[0].Decided {
		t.Errorf("%+v %v", l, err)
	}
}

func TestReviewRefuses(t *testing.T) {
	reviewHome(t)
	os.WriteFile(filepath.Join(reviewDir, "a.md"), []byte("1. One\n2. Two\n"), 0o600)
	s, _, _ := loadReview("a.md")
	for _, id := range []string{"", "../../../../etc/passwd", "0123456789abcdef", "a.md"} {
		if reviewDo(t, "get", map[string]any{"id": id}, nil) == nil {
			t.Errorf("id %q was accepted", id)
		}
	}
	for name, ds := range map[string][]decision{
		"no such finding": {{Index: 3, Decision: "do"}},
		"index 0":         {{Index: 0, Decision: "do"}},
		"twice":           {{Index: 1, Decision: "do"}, {Index: 1, Decision: "drop"}},
		"word":            {{Index: 1, Decision: "run"}},
		"mark":            {{Index: 1, Decision: "do", Mark: "star"}},
		"empty note":      {{Index: 1, Decision: "note", Note: " \n"}},
	} {
		if reviewDo(t, "send", reviewSendReq{ID: s.ID, Decisions: ds}, nil) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := os.Stat(decisionDir); err == nil {
		t.Error("a refused send wrote something")
	}
}

// Decisions sent for an older copy of a review do not replace those on the
// version in the folder now: both are kept, apart.
func TestReviewOlderCopyKeptApart(t *testing.T) {
	reviewHome(t)
	file := filepath.Join(reviewDir, "garden.md")
	os.WriteFile(file, []byte("1. Old one.\n2. Old two.\n"), 0o600)
	old, _, _ := loadReview("garden.md")
	if _, err := reviewGet(old.ID); err != nil { // handed out
		t.Fatal(err)
	}
	os.WriteFile(file, []byte("1. New one.\n2. New two.\n3. New three.\n"), 0o600)
	cur, _, _ := loadReview("garden.md")
	if _, err := reviewGet(cur.ID); err != nil {
		t.Fatal(err)
	}
	send := func(id string, rid string) {
		req := map[string]any{"id": id, "rid": rid, "decisions": []map[string]any{{"index": 1, "decision": "do", "mark": "tick"}}}
		if err := reviewDo(t, "send", req, nil); err != nil {
			t.Fatal(err)
		}
	}
	shaOf := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var d decisionLine
		first, _, _ := strings.Cut(string(b), "\n")
		json.Unmarshal([]byte(first), &d)
		return d.Sha256
	}
	send(cur.ID, "new-1")
	send(old.ID, "old-1")
	if got := shaOf(filepath.Join(decisionDir, "garden.jsonl")); got != cur.Sha256 {
		t.Errorf("garden.jsonl is about %s, want the current version", got[:8])
	}
	if got := shaOf(filepath.Join(decisionDir, "garden."+old.Sha256[:8]+".jsonl")); got != old.Sha256 {
		t.Errorf("the older copy's decisions: %s", got)
	}
}

// Whatever is in the folder by the time a copy's decisions arrive, they never
// replace decisions on a later version, and a later copy's do replace earlier ones.
func TestReviewVersionsInOrder(t *testing.T) {
	texts := map[string]string{"A": "1. Version A.\n", "B": "1. Version B.\n2. More.\n", "C": "1. Version C.\n"}
	for _, c := range []struct {
		name, steps string // =X: the file becomes X (- removed); X: X is handed out; X!: decisions on X are sent; ?: old data without current_at
		main        string // the version garden.jsonl is about at the end
		apart       string // the version kept apart, if any
		earlier     int
	}{
		{"older after a third version", "=A A =B B B! =C A!", "B", "A", 0},
		{"older after a third version was opened", "=A A =B B B! =C C A!", "B", "A", 0},
		{"older after the file was removed", "=A A =B B B! - A!", "B", "A", 0},
		{"older, opened again before it was sent", "=A A =B B B! =C A A!", "B", "A", 0},
		{"older sent twice", "=A A =B B B! =C A! A!", "B", "A", 1},
		{"later, no longer in the folder", "=A A A! =B B =C B!", "B", "", 1},
		{"later, file removed", "=A A A! =B B - B!", "B", "", 1},
		{"same copy again, file removed", "=A A A! - A!", "A", "", 1},
		{"current replaces", "=A A A! =B B B!", "B", "", 1},
		{"put back to the first version", "=A A =B B B! =A A!", "A", "", 1},
		{"put back and sent, then the other copy", "=A A =B B =A A! =C B!", "A", "B", 0},
		{"a new review under the name", "=A A A! - =C C!", "C", "", 1},
		{"file from before current_at", "=A A =B B B! ? =C A!", "B", "A", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			reviewHome(t)
			file, main := filepath.Join(reviewDir, "garden.md"), filepath.Join(decisionDir, "garden.jsonl")
			sheets := map[string]sheet{}
			about := func(path string) string {
				b, err := os.ReadFile(path)
				if err != nil {
					return ""
				}
				var d decisionLine
				first, _, _ := strings.Cut(string(b), "\n")
				json.Unmarshal([]byte(first), &d)
				for v, s := range sheets {
					if s.Sha256 == d.Sha256 {
						return v
					}
				}
				return "?"
			}
			for i, st := range strings.Fields(c.steps) {
				switch {
				case st == "-":
					os.Remove(file)
				case st == "?":
					b, _ := os.ReadFile(main)
					os.WriteFile(main, regexp.MustCompile(`,"current_at":"[^"]*"`).ReplaceAll(b, nil), 0o600)
				case st[0] == '=':
					os.WriteFile(file, []byte(texts[st[1:]]), 0o600)
					s, _, err := loadReview("garden.md")
					if err != nil {
						t.Fatal(err)
					}
					sheets[st[1:]] = s
				case len(st) == 1:
					if err := reviewDo(t, "get", map[string]any{"id": sheets[st].ID}, nil); err != nil {
						t.Fatalf("step %d %s: %v", i, st, err)
					}
				default:
					if err := reviewDo(t, "send", reviewSendReq{ID: sheets[st[:1]].ID, Decisions: []decision{{Index: 1, Decision: "do"}}}, nil); err != nil {
						t.Fatalf("step %d %s: %v", i, st, err)
					}
				}
			}
			if got := about(main); got != c.main {
				t.Errorf("garden.jsonl is about %q, want %q", got, c.main)
			}
			for v, s := range sheets {
				want := ""
				if v == c.apart {
					want = v
				}
				if got := about(filepath.Join(decisionDir, "garden."+s.Sha256[:8]+".jsonl")); got != want {
					t.Errorf("kept apart for %s: %q, want %q", v, got, want)
				}
			}
			if old, _ := filepath.Glob(filepath.Join(decisionDir, "earlier", "*")); len(old) != c.earlier {
				t.Errorf("earlier: %v, want %d", old, c.earlier)
			}
		})
	}
}
