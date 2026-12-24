package main

// Undo for the shared diagram: the bridge keeps the last maxHistory versions
// of current.json, in memory and in diagrams/history/ (NNNNNN.json, one file
// per version, plus "last", the file's bytes as the bridge last saw them), so
// a restart keeps them.
//
// A version is recorded whenever the file changes: when the bridge writes it
// (edit, new, an agent's diagram block) and when it notices that someone
// else did (every read of the file compares it to the last bytes seen).
// Only versions that are valid diagrams are kept. diagram.undo writes the
// latest one back without recording a new version.
//
// Reading the file to compare and writing it both happen under hist.mu, so a
// poll and an edit cannot interleave and record a change twice.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const maxHistory = 50

type histVersion struct {
	seq int
	b   []byte
}

var hist struct {
	mu   sync.Mutex
	home string // the diagram dir this belongs to (tests change HOME)
	vers []histVersion
	last []byte // current.json as last seen; nil: not seen yet
}

func historyDir() string { return filepath.Join(diagramDir(), "history") }

// histLoad (hist.mu held) loads the history from disk when the diagram dir
// differs from the one in memory.
func histLoad() {
	dir := diagramDir()
	if hist.home == dir {
		return
	}
	hist.home, hist.vers, hist.last = dir, nil, nil
	files, _ := filepath.Glob(filepath.Join(historyDir(), "*.json"))
	for _, f := range files {
		n, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".json"))
		if err != nil {
			continue
		}
		if b, err := os.ReadFile(f); err == nil {
			hist.vers = append(hist.vers, histVersion{n, b})
		}
	}
	sort.Slice(hist.vers, func(i, j int) bool { return hist.vers[i].seq < hist.vers[j].seq })
	if b, err := os.ReadFile(filepath.Join(historyDir(), "last")); err == nil {
		hist.last = b
	}
}

func histPath(seq int) string { return filepath.Join(historyDir(), fmt.Sprintf("%06d.json", seq)) }

// histSetLast (hist.mu held) remembers b as the file's bytes.
func histSetLast(b []byte) {
	if bytes.Equal(hist.last, b) && hist.last != nil {
		return
	}
	hist.last = append([]byte(nil), b...)
	if err := writeAtomic(filepath.Join(historyDir(), "last"), b); err != nil {
		log.Printf("diagram: history: %v", err)
	}
}

// histPush (hist.mu held) records prev as the version before a change.
func histPush(prev []byte) {
	if _, err := parseDiagram(prev); err != nil {
		return // a broken file is not worth going back to
	}
	if n := len(hist.vers); n > 0 && bytes.Equal(hist.vers[n-1].b, prev) {
		return
	}
	seq := 1
	if n := len(hist.vers); n > 0 {
		seq = hist.vers[n-1].seq + 1
	}
	v := histVersion{seq, append([]byte(nil), prev...)}
	if err := writeAtomic(histPath(seq), v.b); err != nil {
		log.Printf("diagram: history: %v", err)
	}
	hist.vers = append(hist.vers, v)
	for len(hist.vers) > maxHistory {
		os.Remove(histPath(hist.vers[0].seq))
		hist.vers = hist.vers[1:]
	}
}

// histObserve (hist.mu held) notes that current.json holds b: if it changed
// since last seen, the old bytes become a version.
func histObserve(b []byte) {
	histLoad()
	if hist.last != nil && !bytes.Equal(hist.last, b) {
		histPush(hist.last)
	}
	histSetLast(b)
}

// readObserved reads current.json (which exists) and records a change made
// by someone else.
func readObserved() ([]byte, error) {
	hist.mu.Lock()
	defer hist.mu.Unlock()
	b, err := os.ReadFile(diagramFile())
	if err != nil {
		return nil, err
	}
	histObserve(b)
	return b, nil
}

// writeDiagram writes out as current.json and records the version it replaces.
func writeDiagram(out []byte) error {
	hist.mu.Lock()
	defer hist.mu.Unlock()
	if b, err := os.ReadFile(diagramFile()); err == nil {
		histObserve(b)
	} else {
		histLoad()
	}
	if err := writeAtomic(diagramFile(), out); err != nil {
		return err
	}
	histObserve(out)
	return nil
}

// histArchive is diagramNew's write: current.json is moved to archive and an
// empty diagram written, as one undoable change.
func histArchive(archive string, out []byte) error {
	hist.mu.Lock()
	defer hist.mu.Unlock()
	if b, err := os.ReadFile(diagramFile()); err == nil {
		histObserve(b)
		if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
			return err
		}
		if err := os.Rename(diagramFile(), archive); err != nil {
			return err
		}
		log.Printf("diagram: archived as %s", archive)
	} else {
		histLoad()
	}
	if err := writeAtomic(diagramFile(), out); err != nil {
		return err
	}
	histObserve(out)
	return nil
}

func diagramUndo() (map[string]any, error) {
	if _, err := readDiagramFile(); err != nil {
		return nil, err
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	hist.mu.Lock()
	defer hist.mu.Unlock()
	b, err := os.ReadFile(diagramFile())
	if err != nil {
		return nil, err
	}
	histObserve(b)
	n := len(hist.vers)
	if n == 0 {
		return nil, errors.New("nothing to undo")
	}
	v := hist.vers[n-1]
	if err := writeAtomic(diagramFile(), v.b); err != nil {
		return nil, err
	}
	hist.vers = hist.vers[:n-1]
	os.Remove(histPath(v.seq))
	histSetLast(v.b)
	setGood(v.b)
	log.Printf("diagram: undo, %d versions left", n-1)
	return map[string]any{"rev": diagramRev(v.b), "doc": json.RawMessage(v.b)}, nil
}
