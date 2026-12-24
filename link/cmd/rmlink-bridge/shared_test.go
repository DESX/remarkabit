package main

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestDiagramPrompt(t *testing.T) {
	sharedHome(t)
	p := diagramPrompt("make the start box bigger", filepath.Join(diagramDir(), "current.png"))
	if n := len(p); n > 1300 {
		t.Fatalf("prompt is %d chars", n)
	}
	if !strings.HasPrefix(p, "make the start box bigger ") || !strings.Contains(p, diagramFile()) {
		t.Fatal(p)
	}
}
