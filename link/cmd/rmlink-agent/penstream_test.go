package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func pev(typ, code uint16, val int32) rawEvent {
	return rawEvent{Dev: 1, Sec: 100, Typ: typ, Code: code, Val: val}
}

func TestPenDecoderMapsAndReportsOncePerChange(t *testing.T) {
	d := newPenDecoder(20966, 15725)
	feed := func(es ...rawEvent) (out []penSample) {
		for _, e := range es {
			if s, ok := d.feed(e); ok {
				out = append(out, s)
			}
		}
		return
	}
	// In range, then tip down at the screen's centre.
	got := feed(pev(evKey, btnToolPen, 1), pev(evAbs, absX, 10483), pev(evAbs, absY, 7862), pev(evSyn, 0, 0))
	if len(got) != 1 || got[0].Flags != 2 {
		t.Fatalf("hover %+v", got)
	}
	got = feed(pev(evKey, btnTouch, 1), pev(evAbs, absPressure, 900), pev(evSyn, 0, 0))
	if len(got) != 1 || got[0].Flags != 3|8 || got[0].X < 701 || got[0].X > 703 || got[0].Y < 935 || got[0].Y > 937 {
		t.Fatalf("down %+v", got)
	}
	if got := feed(pev(evSyn, 0, 0)); len(got) != 0 {
		t.Errorf("an empty report made a sample")
	}
	got = feed(pev(evAbs, absX, 0), pev(evAbs, absY, 15725), pev(evSyn, 0, 0))
	if len(got) != 1 || got[0].X != 1404 || got[0].Y != 1872 {
		t.Errorf("corner %+v", got)
	}
	got = feed(pev(evKey, btnTouch, 0), pev(evAbs, absPressure, 0), pev(evSyn, 0, 0))
	if len(got) != 1 || got[0].Flags != 2 {
		t.Errorf("up %+v", got)
	}
}

func dialPen(t *testing.T, url string) *websocket.Conn {
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func readLines(t *testing.T, c *websocket.Conn, n int) []string {
	var out []string
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for len(out) < n {
		_, m, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("after %d lines: %v", len(out), err)
		}
		out = append(out, strings.Split(string(m), "\n")...)
	}
	return out
}

func TestPenStreamDeliversEverySample(t *testing.T) {
	pens = newPenHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/pen", servePen)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := dialPen(t, srv.URL+"/pen")
	defer c.Close()
	// Protocol 1 as before, so apps from before 25 Dec still work; "d" is new
	// and ignored by them.
	if hello := readLines(t, c, 2); hello[0] != "h 1 1404 1872" || hello[1] != "d 0" {
		t.Fatalf("hello %q", hello)
	}
	pens.setDevice(true)
	const n = 5000
	for i := 0; i < n; i++ {
		pens.send(penSample{T: int64(i), X: 1, Y: 2, Flags: 3})
	}
	got := readLines(t, c, n+1)
	if got[0] != "d 1" {
		t.Errorf("first %q", got[0])
	}
	for i, l := range got[1:] {
		if l != fmt.Sprintf("s %d 1.0 2.0 0 3", i) {
			t.Fatalf("line %d: %q", i, l)
		}
	}
}

func TestPenStateIsReadWhenTheDigitizerOpens(t *testing.T) {
	old := penStateAtOpen
	defer func() { penStateAtOpen = old }()
	// The agent starts while the pen is down at the screen's centre.
	penStateAtOpen = func(_ *os.File, d *penDecoder) { d.tip, d.pen, d.x, d.y, d.p = true, true, 10483, 7862, 900 }
	f, _ := os.CreateTemp(t.TempDir(), "event1")
	defer f.Close()
	dec := penOpened(f)
	// The first report changes only Y.
	dec.feed(pev(evAbs, absY, 7900))
	s, ok := dec.feed(pev(evSyn, 0, 0))
	if !ok || s.Flags&1 == 0 || s.Flags&8 != 0 || s.Y < 900 || s.Y > 960 || s.X < 690 || s.X > 720 {
		t.Errorf("first sample %+v (it must not start at the screen's edge)", s)
	}
}

func TestPenDecoderEraserLeaves(t *testing.T) {
	d := newPenDecoder(20966, 15725)
	var last penSample
	for _, e := range []rawEvent{pev(evKey, btnToolRubber, 1), pev(evSyn, 0, 0), pev(evKey, btnToolRubber, 0), pev(evAbs, absX, 1), pev(evSyn, 0, 0)} {
		if s, ok := d.feed(e); ok {
			last = s
		}
	}
	if last.Flags != 0 {
		t.Errorf("the eraser left but flags are %d", last.Flags)
	}
}

func TestRingKeepsNewest(t *testing.T) {
	r := newRing(4)
	for i := 0; i < 10; i++ {
		r.add(rawEvent{Sec: int64(i)})
	}
	evs := r.since(0)
	if len(evs) != 4 || evs[0].Sec != 6 || evs[3].Sec != 9 {
		t.Errorf("%+v", evs)
	}
	if len(r.since(8000)) != 2 {
		t.Error("since")
	}
}

func TestPenDecoderResyncsAfterDrop(t *testing.T) {
	d := newPenDecoder(20966, 15725)
	d.resync = func(d *penDecoder) { d.tip = false; d.p = 0 } // the device says: tip up
	for _, e := range []rawEvent{pev(evKey, btnToolPen, 1), pev(evKey, btnTouch, 1), pev(evAbs, absPressure, 900), pev(evSyn, 0, 0)} {
		d.feed(e)
	}
	// The tip-up was in what the kernel dropped.
	d.feed(pev(evSyn, synDropped, 0))
	if _, ok := d.feed(pev(evAbs, absX, 5000)); ok {
		t.Fatal("an event after a drop made a sample")
	}
	s, ok := d.feed(pev(evSyn, 0, 0))
	if !ok || s.Flags&1 != 0 {
		t.Errorf("after the resync the tip should be up: %+v %v", s, ok)
	}
}

func TestReaderStopIsAnnouncedAndReopenedSoon(t *testing.T) {
	pens = newPenHub()
	c, _ := pens.attach()
	old := penStateAtOpen
	defer func() { penStateAtOpen = old }()
	var mu sync.Mutex
	opens := []time.Time{}
	penStateAtOpen = func(*os.File, *penDecoder) {
		mu.Lock()
		opens = append(opens, time.Now())
		mu.Unlock()
	}
	path := t.TempDir() + "/event1"
	if err := os.WriteFile(path, nil, 0o600); err != nil { // reads EOF at once: a reader that stops
		t.Fatal(err)
	}
	startInk(path, "")
	var lines []string
	for len(lines) < 4 {
		select {
		case l := <-c:
			lines = append(lines, l)
		case <-time.After(3 * time.Second):
			t.Fatalf("lines %q", lines)
		}
	}
	if strings.Join(lines, ",") != "d 1,d 0,d 1,d 0" {
		t.Errorf("lines %q", lines)
	}
	mu.Lock()
	defer mu.Unlock()
	if gap := opens[1].Sub(opens[0]); gap > 300*time.Millisecond {
		t.Errorf("reopened after %v", gap)
	}
}
