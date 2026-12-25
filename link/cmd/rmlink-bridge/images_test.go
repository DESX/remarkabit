package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePNG(t *testing.T, path string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(5, 5, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	png.Encode(&b, img)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPictureFilesAndRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := filepath.Join(home, "proj")
	writePNG(t, filepath.Join(proj, "out", "chart.png"))
	writePNG(t, filepath.Join(proj, "diagram.png"))
	writePNG(t, filepath.Join(home, ".ssh", "secret.png"))
	writePNG(t, filepath.Join(home, "written.png"))
	os.WriteFile(filepath.Join(proj, "note.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`), 0o600)
	os.Symlink(filepath.Join(home, ".ssh", "secret.png"), filepath.Join(proj, "sneaky.png"))
	os.WriteFile(filepath.Join(proj, "fake.png.txt"), []byte("x"), 0o600)

	text := "Here is the chart: ![chart](out/chart.png)\nAlso see `diagram.png`, " +
		"~/.ssh/secret.png, sneaky.png, /etc/passwd.png, missing.png and note.svg."
	got := pictureFiles(text, []string{filepath.Join(home, "written.png")}, proj)
	want := []string{
		filepath.Join(home, "written.png"),
		filepath.Join(proj, "out", "chart.png"),
		filepath.Join(proj, "diagram.png"),
		filepath.Join(proj, "note.svg"),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("pictureFiles:\n got %q\nwant %q", got, want)
	}
}

func TestConvertAndGet(t *testing.T) {
	if _, err := os.Stat("/usr/bin/convert"); err != nil {
		t.Skip("ImageMagick not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := chatDir
	chatDir = filepath.Join(home, ".cache", "remarkabit", "chat")
	defer func() { chatDir = old }()
	src := filepath.Join(home, "a.png")
	writePNG(t, src)
	svg := filepath.Join(home, "b.svg")
	os.WriteFile(svg, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="100"><rect x="5" y="5" width="100" height="50" fill="none" stroke="blue" stroke-width="4"/></svg>`), 0o600)
	pics := picturesFor("see b.svg", []string{src}, home)
	if len(pics) != 2 || pics[0].Name != "a.png" || pics[1].Name != "b.svg" {
		t.Fatalf("pictures: %+v", pics)
	}
	for _, p := range pics {
		r, err := pictures.get(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := base64.StdEncoding.DecodeString(r["png"].(string))
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := img.(*image.Gray); !ok {
			t.Errorf("%s: want greyscale, got %T", p.Name, img)
		}
	}
	if _, err := pictures.get("../../etc/passwd"); err == nil {
		t.Error("an id the store never handed out must be refused")
	}
}

func TestDrawing(t *testing.T) {
	home := t.TempDir()
	old := chatDir
	chatDir = home
	defer func() { chatDir = old }()
	line := []float64{}
	for i := 0; i <= 100; i++ {
		line = append(line, float64(i)*3, 50+float64(i%2)*0.2) // a straight line with jitter
	}
	d, err := saveDrawing([][]float64{line, {10, 10}}, []float64{1540, 900})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(d.Strokes[0]); n != 4 {
		t.Errorf("straight stroke simplified to %d numbers, want 4 (its ends)", n)
	}
	for _, ext := range []string{".json", ".svg", ".png"} {
		if st, err := os.Stat(d.base + ext); err != nil || st.Size() == 0 {
			t.Errorf("%s not written", ext)
		}
	}
	svg, _ := os.ReadFile(d.base + ".svg")
	if !strings.Contains(string(svg), `viewBox="0 0 1540 900"`) || !strings.Contains(string(svg), "M10.0 10.0l0 0") {
		t.Errorf("svg: %s", svg)
	}
	if p := d.prompt(); !strings.Contains(p, d.base+".svg") || !strings.Contains(p, "1540 x 900") {
		t.Errorf("prompt: %s", p)
	}
}

func TestPictureKindAndSVGSafety(t *testing.T) {
	png1 := []byte("\x89PNG\r\n\x1a\n....")
	cases := []struct {
		name, ext, body string
		ok              bool
	}{
		{"png", ".png", string(png1), true},
		{"svg named png", ".png", `<svg xmlns="http://www.w3.org/2000/svg"/>`, false},
		{"png named jpg", ".jpg", string(png1), false},
		{"plain svg", ".svg", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><defs><linearGradient id="g"/></defs><rect fill="url(#g)" width="5" height="5"/><use href="#g"/></svg>`, true},
		{"text: image", ".svg", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="text:/etc/passwd"/></svg>`, false},
		{"local image", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"><image href="/home/u/.ssh/id.png"/></svg>`, false},
		{"data uri", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"><image href="data:image/png;base64,AAAA"/></svg>`, false},
		{"css url", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill:url(/x.png)"/></svg>`, false},
		{"style import", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"><style>@import "x.css";</style></svg>`, false},
		{"style url", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"><style>rect{fill:url('file:///etc/x')}</style></svg>`, false},
		{"entity", ".svg", `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg xmlns="http://www.w3.org/2000/svg"><text>&x;</text></svg>`, false},
		{"xinclude", ".svg", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xi="http://www.w3.org/2001/XInclude"><xi:include href="#a"/></svg>`, false},
		{"script", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"><script>x</script></svg>`, false},
		{"not svg", ".svg", `<html/>`, false},
		{"garbage", ".svg", `<svg`, false},
	}
	for _, c := range cases {
		_, err := pictureKind([]byte(c.body), c.ext)
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v", c.name, err)
		}
	}
}

func TestStrokesChecked(t *testing.T) {
	for _, s := range [][][]float64{{{}}, {{0, 0, 0, 1e17}}, {{1, 2, 3}}, {}} {
		if checkStrokes(s) == nil {
			t.Errorf("%v accepted", s)
		}
	}
	if checkStrokes([][]float64{{1, 2, 3, 4}}) != nil {
		t.Error("a real stroke refused")
	}
	if img := render([][]float64{{0, 0, 10, 9000}}); img.Bounds().Dy() > 4001 {
		t.Errorf("tall picture %v", img.Bounds())
	}
	b := &bridge{}
	if _, err := b.safeAppCall("app.chat.send", []byte(`{"target":"@1","strokes":[[]]}`)); err == nil {
		t.Error("an empty stroke was accepted")
	}
}
