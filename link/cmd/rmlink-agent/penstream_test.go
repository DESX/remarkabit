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
	if len(got) != 1 || got[0].Flags != 3 || got[0].X < 701 || got[0].X > 703 || got[0].Y < 935 || got[0].Y > 937 {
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
	hello := readLines(t, c, 1)
	f := strings.Fields(hello[0])
	if len(f) != 7 || f[0] != "h" || f[1] != "2" || f[2] != "1404" || f[3] != "1872" || f[6] != "0" {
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
		if !strings.HasPrefix(l, fmt.Sprintf("s %d %d ", i+1, i)) {
			t.Fatalf("line %d: %q", i, l)
		}
	}
}

func TestPenStreamReplaysAfterReconnect(t *testing.T) {
	pens = newPenHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/pen", servePen)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for i := 0; i < 100; i++ {
		pens.send(penSample{T: int64(i), Flags: 3})
	}
	c := dialPen(t, srv.URL+"/pen?after=90&boot="+pens.boot)
	got := readLines(t, c, 11)
	c.Close()
	if len(got) != 11 || !strings.HasPrefix(got[1], "s 91 ") || !strings.HasPrefix(got[10], "s 100 ") {
		t.Errorf("replay %q", got)
	}
	// Another boot's numbers mean nothing here: no replay.
	c = dialPen(t, srv.URL+"/pen?after=90&boot=other")
	pens.send(penSample{T: 100, Flags: 3})
	got = readLines(t, c, 2)
	c.Close()
	if !strings.HasPrefix(got[1], "s 101 ") {
		t.Errorf("other boot %q", got)
	}
	// Older than what is kept: a lost line, then all that is kept.
	for i := 0; i < penKeep+50; i++ {
		pens.send(penSample{Flags: 3})
	}
	c = dialPen(t, srv.URL+"/pen?after=5&boot="+pens.boot)
	got = readLines(t, c, penKeep+2)
	c.Close()
	if got[1] != "l" || len(got) != penKeep+2 {
		t.Errorf("lost: %q... %d lines", got[:3], len(got))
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
	c, _, _ := pens.attach(0, "")
	path := t.TempDir() + "/event1"
	if err := os.WriteFile(path, nil, 0o600); err != nil { // reads EOF at once: a reader that stops
		t.Fatal(err)
	}
	var mu sync.Mutex
	opens := []time.Time{}
	go readRaw(path, 1, func(*os.File) {
		mu.Lock()
		opens = append(opens, time.Now())
		mu.Unlock()
		pens.setDevice(true)
	}, func() { pens.setDevice(false) }, func(rawEvent) {})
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
