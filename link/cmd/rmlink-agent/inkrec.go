package main

// The ink record: the last pen and touch events, kept on the tablet's disk so
// a complaint ("it skipped letters at ten past seven") can be explained from
// the record afterwards, without asking for the writing to be repeated, even
// across an agent restart or a reboot.
//
// - Raw events from the digitizer (event1) and the touchscreen (event2), in
//   segments of 2 MB, the newest 8 kept (16 MB, ~13 min of steady writing):
//   16 bytes each, little endian: ms int64, dev u8, type u8, code u16, val i32.
// - The apps' own pen lines ("[remarkabit]" in xochitl's journal), copied
//   while the pen is used, since the journal is small (10 MB) and rotates fast.
//
// Local only: nothing here goes over the link. Off while
// /home/root/.config/remarkabit/no-inkrec exists. Clear with /inklog?clear=1,
// or by removing the inkrec and inklog folders.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	inkSegMax  = 2 << 20
	inkSegKeep = 8
	inkRecSize = 16
	appLogMax  = 1 << 20
	inkQueue   = 1 << 18 // events held at most while the disk stalls (minutes of writing)
)

type inkRecorder struct {
	qmu     sync.Mutex // held only to append or take the queue: the pen's reader never waits for the disk
	queue   []rawEvent
	mu      sync.Mutex
	dir     string
	offFile string
	f       *os.File
	w       *bufio.Writer
	size    int64
	off     bool
	failed  bool
	penSeen bool  // pen events since the apps' lines were last copied
	penFrom int64 // ms of the first and last of them
	penLast int64
	lastJ   string // timestamp of the last journal line copied
}

func stateDir() string {
	if d := os.Getenv("RMLINK_INKLOG_DIR"); d != "" {
		return d
	}
	return "/home/root/.local/state/remarkabit"
}

var inkRec = newInkRecorder(filepath.Join(stateDir(), "inkrec"), "/home/root/.config/remarkabit/no-inkrec")

func newInkRecorder(dir, offFile string) *inkRecorder {
	r := &inkRecorder{dir: dir, offFile: offFile}
	r.checkOff()
	return r
}

func (r *inkRecorder) checkOff() {
	_, err := os.Stat(r.offFile)
	r.off = r.offFile != "" && err == nil
}

// add records one event (from the digitizer and touchscreen readers). It only
// queues it; flush, on its own goroutine, does the disk work.
func (r *inkRecorder) add(e rawEvent) {
	r.qmu.Lock()
	if len(r.queue) < inkQueue {
		r.queue = append(r.queue, e)
	}
	r.qmu.Unlock()
}

// write puts one event in the record (r.mu held).
func (r *inkRecorder) write(e rawEvent) {
	if r.off || r.failed {
		return
	}
	if e.Dev == 1 {
		if !r.penSeen {
			r.penSeen, r.penFrom = true, e.ms()
		}
		r.penLast = e.ms()
	}
	if r.f == nil || r.size+inkRecSize > inkSegMax {
		if err := r.rotate(e.ms()); err != nil {
			log.Printf("ink record: %v; not recording", err)
			r.failed = true
			return
		}
	}
	var b [inkRecSize]byte
	binary.LittleEndian.PutUint64(b[0:], uint64(e.ms()))
	b[8] = e.Dev
	b[9] = byte(e.Typ)
	binary.LittleEndian.PutUint16(b[10:], e.Code)
	binary.LittleEndian.PutUint32(b[12:], uint32(e.Val))
	r.w.Write(b[:])
	r.size += inkRecSize
}

func (r *inkRecorder) rotate(ms int64) error {
	if r.f != nil {
		r.w.Flush()
		r.f.Close()
		r.f = nil
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(r.dir, fmt.Sprintf("ev-%013d.bin", ms)), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	r.f, r.w, r.size = f, bufio.NewWriterSize(f, 64<<10), 0
	segs := r.segments()
	for len(segs) > inkSegKeep {
		os.Remove(segs[0])
		segs = segs[1:]
	}
	return nil
}

func (r *inkRecorder) segments() []string {
	segs, _ := filepath.Glob(filepath.Join(r.dir, "ev-*.bin"))
	sort.Strings(segs)
	return segs
}

func (r *inkRecorder) flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.qmu.Lock()
	q := r.queue
	r.queue = nil
	r.qmu.Unlock()
	for _, e := range q {
		r.write(e)
	}
	if r.w != nil {
		r.w.Flush()
	}
}

// copyDue: copy the apps' lines when the pen has rested 5 s (journalctl takes a
// good part of a core for a while, which writing would feel), at most every
// 30 s; in non-stop writing after 90 s, before the 2 minutes copyAppLines looks back.
func (r *inkRecorder) copyDue(now, lastCopy int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.penSeen {
		return false
	}
	return now-r.penLast >= 5000 && now-lastCopy >= 30000 || now-r.penFrom >= 90000
}

// run flushes every 2 s and copies the apps' lines after pen use.
func (r *inkRecorder) run() {
	t := time.NewTicker(2 * time.Second)
	var lastCopy int64
	for k := 1; ; k++ {
		<-t.C
		r.flush()
		if k%5 == 0 {
			r.mu.Lock()
			wasOff := r.off
			r.checkOff()
			if r.off && !wasOff {
				log.Printf("ink record: off (%s)", r.offFile)
			}
			r.mu.Unlock()
		}
		if now := time.Now().UnixMilli(); r.copyDue(now, lastCopy) {
			r.copyAppLines()
			lastCopy = now
		}
	}
}

// since returns the recorded events from..to (ms), oldest first.
func (r *inkRecorder) since(from, to int64) []rawEvent {
	r.flush()
	r.mu.Lock()
	segs := r.segments()
	r.mu.Unlock()
	var out []rawEvent
	for i, s := range segs {
		if i+1 < len(segs) {
			if next, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(segs[i+1]), "ev-"), ".bin"), 10, 64); next < from {
				continue
			}
		}
		data, err := os.ReadFile(s)
		if err != nil {
			continue
		}
		for o := 0; o+inkRecSize <= len(data); o += inkRecSize {
			b := data[o:]
			ms := int64(binary.LittleEndian.Uint64(b))
			if ms < from || ms > to {
				continue
			}
			out = append(out, rawEvent{Dev: b[8], Sec: ms / 1000, Usec: int32(ms%1000) * 1000,
				Typ: uint16(b[9]), Code: binary.LittleEndian.Uint16(b[10:]), Val: int32(binary.LittleEndian.Uint32(b[12:]))})
		}
	}
	return out
}

// journalSince is the apps' "[remarkabit]" lines in xochitl's journal since
// the given time; a var so tests can stand in for journalctl.
var journalSince = func(since time.Time) []string {
	out, _ := exec.Command("journalctl", "-u", "xochitl", "--no-pager", "-o", "short-iso-precise",
		"--since", "@"+strconv.FormatInt(since.Unix(), 10)).Output()
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, "[remarkabit]") {
			lines = append(lines, l)
		}
	}
	return lines
}

// lineTime is a journal line's time, zero if it has none. The offset is
// "+00:00" from newer systemd and "+0000" from older.
func lineTime(l string) time.Time {
	s := strings.SplitN(l, " ", 2)[0]
	for _, layout := range []string{"2006-01-02T15:04:05.999999Z07:00", "2006-01-02T15:04:05.999999Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// copyAppLines appends the apps' new lines to app.log (two files of 1 MB).
func (r *inkRecorder) copyAppLines() {
	r.flush()
	r.mu.Lock()
	if r.off || !r.penSeen {
		r.mu.Unlock()
		return
	}
	r.penSeen = false
	last := r.lastJ
	r.mu.Unlock()
	since := time.Now().Add(-2 * time.Minute)
	if t := lineTime(last); !t.IsZero() && t.After(since) {
		since = t
	}
	var b bytes.Buffer
	for _, l := range journalSince(since.Add(-time.Second)) {
		if l <= last { // already copied (iso timestamps sort as text)
			continue
		}
		b.WriteString(l + "\n")
		last = l
	}
	if b.Len() == 0 {
		return
	}
	path := filepath.Join(r.dir, "app.log")
	if st, err := os.Stat(path); err == nil && st.Size() > appLogMax {
		os.Rename(path, path+".1")
	}
	os.MkdirAll(r.dir, 0o700)
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		f.Write(b.Bytes())
		f.Close()
	}
	r.mu.Lock()
	r.lastJ = last
	r.mu.Unlock()
}

// appLines is the apps' lines from..to: the copies, then the journal itself.
func (r *inkRecorder) appLines(from, to time.Time) []string {
	seen := map[string]bool{}
	var out []string
	keep := func(l string) {
		t := lineTime(l)
		if seen[l] || t.IsZero() || t.Before(from) || t.After(to) {
			return
		}
		seen[l] = true
		out = append(out, l)
	}
	for _, p := range []string{filepath.Join(r.dir, "app.log.1"), filepath.Join(r.dir, "app.log")} {
		data, _ := os.ReadFile(p)
		for _, l := range strings.Split(string(data), "\n") {
			keep(l)
		}
	}
	for _, l := range journalSince(from) {
		keep(l)
	}
	sort.Strings(out)
	return out
}

func (r *inkRecorder) clear() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.qmu.Lock()
	r.queue = nil
	r.qmu.Unlock()
	if r.f != nil {
		r.w.Flush()
		r.f.Close()
		r.f = nil
	}
	r.lastJ = ""
	err := os.RemoveAll(r.dir)
	if e := os.RemoveAll(filepath.Join(filepath.Dir(r.dir), "inklog")); err == nil {
		err = e
	}
	return err
}

// serveInkLog is /inklog: writes the recorded raw pen and touch events, the
// pen samples and strokes made from them, and the apps' own lines, for a
// window, to a file under ~/.local/state/remarkabit/inklog/ (the newest 20
// kept). ?sec=N (default 300, at most 3600) ending ?at= (RFC 3339 or unix
// ms; default now); ?note= is written at the top. ?clear=1 deletes the record
// and the dumps.
func serveInkLog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(err error) {
		w.WriteHeader(500)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
	}
	q := r.URL.Query()
	if q.Get("clear") == "1" {
		if err := inkRec.clear(); err != nil {
			fail(err)
			return
		}
		log.Printf("ink record: cleared")
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "cleared": true})
		return
	}
	sec, _ := strconv.Atoi(q.Get("sec"))
	if sec <= 0 || sec > 3600 {
		sec = 300
	}
	now := time.Now()
	to := now
	if a := q.Get("at"); a != "" {
		if t, err := time.Parse(time.RFC3339, a); err == nil {
			to = t
		} else if ms, err := strconv.ParseInt(a, 10, 64); err == nil {
			to = time.UnixMilli(ms)
		}
	}
	from := to.Add(-time.Duration(sec) * time.Second)
	evs := inkRec.since(from.UnixMilli(), to.UnixMilli())
	dir := filepath.Join(stateDir(), "inklog")
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, now.UTC().Format("20060102-150405")+".txt")
	f, err := os.Create(path)
	if err != nil {
		fail(err)
		return
	}
	defer f.Close()
	bw := bufio.NewWriter(f)
	defer bw.Flush()
	fmt.Fprintf(bw, "# remarkabit ink log %s: %s to %s, note %q\n", now.UTC().Format(time.RFC3339),
		from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), q.Get("note"))
	fmt.Fprintf(bw, "# e <dev> <ms> <type> <code> <value>: dev 1 = pen (event1), 2 = touch (event2); ms = kernel time (UTC epoch)\n")
	fmt.Fprintf(bw, "# s <ms> <x> <y> <pressure> <flags>: pen samples (screen px; flags 1 tip, 2 in range, 4 eraser)\n")
	fmt.Fprintf(bw, "# j <journal line>: the apps' own lines\n")
	dec := newPenDecoder(0, 0)
	strokes, samples, inStroke, strokeN := 0, 0, false, 0
	for _, e := range evs {
		fmt.Fprintf(bw, "e %d %d %d %d %d\n", e.Dev, e.ms(), e.Typ, e.Code, e.Val)
		if e.Dev != 1 {
			continue
		}
		if s, ok := dec.feed(e); ok {
			samples++
			fmt.Fprintln(bw, s.line())
			tip := s.Flags&1 != 0
			if tip {
				strokeN++
			}
			if tip && !inStroke {
				strokes++
				inStroke, strokeN = true, 1
				fmt.Fprintf(bw, "# stroke %d down at %.0f,%.0f\n", strokes, s.X, s.Y)
			} else if !tip && inStroke {
				inStroke = false
				fmt.Fprintf(bw, "# stroke %d up: %d samples\n", strokes, strokeN)
			}
		}
	}
	apps := inkRec.appLines(from, to)
	for _, l := range apps {
		fmt.Fprintln(bw, "j "+l)
	}
	dumps, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	sort.Strings(dumps)
	for len(dumps) > 20 {
		os.Remove(dumps[0])
		dumps = dumps[1:]
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "file": path, "events": len(evs), "pen samples": samples,
		"strokes": strokes, "app lines": len(apps)})
}
