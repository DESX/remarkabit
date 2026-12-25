package main

// How the agent edits the shared diagram without touching files
// (docs/diagram-format.md, "How the agent edits"):
//
// diagram.ask types the person's words, the whole diagram as compact JSON
// (their strokes simplified to whole pixels) and the format into the agent's
// tab. The agent answers in text and ends with one fenced block
//
//	```diagram
//	{"items": [...all of its items...], "delete": [ids], "move": [{"id","dx","dy"}]}
//	```
//
// When chat.reply sees that turn done, it applies the last such block once
// (one undo step), strips it from the text and reports
// diagram: {applied, error}.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"remarkabit/link/internal/tabs"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// diagramMarker marks a prompt as a shared-diagram prompt, so chat.reply
// knows to look for a diagram block in its reply.
const diagramMarker = "[shared diagram]"

// maxDiagramJSON is how long the diagram may be in the prompt before the
// person's strokes are simplified harder, then sent as boxes only.
const maxDiagramJSON = 12000

// diagramFormat is the format part of the prompt. tabs.Send types it as one
// line, so the block's layout is described in words.
const diagramFormat = `Format: pixels, origin top left, y down, later items on top. ` +
	`Kinds: rect/ellipse {x,y,w,h,label} (rect may have r, corner radius); text {x,y (top left),text (\n for new lines),size (default 40)}; ` +
	`line {pts:[x0,y0,x1,y1,...],arrow:"none"|"end"|"start"|"both",dash:true}; stroke {pts} is my freehand ink. ` +
	`To link boxes use a connector: a line with "from" and/or "to" set to item ids; it stays attached when they move, pts then holds only bends (may be empty), arrow defaults to "end". ` +
	`Any item may have lw, line width (default 4). Ids are unique; yours start with "a". ` +
	`Do not read or edit any file. Reply briefly in text, then end with exactly one fenced block: a line ` + "```diagram" +
	`, then {"items":[...]} holding ALL your items as they should be now (left out = deleted), optionally "delete":[ids of my items] and "move":[{"id","dx","dy"}] for my items, then a line ` + "```" + `.`

// diagramPrompt is typed into the agent's tab: the person's words, the
// diagram and the format.
func diagramPrompt(words string, d diagramDoc) string {
	js, note := compactDiagram(d)
	return words + " " + diagramMarker + " We share a diagram that I see live on my reMarkable. Here it is now" + note + ": " +
		js + " " + diagramFormat
}

// compactDiagram is d as compact JSON for the prompt, at most maxDiagramJSON
// long if simplifying the person's strokes can get it there; note says how
// they were shortened.
func compactDiagram(d diagramDoc) (string, string) {
	var js string
	for _, tol := range []float64{2, 4, 8} {
		js = compactJSON(d, tol, false)
		if len(js) <= maxDiagramJSON {
			return js, " (my strokes simplified)"
		}
	}
	return compactJSON(d, 0, true), ` (my strokes are too many to list: each is given only as its bounding box "bbox":[x,y,w,h])`
}

type compactStroke struct {
	ID   string `json:"id"`
	By   any    `json:"by,omitempty"`
	Kind string `json:"kind"`
	Pts  []int  `json:"pts,omitempty"`
	BBox []int  `json:"bbox,omitempty"`
	LW   any    `json:"lw,omitempty"`
}

func compactJSON(d diagramDoc, tol float64, bbox bool) string {
	items, _ := d["items"].([]any)
	out := make([]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok || m["kind"] != "stroke" || m["by"] == "agent" {
			out = append(out, it)
			continue
		}
		id, _ := m["id"].(string)
		s := compactStroke{ID: id, By: m["by"], Kind: "stroke", LW: m["lw"]}
		p := ptsOf(m)
		if bbox {
			s.BBox = bboxOf(p)
		} else {
			for _, v := range simplify(p, tol) {
				s.Pts = append(s.Pts, int(math.Round(v)))
			}
		}
		out = append(out, s)
	}
	doc := map[string]any{"size": d["size"], "items": out}
	if doc["size"] == nil {
		doc["size"] = []int{1540, 1500}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(doc)
	return strings.TrimSpace(b.String())
}

func bboxOf(p []float64) []int {
	if len(p) < 2 {
		return []int{0, 0, 0, 0}
	}
	minX, minY, maxX, maxY := p[0], p[1], p[0], p[1]
	for i := 0; i+1 < len(p); i += 2 {
		minX, maxX = math.Min(minX, p[i]), math.Max(maxX, p[i])
		minY, maxY = math.Min(minY, p[i+1]), math.Max(maxY, p[i+1])
	}
	r := func(f float64) int { return int(math.Round(f)) }
	return []int{r(minX), r(minY), r(maxX - minX), r(maxY - minY)}
}

// --- the agent's diagram block ---

var (
	diagramBlockRe = regexp.MustCompile("(?s)```diagram\\b(.*?)```")
	trailingBlank  = regexp.MustCompile(`\n{3,}`)
)

// splitDiagramBlock removes every diagram block from text, and an unclosed
// one at the end (still being written). block is the last complete block's
// content; found says whether there was one.
func splitDiagramBlock(text string) (rest, block string, found bool) {
	ms := diagramBlockRe.FindAllStringSubmatchIndex(text, -1)
	if len(ms) > 0 {
		last := ms[len(ms)-1]
		block, found = strings.TrimSpace(text[last[2]:last[3]]), true
	}
	rest = diagramBlockRe.ReplaceAllString(text, "")
	if i := strings.LastIndex(rest, "```diagram"); i >= 0 {
		rest = rest[:i]
	}
	rest = trailingBlank.ReplaceAllString(strings.TrimSpace(rest), "\n\n")
	return rest, block, found
}

type diagramBlock struct {
	Items  *[]json.RawMessage `json:"items"`
	Delete []string           `json:"delete"`
	Move   []struct {
		ID string   `json:"id"`
		DX *float64 `json:"dx"`
		DY *float64 `json:"dy"`
	} `json:"move"`
}

// applyBlock applies the agent's block to d: its items replace every item by
// the agent (at the place of the first of them, else on top), then the
// person's items are deleted and moved. Items whose id is the person's are
// skipped; missing ids are made up. Any malformed part fails it all.
//
// base, if known, is the diagram as it was sent to the agent with the ask
// (item id -> item JSON). Then whatever changed since wins over the agent's
// view of it (review finding 11): an item changed since is kept as it is now,
// an item deleted since stays deleted, an item added since (by the person or
// another agent) stays, and the person's items are moved or deleted only if
// unchanged since.
func applyBlock(d diagramDoc, js string, base map[string]string) error {
	var blk diagramBlock
	dec := json.NewDecoder(strings.NewReader(js))
	if err := dec.Decode(&blk); err != nil {
		return fmt.Errorf("the diagram block is not valid JSON: %v", err)
	}
	items, _ := d["items"].([]any)
	isAgent := func(m map[string]any) bool { return m["by"] == "agent" }
	userIDs, allIDs := map[string]bool{}, map[string]bool{}
	for _, it := range items {
		m, _ := it.(map[string]any)
		id, _ := m["id"].(string)
		allIDs[id] = true
		if !isAgent(m) {
			userIDs[id] = true
		}
	}
	var newItems []any
	if blk.Items != nil {
		var noID []map[string]any
		mine := map[string]bool{}
		for n, raw := range *blk.Items {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil || m == nil {
				return fmt.Errorf("diagram block: item %d is not an object", n+1)
			}
			m["by"] = "agent"
			id, has := m["id"]
			if !has || id == "" {
				noID = append(noID, m)
				newItems = append(newItems, m)
				continue
			}
			if s, ok := id.(string); ok {
				if userIDs[s] {
					log.Printf("diagram: block item %q skipped, the id is the person's", s)
					continue
				}
				if mine[s] {
					log.Printf("diagram: block item %q skipped, the id is used twice", s)
					continue
				}
				mine[s] = true
			}
			newItems = append(newItems, m)
		}
		next := 1
		for _, m := range noID {
			for allIDs["a"+strconv.Itoa(next)] || mine["a"+strconv.Itoa(next)] {
				next++
			}
			m["id"] = "a" + strconv.Itoa(next)
			mine[m["id"].(string)] = true
		}
		for n, it := range newItems {
			if err := validateItem(it.(map[string]any)); err != nil {
				return fmt.Errorf("diagram block: item %d: %v", n+1, err)
			}
		}
	}
	if base != nil && blk.Items != nil {
		newItems = mergeAgentItems(items, newItems, base)
	}
	changed := func(m map[string]any) bool {
		if base == nil {
			return false
		}
		id, _ := m["id"].(string)
		was, ok := base[id]
		return !ok || was != itemJSON(m)
	}
	del := map[string]bool{}
	for _, id := range blk.Delete {
		del[id] = true
	}
	for n, mv := range blk.Move {
		if mv.ID == "" || mv.DX == nil || mv.DY == nil {
			return fmt.Errorf("diagram block: move %d needs id, dx and dy", n+1)
		}
	}
	var out []any
	placed := blk.Items == nil
	for _, it := range items {
		m, _ := it.(map[string]any)
		if isAgent(m) {
			if blk.Items == nil {
				out = append(out, m)
			} else if !placed {
				out, placed = append(out, newItems...), true
			}
			continue
		}
		if del[m["id"].(string)] && !changed(m) {
			continue
		}
		for _, mv := range blk.Move {
			if mv.ID == m["id"] && !changed(m) {
				moveItem(m, *mv.DX, *mv.DY)
			}
		}
		out = append(out, m)
	}
	if !placed {
		out = append(out, newItems...)
	}
	if out == nil {
		out = []any{}
	}
	d["items"] = out
	if err := validateDiagram(d); err != nil {
		return fmt.Errorf("diagram block: %v", err)
	}
	return nil
}

// applyDiagramBlock applies js to the current diagram (the last good one if
// the file is broken) and writes it once.
func applyDiagramBlock(js string, base map[string]string) error {
	if _, err := readDiagramFile(); err != nil {
		return err
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	b, err := os.ReadFile(diagramFile())
	if err != nil {
		return err
	}
	d, perr := parseDiagram(b)
	if perr != nil {
		d, _ = lastGood()
	}
	if err := applyBlock(d, js, base); err != nil {
		return err
	}
	out, err := encodeDiagram(d)
	if err != nil {
		return err
	}
	if err := writeDiagram(out); err != nil {
		return err
	}
	setGood(out)
	return nil
}

// Blocks already applied, by (target, sent, since), with their outcome; kept
// in memory and in diagrams/applied.json so a restart does not apply one twice.
const maxApplied = 200

type appliedEntry struct {
	Key     string `json:"key"`
	Applied bool   `json:"applied"`
	Error   string `json:"error"`
}

var applied struct {
	mu      sync.Mutex
	home    string
	entries []appliedEntry
}

func appliedFile() string { return filepath.Join(diagramDir(), "applied.json") }

func blockKey(target, sent string, since int64) string {
	h := sha256.Sum256([]byte(target + "\x00" + sent + "\x00" + strconv.FormatInt(since, 10)))
	return hex.EncodeToString(h[:])[:24]
}

// applyBlockOnce applies the block of the turn (target, sent, since) the
// first time it is asked and returns the outcome every time.
func applyBlockOnce(target, sent string, since int64, js string) map[string]any {
	applied.mu.Lock()
	defer applied.mu.Unlock()
	if dir := diagramDir(); applied.home != dir {
		applied.home, applied.entries = dir, nil
		if b, err := os.ReadFile(appliedFile()); err == nil {
			json.Unmarshal(b, &applied.entries)
		}
	}
	key := blockKey(target, sent, since)
	for _, e := range applied.entries {
		if e.Key == key {
			return map[string]any{"applied": e.Applied, "error": e.Error}
		}
	}
	e := appliedEntry{Key: key, Applied: true}
	base, _ := loadAskBase(key)
	if err := applyDiagramBlock(js, base); err != nil {
		e.Applied, e.Error = false, oneLine(err.Error())
		log.Printf("diagram: agent's block in %s not applied: %s", target, e.Error)
	} else {
		log.Printf("diagram: applied the agent's block from %s", target)
	}
	applied.entries = append(applied.entries, e)
	if n := len(applied.entries); n > maxApplied {
		applied.entries = applied.entries[n-maxApplied:]
	}
	if b, err := json.Marshal(applied.entries); err == nil {
		if err := writeAtomic(appliedFile(), b); err != nil {
			log.Printf("diagram: %v", err)
		}
	}
	return map[string]any{"applied": e.Applied, "error": e.Error}
}

// diagramReply post-processes chat.reply's text for a shared-diagram prompt:
// the block is taken out of the text and, once the turn is done, applied.
// diag is nil unless a complete block was found in a done turn.
func diagramReply(target, sent string, since int64, state, text string) (string, map[string]any) {
	if !strings.Contains(sent, diagramMarker) {
		return text, nil
	}
	rest, block, found := splitDiagramBlock(text)
	if !found || state != "done" {
		return rest, nil
	}
	return rest, applyBlockOnce(target, sent, since, block)
}

// itemJSON is an item's canonical JSON (map keys sorted), for comparing.
func itemJSON(m map[string]any) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// mergeAgentItems is the agent's new list of its items, adjusted for what
// changed in cur (the diagram now) since base (what the agent was shown).
func mergeAgentItems(cur []any, blockItems []any, base map[string]string) []any {
	now := map[string]map[string]any{}
	for _, it := range cur {
		if m, ok := it.(map[string]any); ok && m["by"] == "agent" {
			id, _ := m["id"].(string)
			now[id] = m
		}
	}
	inBlock := map[string]bool{}
	var out []any
	for _, it := range blockItems {
		m := it.(map[string]any)
		id, _ := m["id"].(string)
		inBlock[id] = true
		c, isNow := now[id]
		_, wasThere := base[id]
		switch {
		case wasThere && !isNow:
			log.Printf("diagram: block item %q skipped, deleted since the ask", id)
		case isNow && wasThere && base[id] != itemJSON(c):
			log.Printf("diagram: block item %q kept as it is, changed since the ask", id)
			out = append(out, c)
		case isNow && !wasThere:
			log.Printf("diagram: block item %q kept as it is, added since the ask", id)
			out = append(out, c)
		default:
			out = append(out, m)
		}
	}
	// Agent items the block leaves out: dropped (the agent deleted them) only
	// if they are as the agent saw them; otherwise kept.
	for _, it := range cur {
		m, ok := it.(map[string]any)
		if !ok || m["by"] != "agent" {
			continue
		}
		id, _ := m["id"].(string)
		if inBlock[id] {
			continue
		}
		if was, ok := base[id]; !ok || was != itemJSON(m) {
			out = append(out, m)
		}
	}
	return out
}

// The diagram each ask was sent with, by blockKey, in diagrams/asks/.
const maxAskBases = 50

func askDir() string { return filepath.Join(diagramDir(), "asks") }

func saveAskBase(key string, d diagramDoc) {
	items, _ := d["items"].([]any)
	base := map[string]string{}
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			id, _ := m["id"].(string)
			base[id] = itemJSON(m)
		}
	}
	b, err := json.Marshal(base)
	if err == nil {
		err = os.MkdirAll(askDir(), 0o700)
	}
	if err == nil {
		err = writeAtomic(filepath.Join(askDir(), key+".json"), b)
	}
	if err != nil {
		log.Printf("diagram: keeping the ask's diagram: %v", err)
		return
	}
	files, _ := filepath.Glob(filepath.Join(askDir(), "*.json"))
	if len(files) > maxAskBases {
		sort.Slice(files, func(i, j int) bool { return modTime(files[i]).Before(modTime(files[j])) })
		for _, f := range files[:len(files)-maxAskBases] {
			os.Remove(f)
		}
	}
}

func modTime(f string) time.Time {
	st, err := os.Stat(f)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

func loadAskBase(key string) (map[string]string, bool) {
	b, err := os.ReadFile(filepath.Join(askDir(), key+".json"))
	if err != nil {
		return nil, false
	}
	var base map[string]string
	if json.Unmarshal(b, &base) != nil {
		return nil, false
	}
	return base, true
}

// followAsk watches the ask's turn and applies the agent's block when it is
// done, whether or not an app is polling (review finding 4). Gives up after
// 30 minutes.
func followAsk(target, prompt string, since time.Time) {
	end := time.Now().Add(30 * time.Minute)
	for time.Now().Before(end) {
		time.Sleep(3 * time.Second)
		r, err := tabs.LatestReply(target, prompt, since)
		if err != nil {
			continue // the tab may be gone for a moment
		}
		if r.State == tabs.StateDone {
			diagramReply(target, prompt, since.UnixMilli(), r.State, r.Text)
			return
		}
	}
	log.Printf("diagram: stopped following the ask in %s after 30 minutes", target)
}
