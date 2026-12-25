package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestPenStreamDeliversEverySample(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/pen", servePen)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/pen", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, hello, _ := c.ReadMessage()
	if string(hello) != "h 1 1404 1872" {
		t.Fatalf("hello %q", hello)
	}
	time.Sleep(50 * time.Millisecond)
	const n = 5000
	for i := 0; i < n; i++ {
		pens.send(penSample{T: int64(i), X: 1, Y: 2, Flags: 3}.line())
	}
	got := 0
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for got < n {
		_, m, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("after %d: %v", got, err)
		}
		got += strings.Count(string(m), "\n") + 1
	}
	if got != n {
		t.Errorf("got %d of %d", got, n)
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
