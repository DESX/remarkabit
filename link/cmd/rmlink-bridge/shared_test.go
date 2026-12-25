package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"remarkabit/link/internal/wire"
	"strings"
	"testing"
	"time"

	"remarkabit/link/internal/tabs"
)

func sharedHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
}

func docOf(t *testing.T, r map[string]any) diagramDoc {
	t.Helper()
	var d diagramDoc
	if err := json.Unmarshal(r["doc"].(json.RawMessage), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func ids(d diagramDoc) string {
	var out []string
	for _, it := range d["items"].([]any) {
		out = append(out, it.(map[string]any)["id"].(string))
	}
	return strings.Join(out, ",")
}

func ops(t *testing.T, s string) []json.RawMessage {
	t.Helper()
	var o []json.RawMessage
	if err := json.Unmarshal([]byte(s), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestDiagramCreatedEmpty(t *testing.T) {
	sharedHome(t)
	r, err := diagramGet("", 0)
	if err != nil {
		t.Fatal(err)
	}
	d := docOf(t, r)
	if d["v"].(float64) != 1 || len(d["items"].([]any)) != 0 || r["error"] != "" {
		t.Fatalf("got %v", r)
	}
	st, err := os.Stat(diagramDir())
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("dir: %v %v", st, err)
	}
	if st, _ := os.Stat(diagramFile()); st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", st.Mode())
	}
}

func TestDiagramOps(t *testing.T) {
	sharedHome(t)
	r, err := diagramEdit(ops(t, `[
		{"op":"add","item":{"id":"u1","by":"user","kind":"stroke","pts":[10,20,30,40],"lw":5,"pressure":[1,2]}},
		{"op":"add","item":{"id":"a1","by":"agent","kind":"rect","x":100,"y":100,"w":50,"h":40,"label":"A"}},
		{"op":"add","item":{"id":"a2","kind":"text","x":0,"y":0,"text":"hi"}},
		{"op":"add","item":{"id":"a1","kind":"text","x":0,"y":0,"text":"dup"}},
		{"op":"move","id":"u1","dx":5,"dy":-5},
		{"op":"move","id":"a1","dx":10,"dy":20},
		{"op":"move","id":"nosuch","dx":1,"dy":1},
		{"op":"delete","id":"a2"},
		{"op":"delete","id":"nosuch"}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	d := docOf(t, r)
	if got := ids(d); got != "u1,a1" {
		t.Fatalf("ids %s", got)
	}
	items := d["items"].([]any)
	u1, a1 := items[0].(map[string]any), items[1].(map[string]any)
	if pts := u1["pts"].([]any); pts[0].(float64) != 15 || pts[1].(float64) != 15 || pts[2].(float64) != 35 || pts[3].(float64) != 35 {
		t.Fatalf("pts %v", pts)
	}
	if a1["x"].(float64) != 110 || a1["y"].(float64) != 120 || a1["label"] != "A" || a1["w"].(float64) != 50 {
		t.Fatalf("a1 %v", a1)
	}
	if _, ok := u1["pressure"]; !ok {
		t.Fatal("unknown field dropped")
	}
	if r["rev"] != diagramRev(mustRead(t, diagramFile())) {
		t.Fatal("rev is not the file's")
	}

	for _, bad := range []string{
		`[{"op":"move","id":"u1"}]`,
		`[{"op":"delete"}]`,
		`[{"op":"spin","id":"u1"}]`,
		`[{"op":"add","item":{"id":"a9","kind":"blob"}}]`,
		`[{"op":"add","item":{"id":"a9","kind":"rect","x":"1","y":1,"w":1,"h":1}}]`,
		`[{"op":"add","item":{"kind":"text","x":1,"y":1,"text":"x"}}]`,
		`[{"op":"add","item":{"id":"a9","kind":"line","pts":[1,2]}}]`,
		`[{"op":"add","item":{"id":"a9","kind":"stroke","pts":[1,2],"lw":"thick"}}]`,
		`[{"op":"add","item":{"id":"a9","kind":"text","x":1,"y":1,"text":"ok"}}, {"op":"move","id":"u1","dx":"a","dy":1}]`,
	} {
		before := mustRead(t, diagramFile())
		if _, err := diagramEdit(ops(t, bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
		if string(mustRead(t, diagramFile())) != string(before) {
			t.Errorf("a refused edit changed the file: %s", bad)
		}
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDiagramUnknownFieldsKept(t *testing.T) {
	sharedHome(t)
	os.MkdirAll(diagramDir(), 0o700)
	os.WriteFile(diagramFile(), []byte(`{"v":1,"size":[800,600],"title":"plan","items":[
		{"id":"a1","by":"agent","kind":"ellipse","x":1,"y":2,"w":3,"h":4,"style":{"fill":"grey"}}]}`), 0o600)
	r, err := diagramEdit(ops(t, `[{"op":"add","item":{"id":"u1","kind":"stroke","pts":[1,1],"extra":true}}]`))
	if err != nil {
		t.Fatal(err)
	}
	d := docOf(t, r)
	if d["title"] != "plan" || d["items"].([]any)[0].(map[string]any)["style"].(map[string]any)["fill"] != "grey" ||
		d["items"].([]any)[1].(map[string]any)["extra"] != true {
		t.Fatalf("lost fields: %v", d)
	}
}

func TestDiagramBadAgentEdit(t *testing.T) {
	sharedHome(t)
	if _, err := diagramEdit(ops(t, `[{"op":"add","item":{"id":"u1","kind":"stroke","pts":[1,1,2,2]}}]`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"v":1,"items":[{"id":"a1","kind":"rect"`,
		`{"v":2,"items":[]}`,
		`{"v":1,"items":[{"id":"a1","kind":"hexagon"}]}`,
		`{"v":1,"items":[{"id":7,"kind":"text","x":1,"y":1,"text":"x"}]}`,
		`{"v":1,"items":[{"id":"a1","kind":"rect","x":1,"y":1,"w":"wide","h":1}]}`,
	} {
		os.WriteFile(diagramFile(), []byte(bad), 0o600)
		r, err := diagramGet("", 0)
		if err != nil {
			t.Fatal(err)
		}
		e := r["error"].(string)
		if e == "" || strings.Contains(e, "\n") || ids(docOf(t, r)) != "u1" {
			t.Fatalf("%s: got %v", bad, r)
		}
		if r["rev"] != diagramRev([]byte(bad)) {
			t.Fatal("rev should be the broken file's")
		}
	}
	// The last good one survives a bridge restart.
	shared.good, shared.goodHome = nil, ""
	r, _ := diagramGet("", 0)
	if ids(docOf(t, r)) != "u1" || r["error"] == "" {
		t.Fatalf("after restart: %v", r)
	}
	// An edit on a broken file applies to the last good diagram and repairs the file.
	r, err := diagramEdit(ops(t, `[{"op":"add","item":{"id":"u2","kind":"stroke","pts":[5,5]}}]`))
	if err != nil {
		t.Fatal(err)
	}
	if ids(docOf(t, r)) != "u1,u2" {
		t.Fatalf("edit: %v", r)
	}
	if g, _ := diagramGet("", 0); g["error"] != "" || ids(docOf(t, g)) != "u1,u2" {
		t.Fatalf("not repaired: %v", g)
	}
}

func TestDiagramLongPoll(t *testing.T) {
	sharedHome(t)
	r, _ := diagramGet("", 0)
	rev := r["rev"].(string)
	start := time.Now()
	r, _ = diagramGet(rev, 1)
	if time.Since(start) < 900*time.Millisecond || r["rev"] != rev {
		t.Fatalf("did not wait: %v", time.Since(start))
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		writeAtomic(diagramFile(), []byte(`{"v":1,"size":[10,10],"items":[{"id":"a1","by":"agent","kind":"text","x":1,"y":1,"text":"hi"}]}`))
	}()
	start = time.Now()
	r, _ = diagramGet(rev, 5)
	if el := time.Since(start); el > 3*time.Second || r["rev"] == rev || ids(docOf(t, r)) != "a1" {
		t.Fatalf("after %v: %v", el, r)
	}
}

func TestDiagramNewArchives(t *testing.T) {
	sharedHome(t)
	diagramEdit(ops(t, `[{"op":"add","item":{"id":"u1","kind":"stroke","pts":[1,1]}}]`))
	old := mustRead(t, diagramFile())
	r, err := diagramNew()
	if err != nil {
		t.Fatal(err)
	}
	if ids(docOf(t, r)) != "" || docOf(t, r)["v"].(float64) != 1 {
		t.Fatalf("new: %v", r)
	}
	arch, _ := filepath.Glob(filepath.Join(diagramDir(), "archive", "*.json"))
	if len(arch) != 1 || string(mustRead(t, arch[0])) != string(old) {
		t.Fatalf("archive: %v", arch)
	}
}

const sampleDiagram = `{"v":1,"size":[1540,1500],"items":[
	{"id":"u17","by":"user","kind":"stroke","pts":[100,120,130,125,160,140],"lw":6},
	{"id":"u18","by":"user","kind":"stroke","pts":[300,300]},
	{"id":"a1","by":"agent","kind":"rect","x":200,"y":300,"w":360,"h":160,"label":"Start & <go>","r":12},
	{"id":"a2","by":"agent","kind":"ellipse","x":800,"y":300,"w":300,"h":160,"label":"End","lw":2},
	{"id":"a3","by":"agent","kind":"line","pts":[560,380,800,380],"arrow":"both","dash":true},
	{"id":"a4","by":"agent","kind":"text","x":200,"y":520,"text":"first try\nsecond \"line\"","size":40}]}`

func TestDiagramSVG(t *testing.T) {
	d, err := parseDiagram([]byte(sampleDiagram))
	if err != nil {
		t.Fatal(err)
	}
	svg := diagramSVG(d)
	for _, want := range []string{
		`width="1540" height="1500"`,
		`<rect x="200" y="300" width="360" height="160" rx="12" ry="12"`,
		`<ellipse cx="950" cy="380" rx="150" ry="80"`,
		`<polyline points="560,380 800,380" stroke-width="4" stroke-dasharray="16 12"/>`,
		`<polygon points="800,380 `, `<polygon points="560,380 `,
		`Start &amp; &lt;go&gt;`,
		`<tspan x="200" dy="0">first try</tspan><tspan x="200" dy="48">second &quot;line&quot;</tspan>`,
		`<polyline points="100,120 130,125 160,140" stroke-width="6"/>`,
		`<ellipse cx="950" cy="380" rx="150" ry="80" stroke-width="2"/>`,
		`<circle cx="300" cy="300" r="2.5"`,
		`stroke-linecap="round"`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("svg lacks %s\n%s", want, svg)
		}
	}
	if strings.Contains(svg, "<go>") {
		t.Error("text not escaped")
	}
}

func TestDiagramPNG(t *testing.T) {
	if _, err := os.Stat("/usr/bin/convert"); err != nil {
		t.Skip("no ImageMagick")
	}
	sharedHome(t)
	os.MkdirAll(diagramDir(), 0o700)
	os.WriteFile(diagramFile(), []byte(sampleDiagram), 0o600)
	p, err := renderDiagram()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() < 1000 || b.Dx() > 1540 {
		t.Fatalf("size %v", b)
	}
	if _, err := os.Stat(filepath.Join(diagramDir(), "current.svg")); err != nil {
		t.Fatal(err)
	}
}

func TestConnectorValidation(t *testing.T) {
	for _, c := range []struct {
		item string
		ok   bool
	}{
		{`{"id":"a1","kind":"line","pts":[1,2,3,4]}`, true},
		{`{"id":"a1","kind":"line","pts":[1,2]}`, false},
		{`{"id":"a1","kind":"line","from":"a2","pts":[1,2]}`, true},
		{`{"id":"a1","kind":"line","to":"a2","pts":[1,2]}`, true},
		{`{"id":"a1","kind":"line","from":"a2"}`, false},
		{`{"id":"a1","kind":"line","from":"a2","pts":[]}`, false},
		{`{"id":"a1","kind":"line","from":"a2","to":"a3"}`, true},
		{`{"id":"a1","kind":"line","from":"a2","to":"a3","pts":[]}`, true},
		{`{"id":"a1","kind":"line","from":"a2","to":"a3","pts":[5,5,6,6]}`, true},
		{`{"id":"a1","kind":"line","from":"a2","to":"a3","pts":[5]}`, false},
		{`{"id":"a1","kind":"line","from":"a2","to":"a3","pts":"x"}`, false},
		{`{"id":"a1","kind":"line","from":7,"to":"a3"}`, false},
		{`{"id":"a1","kind":"line","from":"a2","to":["a3"]}`, false},
		{`{"id":"a1","kind":"line","from":"nosuch","to":"gone","arrow":"both"}`, true},
	} {
		var m map[string]any
		if err := json.Unmarshal([]byte(c.item), &m); err != nil {
			t.Fatal(err)
		}
		if err := validateItem(m); (err == nil) != c.ok {
			t.Errorf("%s: got %v, want ok=%v", c.item, err, c.ok)
		}
	}
}

func svgNums(t *testing.T, svg, prefix string) []float64 {
	t.Helper()
	i := strings.Index(svg, prefix)
	if i < 0 {
		t.Fatalf("no %s in\n%s", prefix, svg)
	}
	rest := svg[i+len(prefix):]
	rest = rest[:strings.Index(rest, `"`)]
	var out []float64
	for _, f := range strings.FieldsFunc(rest, func(r rune) bool { return r == ' ' || r == ',' }) {
		var v float64
		if _, err := fmt.Sscan(f, &v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.6 }

func TestConnectorSVG(t *testing.T) {
	// a1: rect centre (200,200), half size 100x50. a2: ellipse centre (600,300), radii 100x50.
	d, err := parseDiagram([]byte(`{"v":1,"items":[
		{"id":"a1","by":"agent","kind":"rect","x":100,"y":150,"w":200,"h":100},
		{"id":"a2","by":"agent","kind":"ellipse","x":500,"y":250,"w":200,"h":100},
		{"id":"c1","by":"agent","kind":"line","from":"a1","to":"a2"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	svg := diagramSVG(d)
	p := svgNums(t, svg, `<polyline points="`)
	if len(p) != 4 {
		t.Fatalf("points %v", p)
	}
	// Direction (400,100): leaves the rect at x = 300, y = 225.
	if !near(p[0], 300) || !near(p[1], 225) {
		t.Errorf("start %v,%v not on the rect's right edge", p[0], p[1])
	}
	// Ellipse, direction (-400,-100): t = 1/sqrt(16+4) -> (510.6, 277.6).
	if !near(p[2], 510.6) || !near(p[3], 277.6) {
		t.Errorf("end %v,%v", p[2], p[3])
	}
	if dx, dy := (p[2]-600)/100, (p[3]-300)/50; math.Abs(dx*dx+dy*dy-1) > 0.02 {
		t.Errorf("end is not on the ellipse: %v", dx*dx+dy*dy)
	}
	// Arrow defaults to end: a head whose tip is at the end point.
	if !strings.Contains(svg, `<polygon points="`+fnum(p[2])+","+fnum(p[3])) {
		t.Errorf("no arrow head at the end:\n%s", svg)
	}

	// With a bend, each end aims at the nearest point; a dangling end falls
	// back to pts; text has an estimated box; can't-resolve lines are skipped.
	d, _ = parseDiagram([]byte(`{"v":1,"items":[
		{"id":"a1","by":"agent","kind":"rect","x":100,"y":150,"w":200,"h":100},
		{"id":"t1","by":"agent","kind":"text","x":0,"y":0,"text":"ab\nabcd","size":10},
		{"id":"c1","by":"agent","kind":"line","from":"a1","pts":[200,400],"to":"gone","arrow":"none"},
		{"id":"c2","by":"agent","kind":"line","from":"t1","pts":[12,100]},
		{"id":"c3","by":"agent","kind":"line","from":"a1","to":"gone"}]}`))
	svg = diagramSVG(d)
	if n := strings.Count(svg, "<polyline"); n != 2 {
		t.Fatalf("%d polylines:\n%s", n, svg)
	}
	if !strings.Contains(svg, `<polyline points="200,250 200,400"`) {
		t.Errorf("bent/dangling connector:\n%s", svg)
	}
	// text box: w = 4*10*0.6 = 24, h = 2*10*1.25 = 25; centre (12,12.5), straight down to y 25.
	if !strings.Contains(svg, `<polyline points="12,25 12,100"`) {
		t.Errorf("text connector:\n%s", svg)
	}
	if strings.Count(svg, "<polygon") != 1 {
		t.Errorf("arrows: want only c2's default end arrow:\n%s", svg)
	}

	// Moving a connector shifts only its pts.
	m := map[string]any{"id": "c", "kind": "line", "from": "a1", "to": "a2", "pts": []any{1.0, 2.0}}
	moveItem(m, 10, 10)
	if m["from"] != "a1" || m["to"] != "a2" || m["pts"].([]any)[0].(float64) != 11 {
		t.Fatalf("moved %v", m)
	}
}

func histLen() int { hist.mu.Lock(); defer hist.mu.Unlock(); histLoad(); return len(hist.vers) }

func TestDiagramUndo(t *testing.T) {
	sharedHome(t)
	if _, err := diagramUndo(); err == nil || err.Error() != "nothing to undo" {
		t.Fatalf("undo on a fresh diagram: %v", err)
	}
	var revs []string
	r, _ := diagramGet("", 0)
	revs = append(revs, r["rev"].(string))
	for _, o := range []string{
		`[{"op":"add","item":{"id":"u1","by":"user","kind":"stroke","pts":[1,1,5,5]}}]`,
		`[{"op":"add","item":{"id":"u2","by":"user","kind":"stroke","pts":[2,2,6,6]}}]`,
	} {
		r, err := diagramEdit(ops(t, o))
		if err != nil {
			t.Fatal(err)
		}
		revs = append(revs, r["rev"].(string))
	}
	// An agent edit of the file is noticed by get and recorded too.
	agent := `{"v":1,"items":[{"id":"u1","by":"user","kind":"stroke","pts":[1,1,5,5]},{"id":"a1","by":"agent","kind":"text","x":1,"y":1,"text":"hi"}]}`
	writeAtomic(diagramFile(), []byte(agent))
	r, _ = diagramGet(revs[2], 0)
	revs = append(revs, r["rev"].(string))
	// A broken edit is noticed but not kept as a version.
	writeAtomic(diagramFile(), []byte(`{"v":1,`))
	diagramGet("", 0)
	if n := histLen(); n != 4 {
		t.Fatalf("history has %d versions, want 4", n)
	}
	// Undo from the broken file goes back to the agent's version, then on.
	want := []string{revs[3], revs[2], revs[1]}
	for i, w := range want {
		r, err := diagramUndo()
		if err != nil {
			t.Fatal(err)
		}
		if r["rev"] != w || diagramRev(mustRead(t, diagramFile())) != w {
			t.Fatalf("undo %d: rev %v, want %v", i+1, r["rev"], w)
		}
	}
	if ids(docOf(t, map[string]any{"doc": json.RawMessage(mustRead(t, diagramFile()))})) != "u1" {
		t.Fatal("wrong content after undo")
	}
	// The history survives a restart.
	hist.home = ""
	shared.good, shared.goodHome = nil, ""
	r, err := diagramUndo()
	if err != nil || r["rev"] != revs[0] {
		t.Fatalf("undo after restart: %v %v", r, err)
	}
	if _, err := diagramUndo(); err == nil || err.Error() != "nothing to undo" {
		t.Fatalf("undo at the start: %v", err)
	}
	// Undo itself is not recorded, and a new change after undo is.
	if n := histLen(); n != 0 {
		t.Fatalf("history %d", n)
	}
	diagramEdit(ops(t, `[{"op":"add","item":{"id":"u9","by":"user","kind":"stroke","pts":[1,1]}}]`))
	if r, err := diagramUndo(); err != nil || r["rev"] != revs[0] {
		t.Fatalf("undo of an edit after undo: %v %v", r, err)
	}
}

func TestDiagramUndoNewAndCap(t *testing.T) {
	sharedHome(t)
	for i := 0; i < maxHistory+5; i++ {
		diagramEdit(ops(t, fmt.Sprintf(`[{"op":"add","item":{"id":"u%d","by":"user","kind":"stroke","pts":[1,1]}}]`, i)))
	}
	if n := histLen(); n != maxHistory {
		t.Fatalf("history %d", n)
	}
	if fs, _ := filepath.Glob(filepath.Join(historyDir(), "*.json")); len(fs) != maxHistory {
		t.Fatalf("%d history files", len(fs))
	}
	before := mustRead(t, diagramFile())
	diagramNew()
	r, err := diagramUndo()
	if err != nil || string(r["doc"].(json.RawMessage)) != string(before) {
		t.Fatalf("undo of new: %v %v", r, err)
	}
	if arch, _ := filepath.Glob(filepath.Join(diagramDir(), "archive", "*.json")); len(arch) != 1 {
		t.Fatal("archive should stay")
	}
}

func TestDiagramPrompt(t *testing.T) {
	sharedHome(t)
	d, err := parseDiagram([]byte(sampleDiagram))
	if err != nil {
		t.Fatal(err)
	}
	// A wobbly user stroke along a line is simplified to its ends and rounded.
	items := d["items"].([]any)
	items[0].(map[string]any)["pts"] = []any{0.4, 0.0, 10.2, 0.5, 20.0, -0.4, 30.0, 0.3, 40.0, 0.0}
	items[0].(map[string]any)["pressure"] = []any{1.0}
	p := tabs.Clean(diagramPrompt("make the start box bigger", d))
	if !strings.HasPrefix(p, "make the start box bigger "+diagramMarker+" ") {
		t.Fatal(p)
	}
	for _, want := range []string{
		`{"id":"u17","by":"user","kind":"stroke","pts":[0,0,40,0],"lw":6}`,
		`"label":"Start & <go>"`,
		`"text":"first try\nsecond \"line\""`,
		"```diagram", `"from"`, `"to"`, "Do not read or edit any file", `{"items":[...]}`, `"delete"`, `"move"`,
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %s:\n%s", want, p)
		}
	}
	for _, bad := range []string{diagramDir(), ".png", "current.json", "pressure"} {
		if strings.Contains(p, bad) {
			t.Errorf("prompt has %s:\n%s", bad, p)
		}
	}
	if n := len(diagramFormat); n > 950 {
		t.Errorf("format part is %d chars", n)
	}

	// Too big: simplified harder, then boxes only.
	big := func(n int, amp float64) diagramDoc {
		var its []any
		for s := 0; s < n; s++ {
			var pts []any
			for i := 0; i < 60; i++ {
				pts = append(pts, float64(i*10), float64(s*20)+amp*math.Sin(float64(i)))
			}
			its = append(its, map[string]any{"id": fmt.Sprintf("u%d", s), "by": "user", "kind": "stroke", "pts": pts})
		}
		return diagramDoc{"v": 1.0, "size": []any{1540.0, 1500.0}, "items": its}
	}
	if js := compactJSON(big(120, 3), 2, false); len(js) <= maxDiagramJSON {
		t.Fatalf("test diagram too small at 2 px: %d", len(js))
	}
	js, note := compactDiagram(big(120, 3)) // wiggles of 3 px vanish at 4 px tolerance
	if len(js) > maxDiagramJSON || !strings.Contains(note, "simplified") || strings.Contains(js, "bbox") ||
		!strings.Contains(js, `{"id":"u5","by":"user","kind":"stroke","pts":[0,100,590,102]}`) {
		t.Fatalf("%d %s %s", len(js), note, js[:300])
	}
	js, note = compactDiagram(big(400, 30))
	if !strings.Contains(note, "bounding box") || !strings.Contains(js, `{"id":"u0","by":"user","kind":"stroke","bbox":[0,-30,590,60]}`) {
		t.Fatalf("bbox fallback: %s %s", note, js[:200])
	}
	if p := diagramPrompt("x", big(400, 30)); !strings.Contains(p, "bounding box") {
		t.Fatal("prompt does not say so")
	}
}

func TestDiagramBlock(t *testing.T) {
	sharedHome(t)
	os.MkdirAll(diagramDir(), 0o700)
	os.WriteFile(diagramFile(), []byte(`{"v":1,"items":[
		{"id":"u1","by":"user","kind":"stroke","pts":[1,1,2,2]},
		{"id":"a1","by":"agent","kind":"rect","x":1,"y":1,"w":10,"h":10},
		{"id":"u2","by":"user","kind":"stroke","pts":[5,5]},
		{"id":"a2","by":"agent","kind":"text","x":1,"y":1,"text":"old"},
		{"id":"u3","by":"user","kind":"stroke","pts":[7,7]}]}`), 0o600)
	diagramGet("", 0)
	sent := "fix it " + diagramMarker + " We share a diagram"
	reply := "Done, I linked them.\n\n```diagram\n" + `{"items":[
		{"id":"a1","kind":"rect","x":100,"y":1,"w":10,"h":10,"by":"user"},
		{"id":"u2","kind":"text","x":1,"y":1,"text":"steals u2"},
		{"kind":"ellipse","x":5,"y":5,"w":5,"h":5},
		{"id":"a9","kind":"line","from":"a1","to":"a3"}],
		"delete":["u1","a1"],"move":[{"id":"u3","dx":10,"dy":-2}]}` + "\n```\nSee it on the tablet."

	// Still working: the block is hidden, nothing applied.
	text, diag := diagramReply("t:1", sent, 42, "working", "Done.\n```diagram\n{\"items\":[")
	if text != "Done." || diag != nil {
		t.Fatalf("working: %q %v", text, diag)
	}
	text, diag = diagramReply("t:1", sent, 42, "done", reply)
	if text != "Done, I linked them.\n\nSee it on the tablet." {
		t.Fatalf("text %q", text)
	}
	if diag["applied"] != true || diag["error"] != "" {
		t.Fatalf("diag %v", diag)
	}
	r, _ := diagramGet("", 0)
	d := docOf(t, r)
	if got := ids(d); got != "a1,a3,a9,u2,u3" {
		t.Fatalf("ids %s", got)
	}
	its := d["items"].([]any)
	if a1 := its[0].(map[string]any); a1["by"] != "agent" || a1["x"].(float64) != 100 {
		t.Fatalf("a1 %v", a1)
	}
	if u3 := its[4].(map[string]any); u3["pts"].([]any)[0].(float64) != 17 || u3["pts"].([]any)[1].(float64) != 5 {
		t.Fatalf("u3 %v", u3)
	}
	if u2 := its[3].(map[string]any); u2["kind"] != "stroke" {
		t.Fatalf("u2 was replaced: %v", u2)
	}
	// Applied once: the same turn again changes nothing (and says the same).
	rev := r["rev"]
	writeAtomic(diagramFile(), mustRead(t, diagramFile())) // same bytes
	_, diag = diagramReply("t:1", sent, 42, "done", reply)
	if r, _ := diagramGet("", 0); r["rev"] != rev || diag["applied"] != true {
		t.Fatal("applied twice")
	}
	applied.home = "" // a restart does not apply it again either
	diagramReply("t:1", sent, 42, "done", reply)
	if r, _ := diagramGet("", 0); r["rev"] != rev {
		t.Fatal("applied again after restart")
	}
	// One undo step brings back the diagram before the block.
	if r, err := diagramUndo(); err != nil || ids(docOf(t, r)) != "u1,a1,u2,a2,u3" {
		t.Fatalf("undo: %v %v", r, err)
	}
	r, _ = diagramGet("", 0)
	rev = r["rev"]

	// Bad blocks: error, nothing changed.
	for i, bad := range []string{
		`{"items":[{"id":"a1","kind":"rect"`,
		`{"items":[{"id":"a1","kind":"hexagon"}]}`,
		`{"items":[{"id":"a1","kind":"line","pts":[1,2]}]}`,
		`{"items":"none"}`,
		`{"move":[{"id":"u1","dx":1}]}`,
		`{"delete":[1]}`,
		`[1,2]`,
	} {
		text, diag := diagramReply("t:1", sent, int64(100+i), "done", "Hm.\n```diagram\n"+bad+"\n```")
		if text != "Hm." || diag["applied"] != false || diag["error"] == "" {
			t.Errorf("%s: %q %v", bad, text, diag)
		}
		if r, _ := diagramGet("", 0); r["rev"] != rev {
			t.Errorf("%s changed the diagram", bad)
		}
	}
	// No items key: the agent's items stay; only the last block counts.
	text, diag = diagramReply("t:1", sent, 200, "done",
		"A\n```diagram\n{\"delete\":[\"u2\"]}\n```\nB\n```diagram\n{\"delete\":[\"u3\"]}\n```")
	if text != "A\n\nB" || diag["applied"] != true {
		t.Fatalf("%q %v", text, diag)
	}
	if r, _ := diagramGet("", 0); ids(docOf(t, r)) != "u1,a1,u2,a2" {
		t.Fatalf("ids %s", ids(docOf(t, r)))
	}
	// Not a diagram prompt: text untouched, nothing applied.
	if text, diag := diagramReply("t:1", "hello", 300, "done", "x\n```diagram\n{}\n```"); diag != nil || !strings.Contains(text, "```diagram") {
		t.Fatal("applied a block for a plain chat prompt")
	}
}

func TestStrayRepliesAreNotCalls(t *testing.T) {
	call := wire.Msg{Type: "app.diagram.get", ID: "7", Data: []byte(`{"rev":""}`)}
	if !isAppCall(call) {
		t.Error("a call")
	}
	for _, m := range []wire.Msg{
		{Type: "app.diagram.get", ID: "7", Error: `unknown command "app.diagram.get"`},
		{Type: "app.diagram.get", ID: "7", OK: true, Data: []byte(`{}`)},
		{Type: "app.diagram.get", ID: "7"},
	} {
		if isAppCall(m) {
			t.Errorf("answered a reply %+v", m)
		}
	}
}

func TestBlockMergesWithChangesSinceAsk(t *testing.T) {
	sharedHome(t)
	diagramEdit(ops(t, `[{"op":"add","item":{"id":"a1","by":"agent","kind":"rect","x":100,"y":100,"w":50,"h":40}},{"op":"add","item":{"id":"a2","by":"agent","kind":"rect","x":1,"y":1,"w":50,"h":40}},{"op":"add","item":{"id":"a4","by":"agent","kind":"rect","x":5,"y":5,"w":50,"h":40}},{"op":"add","item":{"id":"u1","by":"user","kind":"rect","x":300,"y":300,"w":50,"h":40}}]`))
	_, d, _, _, _ := loadDiagram()
	saveAskBase("k1", d) // the agent is asked now
	// While it thinks, the person moves a1, deletes a2, moves u1; another agent adds a7.
	diagramEdit(ops(t, `[{"op":"move","id":"a1","dx":500,"dy":0},{"op":"delete","id":"a2"},{"op":"move","id":"u1","dx":10,"dy":0},{"op":"add","item":{"id":"a7","by":"agent","kind":"rect","x":7,"y":7,"w":5,"h":5}}]`))
	base, ok := loadAskBase("k1")
	if !ok {
		t.Fatal("no base")
	}
	// The agent keeps a1 and a2 as it saw them, drops a4, adds a3, deletes u1.
	if err := applyDiagramBlock(`{"items":[{"id":"a1","kind":"rect","x":100,"y":100,"w":50,"h":40},{"id":"a2","kind":"rect","x":1,"y":1,"w":50,"h":40},{"id":"a3","kind":"rect","x":9,"y":9,"w":5,"h":5}],"delete":["u1"]}`, base); err != nil {
		t.Fatal(err)
	}
	_, d, _, _, _ = loadDiagram()
	got := map[string]map[string]any{}
	for _, it := range d["items"].([]any) {
		m := it.(map[string]any)
		got[m["id"].(string)] = m
	}
	if got["a1"] == nil || got["a1"]["x"].(float64) != 600 {
		t.Errorf("the person's move of a1 was undone: %v", got["a1"])
	}
	if got["a2"] != nil {
		t.Error("a2, deleted since the ask, came back")
	}
	if got["a3"] == nil || got["a7"] == nil {
		t.Errorf("new items lost: a3 %v a7 %v", got["a3"], got["a7"])
	}
	if got["a4"] != nil {
		t.Error("a4, which the agent dropped, is still there")
	}
	if got["u1"] == nil {
		t.Error("u1, moved by the person since the ask, was deleted by the agent")
	}
}

func TestOnceByRid(t *testing.T) {
	n := 0
	f := func() (any, error) { n++; time.Sleep(50 * time.Millisecond); return n, nil }
	done := make(chan any)
	go func() { v, _ := once("x", "r1", f); done <- v }()
	time.Sleep(10 * time.Millisecond)
	v2, _ := once("x", "r1", f) // a retry while the first is still running
	v1 := <-done
	v3, _ := once("x", "r1", f) // a retry after it finished
	if n != 1 || v1 != 1 || v2 != 1 || v3 != 1 {
		t.Errorf("ran %d times: %v %v %v", n, v1, v2, v3)
	}
	fails := 0
	g := func() (any, error) { fails++; return nil, errors.New("busy") }
	once("x", "r2", g)
	once("x", "r2", g)
	if fails != 2 {
		t.Error("a failed call must be tried again")
	}
	if _, err := once("x", "", g); err == nil || fails != 3 {
		t.Error("no rid: always runs")
	}
}
