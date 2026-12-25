package main

// The marks of the review sheet by their shape: a tick, a cross, a circle.
// Strict on purpose: only a mark that is clearly one of the three and stands
// alone is decided here. Everything else (notes, a mark with a note, a sloppy
// mark) goes to the model, and what that cannot read is "unclear". No mark is
// ever guessed.

import "math"

type pt struct{ x, y float64 }

func points(s []float64) []pt {
	out := make([]pt, 0, len(s)/2)
	for i := 0; i+1 < len(s); i += 2 {
		out = append(out, pt{s[i], s[i+1]})
	}
	return out
}

func dist(a, b pt) float64 { return math.Hypot(a.x-b.x, a.y-b.y) }

func bounds(ps []pt) (w, h float64) {
	a, b := ps[0], ps[0]
	for _, p := range ps {
		a.x, a.y = math.Min(a.x, p.x), math.Min(a.y, p.y)
		b.x, b.y = math.Max(b.x, p.x), math.Max(b.y, p.y)
	}
	return b.x - a.x, b.y - a.y
}

// resample returns n points evenly spaced along the stroke.
func resample(ps []pt, n int) []pt {
	total := 0.0
	for i := 1; i < len(ps); i++ {
		total += dist(ps[i-1], ps[i])
	}
	out := []pt{ps[0]}
	if total == 0 {
		return out
	}
	step, run := total/float64(n-1), 0.0
	for i := 1; i < len(ps); i++ {
		a, d := ps[i-1], dist(ps[i-1], ps[i])
		for d > 0 && run+d >= step && len(out) < n-1 {
			f := (step - run) / d
			a = pt{a.x + (ps[i].x-a.x)*f, a.y + (ps[i].y-a.y)*f}
			out = append(out, a)
			d, run = dist(a, ps[i]), 0
		}
		run += d
	}
	return append(out, ps[len(ps)-1])
}

// bend is how far the points stray from the straight line between their ends,
// as a share of its length.
func bend(ps []pt) float64 {
	a, b := ps[0], ps[len(ps)-1]
	l := dist(a, b)
	if l == 0 {
		return math.Inf(1)
	}
	worst := 0.0
	for _, p := range ps {
		worst = math.Max(worst, math.Abs((b.y-a.y)*(p.x-a.x)-(b.x-a.x)*(p.y-a.y))/l)
	}
	return worst / l
}

const (
	speck    = 9.0  // px: smaller is the pen touching the glass
	symbolAt = 28.0 // px: a mark this small could be a letter or a slip
)

// shapeOf is "tick", "cross" or "circle" if the ink is clearly just that, else "".
func shapeOf(strokes [][]float64) string {
	var ss [][]pt
	for _, s := range strokes {
		ps := points(s)
		if len(ps) == 0 {
			continue
		}
		if w, h := bounds(ps); math.Max(w, h) < speck {
			continue
		}
		ss = append(ss, resample(ps, 64))
	}
	switch {
	case len(ss) == 1 && isTick(ss[0]):
		return "tick"
	case len(ss) == 1 && isCircle(ss[0]):
		return "circle"
	case len(ss) == 2 && isCross(ss[0], ss[1]):
		return "cross"
	}
	return ""
}

// A short straight arm down to the right, a sharp turn, a longer one up to the right.
func isTick(ps []pt) bool {
	v := 0
	for i, p := range ps {
		if p.y > ps[v].y {
			v = i
		}
	}
	if v < 3 || v > len(ps)-8 {
		return false
	}
	a, c, b := ps[0], ps[v], ps[len(ps)-1]
	down, up := dist(a, c), dist(c, b)
	w, h := bounds(ps)
	return math.Max(w, h) >= symbolAt &&
		c.x-a.x > 0.15*down && c.y-a.y > 0.3*down && // comes from the upper left
		b.x-c.x > 0.25*up && c.y-b.y > 0.25*up && // goes to the upper right
		up > 1.25*down && // longer than the way down: not a v
		bend(ps[:v+1]) < 0.16 && bend(ps[v:]) < 0.13
}

// Two straight diagonals that cross near their middles.
func isCross(p, q []pt) bool {
	a, b, c, d := p[0], p[len(p)-1], q[0], q[len(q)-1]
	lp, lq := dist(a, b), dist(c, d)
	if math.Min(lp, lq) < symbolAt || math.Max(lp, lq) > 2.5*math.Min(lp, lq) || bend(p) > 0.13 || bend(q) > 0.13 {
		return false
	}
	slope := func(a, b pt) float64 { // degrees from level, -90..90
		return math.Atan((b.y-a.y)/(b.x-a.x+1e-9)) * 180 / math.Pi
	}
	sp, sq := slope(a, b), slope(c, d)
	if sp*sq > 0 || math.Abs(sp) < 20 || math.Abs(sq) < 20 || math.Abs(sp) > 75 || math.Abs(sq) > 75 {
		return false
	}
	den := (b.x-a.x)*(d.y-c.y) - (b.y-a.y)*(d.x-c.x)
	if den == 0 {
		return false
	}
	t := ((c.x-a.x)*(d.y-c.y) - (c.y-a.y)*(d.x-c.x)) / den
	u := ((c.x-a.x)*(b.y-a.y) - (c.y-a.y)*(b.x-a.x)) / den
	return t > 0.2 && t < 0.8 && u > 0.2 && u < 0.8
}

// One closed, round turn (an overlap at the end is fine).
func isCircle(ps []pt) bool {
	w, h := bounds(ps)
	if math.Min(w, h) < symbolAt || w > 2.5*h || h > 2*w {
		return false
	}
	size := math.Max(w, h)
	gap := math.Inf(1) // the end comes back to the start, or passes it
	for _, a := range ps[:len(ps)/4] {
		for _, b := range ps[len(ps)*3/4:] {
			gap = math.Min(gap, dist(a, b))
		}
	}
	if gap > 0.2*size {
		return false
	}
	var c pt
	for _, p := range ps {
		c.x += p.x / float64(len(ps))
		c.y += p.y / float64(len(ps))
	}
	turn, mean, sq := 0.0, 0.0, 0.0
	for i, p := range ps {
		r := math.Hypot((p.x-c.x)/w, (p.y-c.y)/h) // an ellipse counts
		mean += r / float64(len(ps))
		sq += r * r / float64(len(ps))
		if i > 0 {
			d := math.Atan2(p.y-c.y, p.x-c.x) - math.Atan2(ps[i-1].y-c.y, ps[i-1].x-c.x)
			turn += math.Remainder(d, 2*math.Pi)
		}
	}
	dev := math.Sqrt(math.Max(0, sq-mean*mean)) / mean
	turn = math.Abs(turn) * 180 / math.Pi
	return dev < 0.1 && turn > 300 && turn < 500
}
