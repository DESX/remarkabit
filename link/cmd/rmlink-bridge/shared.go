package main

// The shared diagram (docs/diagram-format.md): one diagram that the person,
// on the tablet's diagram app, and a Claude Code agent edit together. It lives
// in ~/.cache/remarkabit/diagrams/current.json; the tablet sends edit
// operations through the bridge, the agent answers with a diagram block (or
// may edit that file directly).
//
//	app.diagram.get  {rev, wait}               -> {rev, doc, error}
//	app.diagram.edit {ops}                     -> {rev, doc}
//	app.diagram.new  {}                        -> {rev, doc}
//	app.diagram.ask  {target, strokes | text}  -> {text, shown, since}
//	app.diagram.undo {}                        -> {rev, doc}
//
// The agent gets the diagram as JSON in the prompt and answers with a
// diagram block that app.chat.reply applies (shared_agent.go); undo steps
// back through the file's recent versions (shared_history.go).
//
// rev is a hash of the file's bytes. When the file does not parse or is not
// a valid diagram (a bad agent edit), get returns the last good diagram
// (kept in memory and in current.good.json) with error saying why, and edit
// applies its ops to that last good diagram and writes it back.
//
// Items are kept as generic JSON objects so fields this code does not know
// survive every edit.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"remarkabit/link/internal/tabs"
)

const emptyDiagram = `{"v":1,"size":[1540,1500],"items":[]}`

// diagramDir is looked up at call time so tests can set HOME.
func diagramDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "remarkabit", "diagrams")
}

func diagramFile() string { return filepath.Join(diagramDir(), "current.json") }
func goodFile() string    { return filepath.Join(diagramDir(), "current.good.json") }

type diagramDoc = map[string]any

var shared struct {
	mu       sync.Mutex // serialises edits, new and file creation
	goodMu   sync.Mutex
	good     []byte // last good diagram's bytes
	goodHome string // the diagram dir good belongs to (tests change HOME)
}

func diagramRev(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])[:16]
}

// writeAtomic writes b to path through a temporary file in the same directory.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// readDiagramFile returns current.json's bytes, creating an empty diagram if
// there is none, and records a change someone else made (shared_history.go).
func readDiagramFile() ([]byte, error) {
	if _, err := os.Stat(diagramFile()); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		shared.mu.Lock()
		if _, err := os.Stat(diagramFile()); errors.Is(err, os.ErrNotExist) {
			if err := writeAtomic(diagramFile(), []byte(emptyDiagram+"\n")); err != nil {
				shared.mu.Unlock()
				return nil, err
			}
		}
		shared.mu.Unlock()
	}
	return readObserved()
}

// parseDiagram decodes and validates a diagram.
func parseDiagram(b []byte) (diagramDoc, error) {
	var d diagramDoc
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("not valid JSON: %v", err)
	}
	if d == nil {
		return nil, errors.New("not a JSON object")
	}
	return d, validateDiagram(d)
}

func validateDiagram(d diagramDoc) error {
	if v, ok := d["v"].(float64); !ok || v != 1 {
		return errors.New(`"v" must be 1`)
	}
	if s, ok := d["size"]; ok {
		arr, ok := s.([]any)
		if !ok || len(arr) != 2 || !isPositive(arr[0]) || !isPositive(arr[1]) {
			return errors.New(`"size" must be [width, height]`)
		}
	}
	items, ok := d["items"].([]any)
	if !ok {
		return errors.New(`"items" must be a list`)
	}
	seen := map[string]bool{}
	for i, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return fmt.Errorf("item %d is not an object", i+1)
		}
		if err := validateItem(m); err != nil {
			return fmt.Errorf("item %d: %v", i+1, err)
		}
		id := m["id"].(string)
		if seen[id] {
			return fmt.Errorf("item %d: id %q is used twice", i+1, id)
		}
		seen[id] = true
	}
	return nil
}

func isPositive(v any) bool { f, ok := v.(float64); return ok && f > 0 }

func validateItem(m map[string]any) error {
	id, ok := m["id"].(string)
	if !ok || id == "" {
		return errors.New(`needs a string "id"`)
	}
	kind, _ := m["kind"].(string)
	where := fmt.Sprintf("%s %q", kind, id)
	num := func(k string, required bool) error {
		v, has := m[k]
		if !has {
			if required {
				return fmt.Errorf("%s needs a number %q", where, k)
			}
			return nil
		}
		if _, ok := v.(float64); !ok {
			return fmt.Errorf("%s: %q must be a number", where, k)
		}
		return nil
	}
	str := func(k string) error {
		if v, has := m[k]; has {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("%s: %q must be a string", where, k)
			}
		}
		return nil
	}
	pts := func(minPts int) error {
		raw, has := m["pts"]
		if !has && minPts == 0 {
			return nil
		}
		arr, ok := raw.([]any)
		if !ok || len(arr)%2 != 0 || len(arr) < 2*minPts {
			return fmt.Errorf("%s needs \"pts\" as a flat list of at least %d x, y pairs", where, minPts)
		}
		for _, v := range arr {
			if _, ok := v.(float64); !ok {
				return fmt.Errorf("%s: \"pts\" must hold numbers", where)
			}
		}
		return nil
	}
	var errs []error
	switch kind {
	case "stroke":
		errs = append(errs, pts(1))
	case "line":
		// A connector (from and/or to: ids of items) needs fewer points:
		// each attached end stands for one.
		need := 2
		for _, k := range []string{"from", "to"} {
			if _, has := m[k]; has {
				need--
			}
		}
		errs = append(errs, str("from"), str("to"), pts(need), str("arrow"))
		if a, ok := m["arrow"].(string); ok && a != "none" && a != "end" && a != "start" && a != "both" {
			errs = append(errs, fmt.Errorf(`%s: "arrow" must be none, end, start or both`, where))
		}
		if v, has := m["dash"]; has {
			if _, ok := v.(bool); !ok {
				errs = append(errs, fmt.Errorf(`%s: "dash" must be true or false`, where))
			}
		}
	case "rect", "ellipse":
		errs = append(errs, num("x", true), num("y", true), num("w", true), num("h", true), str("label"), num("r", false))
	case "text":
		errs = append(errs, num("x", true), num("y", true), num("size", false))
		if _, ok := m["text"].(string); !ok {
			errs = append(errs, fmt.Errorf(`%s needs a string "text"`, where))
		}
	default:
		return fmt.Errorf("id %q: unknown kind %q", id, kind)
	}
	errs = append(errs, num("lw", false))
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// setGood remembers b as the last good diagram, in memory and on disk.
func setGood(b []byte) {
	shared.goodMu.Lock()
	defer shared.goodMu.Unlock()
	dir := diagramDir()
	if shared.goodHome == dir && bytes.Equal(shared.good, b) {
		return
	}
	shared.good, shared.goodHome = append([]byte(nil), b...), dir
	if old, err := os.ReadFile(goodFile()); err == nil && bytes.Equal(old, b) {
		return
	}
	if err := writeAtomic(goodFile(), b); err != nil {
		log.Printf("diagram: saving last good: %v", err)
	}
}

// lastGood returns the last good diagram: from memory, else current.good.json,
// else an empty one.
func lastGood() (diagramDoc, []byte) {
	shared.goodMu.Lock()
	defer shared.goodMu.Unlock()
	dir := diagramDir()
	if shared.goodHome != dir {
		shared.good, shared.goodHome = nil, dir
		if b, err := os.ReadFile(goodFile()); err == nil {
			if _, err := parseDiagram(b); err == nil {
				shared.good = b
			}
		}
	}
	b := shared.good
	if b == nil {
		b = []byte(emptyDiagram)
	}
	d, _ := parseDiagram(b)
	return d, b
}

// loadDiagram reads the current diagram. When the file is not a valid diagram
// it returns the last good one and the problem.
func loadDiagram() (rev string, doc diagramDoc, raw []byte, problem error, err error) {
	b, err := readDiagramFile()
	if err != nil {
		return "", nil, nil, nil, err
	}
	rev = diagramRev(b)
	d, perr := parseDiagram(b)
	if perr == nil {
		setGood(b)
		return rev, d, b, nil, nil
	}
	d, gb := lastGood()
	return rev, d, gb, fmt.Errorf("current.json: %s", oneLine(perr.Error())), nil
}

func diagramGet(rev string, wait int) (map[string]any, error) {
	end := time.Now().Add(time.Duration(min(max(wait, 0), 40)) * time.Second)
	for {
		b, err := readDiagramFile()
		if err != nil {
			return nil, err
		}
		if cur := diagramRev(b); cur != rev || !time.Now().Before(end) {
			r, _, raw, problem, err := loadDiagram()
			if err != nil {
				return nil, err
			}
			msg := ""
			if problem != nil {
				msg = problem.Error()
			}
			return map[string]any{"rev": r, "doc": json.RawMessage(raw), "error": msg}, nil
		}
		time.Sleep(300 * time.Millisecond)
	}
}

type diagramOp struct {
	Op   string          `json:"op"`
	ID   *string         `json:"id"`
	DX   *float64        `json:"dx"`
	DY   *float64        `json:"dy"`
	Item json.RawMessage `json:"item"`
}

// applyOps applies ops in order to d's items. Ops naming a missing id, and
// adds of an id already there, are skipped; a malformed op fails them all.
func applyOps(d diagramDoc, ops []json.RawMessage) error {
	items, _ := d["items"].([]any)
	find := func(id string) int {
		for i, it := range items {
			if m, ok := it.(map[string]any); ok && m["id"] == id {
				return i
			}
		}
		return -1
	}
	for n, raw := range ops {
		var op diagramOp
		if err := json.Unmarshal(raw, &op); err != nil {
			return fmt.Errorf("op %d: %v", n+1, err)
		}
		switch op.Op {
		case "add":
			var item map[string]any
			if err := json.Unmarshal(op.Item, &item); err != nil || item == nil {
				return fmt.Errorf("op %d: add needs an item object", n+1)
			}
			if err := validateItem(item); err != nil {
				return fmt.Errorf("op %d: %v", n+1, err)
			}
			if find(item["id"].(string)) >= 0 {
				log.Printf("diagram: add of %q skipped, the id is taken", item["id"])
				continue
			}
			items = append(items, item)
		case "move":
			if op.ID == nil || op.DX == nil || op.DY == nil {
				return fmt.Errorf("op %d: move needs id, dx and dy", n+1)
			}
			i := find(*op.ID)
			if i < 0 {
				continue
			}
			moveItem(items[i].(map[string]any), *op.DX, *op.DY)
		case "delete":
			if op.ID == nil {
				return fmt.Errorf("op %d: delete needs an id", n+1)
			}
			if i := find(*op.ID); i >= 0 {
				items = append(items[:i:i], items[i+1:]...)
			}
		default:
			return fmt.Errorf("op %d: unknown op %q", n+1, op.Op)
		}
	}
	d["items"] = items
	return nil
}

func moveItem(m map[string]any, dx, dy float64) {
	if pts, ok := m["pts"].([]any); ok {
		for i := 0; i+1 < len(pts); i += 2 {
			if x, ok := pts[i].(float64); ok {
				pts[i] = x + dx
			}
			if y, ok := pts[i+1].(float64); ok {
				pts[i+1] = y + dy
			}
		}
		return
	}
	if x, ok := m["x"].(float64); ok {
		m["x"] = x + dx
	}
	if y, ok := m["y"].(float64); ok {
		m["y"] = y + dy
	}
}

func encodeDiagram(d diagramDoc) ([]byte, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func diagramEdit(ops []json.RawMessage) (map[string]any, error) {
	if _, err := readDiagramFile(); err != nil {
		return nil, err
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	var out []byte
	// The agent writes the file directly, so it may change it while this edit
	// is computed: if it did, start again from its version (a few tries).
	for try := 0; ; try++ {
		b, err := os.ReadFile(diagramFile())
		if err != nil {
			return nil, err
		}
		d, perr := parseDiagram(b)
		if perr != nil {
			d, _ = lastGood()
			log.Printf("diagram: current.json is not valid (%s); editing the last good diagram instead and writing it back", oneLine(perr.Error()))
		}
		if err := applyOps(d, ops); err != nil {
			return nil, err
		}
		if out, err = encodeDiagram(d); err != nil {
			return nil, err
		}
		if now, err := os.ReadFile(diagramFile()); err == nil && !bytes.Equal(now, b) && try < 3 {
			continue
		}
		break
	}
	if err := writeDiagram(out); err != nil {
		return nil, err
	}
	setGood(out)
	return map[string]any{"rev": diagramRev(out), "doc": json.RawMessage(out)}, nil
}

func diagramNew() (map[string]any, error) {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	name := filepath.Join(diagramDir(), "archive", time.Now().Format("20060102-150405.000")+".json")
	out := []byte(emptyDiagram + "\n")
	if err := histArchive(name, out); err != nil {
		return nil, err
	}
	setGood(out)
	return map[string]any{"rev": diagramRev(out), "doc": json.RawMessage(out)}, nil
}

// --- rendering ---

func fnum(f float64) string {
	return strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64)
}

func numOr(m map[string]any, k string, def float64) float64 {
	if f, ok := m[k].(float64); ok {
		return f
	}
	return def
}

func xmlEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			if r < 0x20 && r != '\t' || r == 0xfffe || r == 0xffff {
				b.WriteRune(' ') // not allowed in XML
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

const labelSize = 36.0

// svgText writes text whose lines are centred on cx (anchor "middle") or start
// at x (anchor "start"); top is the top of the first line.
func svgText(b *strings.Builder, text string, x, top, size float64, anchor string) {
	lines := strings.Split(text, "\n")
	fmt.Fprintf(b, `<text x="%s" y="%s" font-size="%s" text-anchor="%s" fill="black" stroke="none">`,
		fnum(x), fnum(top+size*0.8), fnum(size), anchor)
	for i, l := range lines {
		dy := "0"
		if i > 0 {
			dy = fnum(size * 1.2)
		}
		fmt.Fprintf(b, `<tspan x="%s" dy="%s">%s</tspan>`, fnum(x), dy, xmlEscape(l))
	}
	b.WriteString("</text>\n")
}

func ptsOf(m map[string]any) []float64 {
	arr, _ := m["pts"].([]any)
	out := make([]float64, 0, len(arr))
	for _, v := range arr {
		f, _ := v.(float64)
		out = append(out, f)
	}
	return out
}

func polyPoints(p []float64) string {
	var parts []string
	for i := 0; i+1 < len(p); i += 2 {
		parts = append(parts, fnum(p[i])+","+fnum(p[i+1]))
	}
	return strings.Join(parts, " ")
}

// arrowHead is a filled triangle with its tip at (x1, y1), pointing away from (x0, y0).
func arrowHead(b *strings.Builder, x0, y0, x1, y1, w float64) {
	l := math.Hypot(x1-x0, y1-y0)
	if l == 0 {
		return
	}
	ux, uy := (x1-x0)/l, (y1-y0)/l
	size := math.Max(18, 5*w)
	bx, by := x1-ux*size, y1-uy*size
	px, py := -uy*size*0.45, ux*size*0.45
	fmt.Fprintf(b, `<polygon points="%s,%s %s,%s %s,%s" fill="black" stroke="none"/>`+"\n",
		fnum(x1), fnum(y1), fnum(bx+px), fnum(by+py), fnum(bx-px), fnum(by-py))
}

func isConnector(m map[string]any) bool {
	_, f := m["from"]
	_, t := m["to"]
	return f || t
}

// box is an item a connector can attach to: its bounding box and shape.
type box struct {
	x, y, w, h float64
	ellipse    bool
}

func (b box) centre() (float64, float64) { return b.x + b.w/2, b.y + b.h/2 }

// boxOf returns the box of a rect, ellipse or text (its size estimated from
// the characters: 0.6 size wide, 1.25 size a line).
func boxOf(m map[string]any) (box, bool) {
	if m == nil {
		return box{}, false
	}
	switch m["kind"] {
	case "rect", "ellipse":
		return box{numOr(m, "x", 0), numOr(m, "y", 0), numOr(m, "w", 0), numOr(m, "h", 0), m["kind"] == "ellipse"}, true
	case "text":
		text, _ := m["text"].(string)
		size := numOr(m, "size", 40)
		lines := strings.Split(text, "\n")
		longest := 0
		for _, l := range lines {
			longest = max(longest, len([]rune(l)))
		}
		return box{numOr(m, "x", 0), numOr(m, "y", 0), float64(longest) * size * 0.6, float64(len(lines)) * size * 1.25, false}, true
	}
	return box{}, false
}

// edge is where the ray from b's centre towards (tx, ty) leaves b.
func (b box) edge(tx, ty float64) (float64, float64) {
	cx, cy := b.centre()
	dx, dy := tx-cx, ty-cy
	hw, hh := b.w/2, b.h/2
	if (dx == 0 && dy == 0) || hw <= 0 || hh <= 0 {
		return cx, cy
	}
	var t float64
	if b.ellipse {
		t = 1 / math.Sqrt((dx/hw)*(dx/hw)+(dy/hh)*(dy/hh))
	} else {
		t = math.Inf(1)
		if dx != 0 {
			t = hw / math.Abs(dx)
		}
		if dy != 0 {
			t = math.Min(t, hh/math.Abs(dy))
		}
	}
	return cx + dx*t, cy + dy*t
}

// linePoints is the flat point list a line is drawn through. A connector's
// attached ends are worked out from the items they name; an end whose item
// is gone falls back to the first or last point of pts. ok is false when
// fewer than two points result.
func linePoints(m map[string]any, byID map[string]map[string]any) ([]float64, bool) {
	p := ptsOf(m)
	attached := func(k string) (box, bool) {
		id, ok := m[k].(string)
		if !ok {
			return box{}, false
		}
		return boxOf(byID[id])
	}
	from, hasFrom := attached("from")
	to, hasTo := attached("to")
	var out []float64
	if hasFrom {
		var tx, ty float64
		switch {
		case len(p) >= 2:
			tx, ty = p[0], p[1]
		case hasTo:
			tx, ty = to.centre()
		default:
			return nil, false
		}
		x, y := from.edge(tx, ty)
		out = append(out, x, y)
	}
	out = append(out, p...)
	if hasTo {
		var tx, ty float64
		switch {
		case len(p) >= 2:
			tx, ty = p[len(p)-2], p[len(p)-1]
		case hasFrom:
			tx, ty = from.centre()
		default:
			return nil, false
		}
		x, y := to.edge(tx, ty)
		out = append(out, x, y)
	}
	return out, len(out) >= 4
}

// diagramSVG draws the diagram black on white, in its own coordinates.
func diagramSVG(d diagramDoc) string {
	W, H := 1540.0, 1500.0
	if s, ok := d["size"].([]any); ok && len(s) == 2 && isPositive(s[0]) && isPositive(s[1]) {
		W, H = s[0].(float64), s[1].(float64)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`+"\n",
		fnum(W), fnum(H), fnum(W), fnum(H))
	b.WriteString(`<rect width="100%" height="100%" fill="white"/>` + "\n")
	b.WriteString(`<g fill="none" stroke="black" stroke-linecap="round" stroke-linejoin="round" font-family="sans-serif">` + "\n")
	items, _ := d["items"].([]any)
	byID := map[string]map[string]any{}
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				byID[id] = m
			}
		}
	}
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := m["kind"].(string)
		switch kind {
		case "rect", "ellipse":
			x, y, w, h := numOr(m, "x", 0), numOr(m, "y", 0), numOr(m, "w", 0), numOr(m, "h", 0)
			lw := fnum(numOr(m, "lw", 4))
			if kind == "rect" {
				r := ""
				if rr := numOr(m, "r", 0); rr > 0 {
					r = fmt.Sprintf(` rx="%s" ry="%s"`, fnum(rr), fnum(rr))
				}
				fmt.Fprintf(&b, `<rect x="%s" y="%s" width="%s" height="%s"%s stroke-width="%s"/>`+"\n",
					fnum(x), fnum(y), fnum(w), fnum(h), r, lw)
			} else {
				fmt.Fprintf(&b, `<ellipse cx="%s" cy="%s" rx="%s" ry="%s" stroke-width="%s"/>`+"\n",
					fnum(x+w/2), fnum(y+h/2), fnum(w/2), fnum(h/2), lw)
			}
			if label, _ := m["label"].(string); label != "" {
				n := float64(strings.Count(label, "\n") + 1)
				top := y + h/2 - (labelSize+(n-1)*labelSize*1.2)/2
				svgText(&b, label, x+w/2, top, labelSize, "middle")
			}
		case "line":
			p, ok := linePoints(m, byID)
			if !ok {
				continue
			}
			w := numOr(m, "lw", 4)
			dash := ""
			if v, _ := m["dash"].(bool); v {
				dash = fmt.Sprintf(` stroke-dasharray="%s %s"`, fnum(w*4), fnum(w*3))
			}
			fmt.Fprintf(&b, `<polyline points="%s" stroke-width="%s"%s/>`+"\n", polyPoints(p), fnum(w), dash)
			arrow, _ := m["arrow"].(string)
			if _, has := m["arrow"]; !has && isConnector(m) {
				arrow = "end"
			}
			n := len(p)
			if arrow == "end" || arrow == "both" {
				arrowHead(&b, p[n-4], p[n-3], p[n-2], p[n-1], w)
			}
			if arrow == "start" || arrow == "both" {
				arrowHead(&b, p[2], p[3], p[0], p[1], w)
			}
		case "text":
			text, _ := m["text"].(string)
			svgText(&b, text, numOr(m, "x", 0), numOr(m, "y", 0), numOr(m, "size", 40), "start")
		case "stroke":
			p := ptsOf(m)
			w := numOr(m, "lw", 5)
			if len(p) == 2 {
				fmt.Fprintf(&b, `<circle cx="%s" cy="%s" r="%s" fill="black" stroke="none"/>`+"\n",
					fnum(p[0]), fnum(p[1]), fnum(w/2))
			} else if len(p) >= 4 {
				fmt.Fprintf(&b, `<polyline points="%s" stroke-width="%s"/>`+"\n", polyPoints(p), fnum(w))
			}
		}
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}

// renderDiagram writes current.svg and current.png for the current diagram
// (the last good one if the file is broken) and returns the PNG's path.
func renderDiagram() (string, error) {
	_, d, _, _, err := loadDiagram()
	if err != nil {
		return "", err
	}
	svg := filepath.Join(diagramDir(), "current.svg")
	doc := []byte(diagramSVG(d))
	if err := svgSafe(doc); err != nil {
		return "", fmt.Errorf("diagram picture: %w", err)
	}
	if err := writeAtomic(svg, doc); err != nil {
		return "", err
	}
	out := filepath.Join(diagramDir(), "current.png")
	if err := convertPicture("msvg", svg, out); err != nil {
		return "", err
	}
	return out, nil
}

func diagramAsk(target string, strokes [][]float64, text string) (map[string]any, error) {
	if err := checkTarget(target); err != nil {
		return nil, err
	}
	words := strings.TrimSpace(text)
	if words == "" {
		if len(strokes) == 0 {
			return nil, errors.New("nothing written")
		}
		var err error
		if words, err = transcribe(strokes); err != nil {
			return nil, err
		}
		if words == "" {
			return nil, errors.New("could not read the writing")
		}
	}
	_, d, _, _, err := loadDiagram()
	if err != nil {
		return nil, err
	}
	prompt := tabs.Clean(diagramPrompt(words, d))
	since, err := tabs.Send(target, prompt)
	if err != nil {
		return nil, err
	}
	log.Printf("diagram: asked %s (%d characters)", target, len(words))
	saveAskBase(blockKey(target, prompt, since.UnixMilli()), d)
	go followAsk(target, prompt, since)
	return map[string]any{"text": prompt, "shown": words, "since": since.UnixMilli()}, nil
}

func (b *bridge) diagramCall(kind string, raw json.RawMessage) (any, error) {
	switch kind {
	case "app.diagram.get":
		var req struct {
			Rev  string `json:"rev"`
			Wait int    `json:"wait"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return diagramGet(req.Rev, req.Wait)
	case "app.diagram.edit":
		var req struct {
			Ops []json.RawMessage `json:"ops"`
			Rid string            `json:"rid"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return once("diagram.edit", req.Rid, func() (any, error) { return diagramEdit(req.Ops) })
	case "app.diagram.new":
		return diagramNew()
	case "app.diagram.undo":
		return diagramUndo()
	case "app.diagram.ask":
		var req struct {
			Target  string      `json:"target"`
			Strokes [][]float64 `json:"strokes"`
			Text    string      `json:"text"`
			Rid     string      `json:"rid"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return once("diagram.ask", req.Rid, func() (any, error) { return diagramAsk(req.Target, req.Strokes, req.Text) })
	}
	return nil, fmt.Errorf("unknown app call %q", kind)
}
