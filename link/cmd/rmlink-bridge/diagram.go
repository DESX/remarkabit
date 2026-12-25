package main

// Drawings from pen chat, kept as vectors: the groundwork for drawing
// diagrams together with an agent.
//
// A drawing is saved three ways in ~/.cache/remarkabit/chat/drawings/:
//   - <id>.json  {"size": [w, h], "strokes": [[x, y, x, y, ...], ...]}, the pen's
//     points in the drawing area's own pixels (y down), simplified to within
//     0.75 px;
//   - <id>.svg   the same strokes as SVG paths, same coordinates;
//   - <id>.png   a picture of it, for reading at a glance.
// The agent gets one prompt naming the three files. It can answer with an
// image (an SVG or PNG it writes), which pen chat shows (images.go).

import (
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type drawing struct {
	Size    []float64   `json:"size"`
	Strokes [][]float64 `json:"strokes"`
	base    string
}

func saveDrawing(strokes [][]float64, size []float64) (*drawing, error) {
	d := &drawing{Strokes: make([][]float64, 0, len(strokes))}
	maxX, maxY := 0.0, 0.0
	for _, s := range strokes {
		if len(s) < 2 || len(s)%2 != 0 {
			continue
		}
		s = simplify(s, 0.75)
		for i := 0; i+1 < len(s); i += 2 {
			maxX, maxY = math.Max(maxX, s[i]), math.Max(maxY, s[i+1])
		}
		d.Strokes = append(d.Strokes, s)
	}
	if len(d.Strokes) == 0 {
		return nil, fmt.Errorf("nothing drawn")
	}
	if len(size) == 2 && size[0] > 0 && size[1] > 0 {
		d.Size = size
	} else {
		d.Size = []float64{math.Ceil(maxX) + 20, math.Ceil(maxY) + 20}
	}
	dir := filepath.Join(chatDir, "drawings")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := checkStrokes(d.Strokes); err != nil {
		return nil, err
	}
	d.base = filepath.Join(dir, time.Now().Format("20060102-150405.000"))
	js, _ := json.Marshal(d)
	if err := os.WriteFile(d.base+".json", js, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(d.base+".svg", []byte(d.svg()), 0o600); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(d.base+".png", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := png.Encode(f, render(d.Strokes)); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *drawing) svg() string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g" viewBox="0 0 %g %g">`+"\n",
		d.Size[0], d.Size[1], d.Size[0], d.Size[1])
	b.WriteString(`<rect width="100%" height="100%" fill="white"/>` + "\n")
	b.WriteString(`<g fill="none" stroke="black" stroke-width="5" stroke-linecap="round" stroke-linejoin="round">` + "\n")
	for _, s := range d.Strokes {
		b.WriteString(`<path d="`)
		for i := 0; i+1 < len(s); i += 2 {
			if i == 0 {
				fmt.Fprintf(&b, "M%.1f %.1f", s[0], s[1])
			} else {
				fmt.Fprintf(&b, "L%.1f %.1f", s[i], s[i+1])
			}
		}
		if len(s) == 2 {
			fmt.Fprintf(&b, "l0 0")
		}
		b.WriteString("\"/>\n")
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}

// prompt is what is typed into the agent's tab for this drawing.
func (d *drawing) prompt() string {
	return fmt.Sprintf("[pen chat] I drew this on my reMarkable tablet: %s.png (a picture), %s.svg "+
		"(the pen strokes as SVG paths) and %s.json (the same strokes as point lists, %g x %g px, y down). "+
		"Look at the picture first. If you answer with a drawing, write it as an SVG or PNG file and give its path "+
		"in your reply: pen chat shows it on the tablet in greyscale.",
		d.base, d.base, d.base, d.Size[0], d.Size[1])
}

// simplify drops points within tol px of the line through their neighbours
// (Ramer-Douglas-Peucker), keeping each stroke's ends.
func simplify(s []float64, tol float64) []float64 {
	n := len(s) / 2
	if n <= 2 {
		return s
	}
	keep := make([]bool, n)
	keep[0], keep[n-1] = true, true
	var rec func(a, b int)
	rec = func(a, b int) {
		ax, ay, bx, by := s[2*a], s[2*a+1], s[2*b], s[2*b+1]
		dx, dy := bx-ax, by-ay
		l := math.Hypot(dx, dy)
		best, bi := 0.0, -1
		for i := a + 1; i < b; i++ {
			px, py := s[2*i], s[2*i+1]
			var dist float64
			if l == 0 {
				dist = math.Hypot(px-ax, py-ay)
			} else {
				dist = math.Abs(dy*px-dx*py+bx*ay-by*ax) / l
			}
			if dist > best {
				best, bi = dist, i
			}
		}
		if bi >= 0 && best > tol {
			keep[bi] = true
			rec(a, bi)
			rec(bi, b)
		}
	}
	rec(0, n-1)
	out := make([]float64, 0, len(s))
	for i := 0; i < n; i++ {
		if keep[i] {
			out = append(out, s[2*i], s[2*i+1])
		}
	}
	return out
}
