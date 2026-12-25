package main

// Old files the bridge keeps are deleted once a day (review finding 15):
// handwriting images and drawings after 30 days, converted pictures after
// 7 days, archived diagrams beyond the newest 100, copies of reviews after 180 days.

import (
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type pruneRule struct {
	glob   string
	maxAge time.Duration // 0: no age limit
	keep   int           // 0: no count limit (newest kept)
}

func pruneRules() []pruneRule {
	const day = 24 * time.Hour
	return []pruneRule{
		{filepath.Join(chatDir, "*.png"), 30 * day, 0},
		{filepath.Join(chatDir, "drawings", "*"), 30 * day, 0},
		{filepath.Join(chatDir, "pictures", "*"), 7 * day, 0},
		{filepath.Join(diagramDir(), "archive", "*"), 0, 100},
		{filepath.Join(sheetDir(), "*.json"), 180 * day, 0},
	}
}

// prune deletes what the rules say is old and returns how many files it removed.
func prune(rules []pruneRule, now time.Time) int {
	n := 0
	for _, r := range rules {
		files, _ := filepath.Glob(r.glob)
		type fm struct {
			path string
			mod  time.Time
		}
		var fs []fm
		for _, f := range files {
			if st, err := os.Lstat(f); err == nil && st.Mode().IsRegular() {
				fs = append(fs, fm{f, st.ModTime()})
			}
		}
		sort.Slice(fs, func(i, j int) bool { return fs[i].mod.After(fs[j].mod) })
		for i, f := range fs {
			if r.maxAge > 0 && now.Sub(f.mod) > r.maxAge || r.keep > 0 && i >= r.keep {
				if os.Remove(f.path) == nil {
					n++
				}
			}
		}
	}
	return n
}

func pruneDaily() {
	for {
		if n := prune(pruneRules(), time.Now()); n > 0 {
			log.Printf("pruned %d old file(s)", n)
		}
		time.Sleep(24 * time.Hour)
	}
}
