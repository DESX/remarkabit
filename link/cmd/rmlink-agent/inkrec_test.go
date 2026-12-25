package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func recEv(ms int64, dev uint8) rawEvent {
	return rawEvent{Dev: dev, Sec: ms / 1000, Usec: int32(ms%1000) * 1000, Typ: evAbs, Code: absX, Val: int32(ms % 20000)}
}

func TestInkRecordKeepsNewestAndSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	r := newInkRecorder(filepath.Join(dir, "inkrec"), filepath.Join(dir, "off"))
	perSeg := int64(inkSegMax / inkRecSize)
	total := perSeg*(inkSegKeep+3) + 10 // more than the record keeps
	for i := int64(0); i < total; i++ {
		r.add(recEv(1_000_000+i, 1))
		if i%4096 == 0 {
			r.flush() // the agent does this every 2 s
		}
	}
	r.flush()
	if n := len(r.segments()); n != inkSegKeep {
		t.Fatalf("%d segments", n)
	}
	// A new agent (restart) reads what the old one wrote.
	r2 := newInkRecorder(filepath.Join(dir, "inkrec"), filepath.Join(dir, "off"))
	end := int64(1_000_000) + total - 1
	got := r2.since(end-99, end)
	if len(got) != 100 || got[0].ms() != end-99 || got[99].ms() != end || got[99].Val != int32(end%20000) || got[0].Dev != 1 {
		t.Fatalf("window: %d events, first %+v", len(got), got[0])
	}
	if old := r2.since(0, 1_000_000+perSeg); len(old) != 0 {
		t.Errorf("events older than the kept segments came back: %d", len(old))
	}
}

// The pen's reader must not wait while the record is busy with the disk.
func TestInkRecordAddNeverWaitsForTheDisk(t *testing.T) {
	r := newInkRecorder(filepath.Join(t.TempDir(), "inkrec"), "")
	r.mu.Lock() // a flush or rotation under way
	done := make(chan bool)
	go func() {
		for i := int64(0); i < 1000; i++ {
			r.add(recEv(1000+i, 1))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("add waited for the disk")
	}
	r.mu.Unlock()
	if got := r.since(0, 1e12); len(got) != 1000 {
		t.Fatalf("%d events recorded", len(got))
	}
}

func TestInkRecordCopiesAppLinesInAPause(t *testing.T) {
	r := newInkRecorder(filepath.Join(t.TempDir(), "inkrec"), "")
	if r.copyDue(1e9, 0) {
		t.Error("due without the pen")
	}
	for ms := int64(1_000_000); ms <= 1_010_000; ms += 500 {
		r.add(recEv(ms, 1))
	}
	r.flush()
	for _, c := range []struct {
		now, last int64
		want      bool
	}{{1_011_000, 0, false}, {1_015_000, 0, true}, {1_015_000, 1_000_000, false}, {1_089_000, 1_088_000, false}, {1_090_000, 1_088_000, true}} {
		if got := r.copyDue(c.now, c.last); got != c.want {
			t.Errorf("now %d, last copy %d: %v", c.now, c.last, got)
		}
	}
}

func TestInkRecordOffAndClear(t *testing.T) {
	dir := t.TempDir()
	off := filepath.Join(dir, "no-inkrec")
	os.WriteFile(off, nil, 0o600)
	r := newInkRecorder(filepath.Join(dir, "inkrec"), off)
	r.add(recEv(5000, 1))
	r.flush()
	if len(r.segments()) != 0 {
		t.Fatal("recorded while off")
	}
	os.Remove(off)
	r.checkOff()
	r.add(recEv(6000, 2))
	r.flush()
	os.MkdirAll(filepath.Join(dir, "inklog"), 0o700)
	os.WriteFile(filepath.Join(dir, "inklog", "x.txt"), []byte("x"), 0o600)
	if err := r.clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "inkrec")); !os.IsNotExist(err) {
		t.Error("record not cleared")
	}
	if _, err := os.Stat(filepath.Join(dir, "inklog")); !os.IsNotExist(err) {
		t.Error("dumps not cleared")
	}
	r.add(recEv(7000, 1)) // records again after a clear
	if got := r.since(0, 1e12); len(got) != 1 {
		t.Errorf("after clear: %d", len(got))
	}
}

func TestInkLogDumpsAPastWindowWithAppLines(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RMLINK_INKLOG_DIR", dir)
	old, oldJ := inkRec, journalSince
	defer func() { inkRec, journalSince = old, oldJ }()
	inkRec = newInkRecorder(filepath.Join(dir, "inkrec"), "")
	at := time.Date(2026, 12, 25, 0, 35, 40, 0, time.UTC)
	j := []string{
		"2026-12-25T00:35:32.100000+00:00 reMarkable xochitl[1]: [remarkabit] pen down 10,20 (digitizer)",
		"2026-12-25T00:35:33.200000+00:00 reMarkable xochitl[1]: [remarkabit] pen up (lifted, digitizer): 3 samples",
	}
	journalSince = func(time.Time) []string { return j }
	inkRec.add(recEv(at.Add(-time.Hour).UnixMilli(), 1)) // outside the window
	base := at.Add(-8 * time.Second).UnixMilli()
	for k, e := range []rawEvent{pev(evKey, btnToolPen, 1), pev(evKey, btnTouch, 1), pev(evAbs, absX, 100), pev(evSyn, 0, 0),
		pev(evAbs, absX, 200), pev(evSyn, 0, 0), pev(evKey, btnTouch, 0), pev(evSyn, 0, 0)} {
		e.Sec, e.Usec = (base+int64(k))/1000, int32((base+int64(k))%1000)*1000
		inkRec.add(e)
	}
	inkRec.copyAppLines()
	j = nil // the journal rotated: the copy must still have them
	w := httptest.NewRecorder()
	serveInkLog(w, httptest.NewRequest("GET", "/inklog?sec=60&at="+at.Format(time.RFC3339)+"&note=test", nil))
	var res map[string]any
	json.Unmarshal(w.Body.Bytes(), &res)
	if res["events"] != 8.0 || res["strokes"] != 1.0 || res["app lines"] != 2.0 {
		t.Fatalf("%v", res)
	}
	data, _ := os.ReadFile(res["file"].(string))
	if !strings.Contains(string(data), "# stroke 1 up: 2 samples") || !strings.Contains(string(data), "j 2026-12-25T00:35:33") {
		t.Errorf("dump:\n%s", data)
	}
	// The copy does not double lines it already has.
	j = []string{"2026-12-25T00:35:33.200000+00:00 reMarkable xochitl[1]: [remarkabit] pen up (lifted, digitizer): 3 samples"}
	inkRec.penSeen = true
	inkRec.copyAppLines()
	b, _ := os.ReadFile(filepath.Join(dir, "inkrec", "app.log"))
	if n := strings.Count(string(b), "\n"); n != 2 {
		t.Errorf("app.log has %d lines", n)
	}
}

func TestLineTimeOffsetLayouts(t *testing.T) {
	want := time.Date(2026, 12, 25, 0, 35, 32, 100000000, time.UTC)
	for _, s := range []string{"2026-12-25T00:35:32.100000+00:00", "2026-12-25T00:35:32.100000+0000",
		"2026-12-25T02:35:32.100000+02:00", "2026-12-25T02:35:32.100000+0200", "2026-12-25T00:35:32.100000Z"} {
		if got := lineTime(s + " reMarkable xochitl[1]: [remarkabit] pen down"); !got.Equal(want) {
			t.Errorf("%s: %v", s, got)
		}
	}
	if got := lineTime("-- No entries --"); !got.IsZero() {
		t.Errorf("not a journal line: %v", got)
	}
}
