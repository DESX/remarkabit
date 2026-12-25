package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeTablet struct {
	mono    time.Duration
	starts  []time.Duration
	jErr    error
	held    error
	started int
}

func (f *fakeTablet) guard(idleSince time.Time) *guard {
	a := newActivity(idleSince)
	return &guard{
		breaker: func() error { return f.held },
		starts:  func() ([]time.Duration, error) { return f.starts, f.jErr },
		mono:    func() time.Duration { return f.mono },
		wall:    func() time.Time { return time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC) },
		input:   a,
		start:   func() (string, error) { f.started++; f.starts = append(f.starts, f.mono); return "active", nil },
	}
}

var idle = time.Now().Add(-time.Hour) // nobody touched the tablet for an hour

func TestBudgetAllowsTwoRecentStarts(t *testing.T) {
	f := &fakeTablet{mono: time.Hour, starts: []time.Duration{10 * time.Second, time.Hour - 5*time.Minute, time.Hour - time.Minute}}
	g := f.guard(idle)
	if _, err := g.restart(false); err != nil {
		t.Fatalf("2 starts in the window (the boot's start long ago): %v", err)
	}
	if f.started != 1 {
		t.Fatalf("started %d times", f.started)
	}
	_, err := g.restart(false)
	if err == nil || !strings.Contains(err.Error(), "restart budget: 3 starts") {
		t.Fatalf("3rd start in 10 min must be refused, got %v", err)
	}
	if f.started != 1 {
		t.Fatal("restarted although refused")
	}
}

func TestBudgetTryAtTime(t *testing.T) {
	now := 2 * time.Hour
	f := &fakeTablet{mono: now, starts: []time.Duration{now - 9*time.Minute, now - 4*time.Minute, now - time.Minute}}
	err := f.guard(idle).checkBudget()
	// The oldest leaves the window in 1 min (+5 s margin): wall 23:00 + 65 s = 23:01.
	if err == nil || !strings.Contains(err.Error(), "try at 23:01 UTC (in 2 min)") {
		t.Fatalf("got %v", err)
	}
	// With 4 starts the second oldest must leave too.
	f.starts = append([]time.Duration{now - 9*time.Minute - 30*time.Second}, f.starts...)
	err = f.guard(idle).checkBudget()
	if err == nil || !strings.Contains(err.Error(), "4 starts") || !strings.Contains(err.Error(), "try at 23:01") {
		t.Fatalf("got %v", err)
	}
	// Once the window has passed, restarts are allowed again.
	f.mono = now + 10*time.Minute
	if err := f.guard(idle).checkBudget(); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetCountsOwnRestartsTheJournalMissed(t *testing.T) {
	f := &fakeTablet{mono: time.Hour}
	g := f.guard(idle)
	g.start = func() (string, error) { f.started++; return "active", nil } // journal never sees them
	for i := 0; i < maxStarts; i++ {
		f.mono += time.Minute
		if _, err := g.restart(false); err != nil {
			t.Fatalf("restart %d: %v", i+1, err)
		}
	}
	f.mono += time.Minute
	if _, err := g.restart(false); err == nil {
		t.Fatal("4th restart in 4 minutes allowed although the agent made 3 itself")
	}
	if f.started != 3 {
		t.Fatalf("started %d", f.started)
	}
}

func TestBudgetDoesNotDoubleCount(t *testing.T) {
	f := &fakeTablet{mono: time.Hour}
	g := f.guard(idle)
	g.restart(false) // the fake journal records it at the same time as g.own
	f.mono += time.Minute
	if _, err := g.restart(false); err != nil {
		t.Fatalf("2nd restart refused, own and journal entry counted twice? %v", err)
	}
}

func TestBudgetFailsClosed(t *testing.T) {
	f := &fakeTablet{mono: time.Hour, jErr: errors.New("journal gone")}
	if _, err := f.guard(idle).restart(true); err == nil || !strings.Contains(err.Error(), "cannot read xochitl's start history") {
		t.Fatalf("got %v", err)
	}
	f = &fakeTablet{mono: -1}
	if _, err := f.guard(idle).restart(true); err == nil || !strings.Contains(err.Error(), "monotonic clock") {
		t.Fatalf("got %v", err)
	}
	if f.started != 0 {
		t.Fatal("restarted")
	}
}

func TestBudgetFutureStartsCount(t *testing.T) {
	f := &fakeTablet{mono: time.Hour, starts: []time.Duration{2 * time.Hour, 2 * time.Hour, 2 * time.Hour}}
	if err := f.guard(idle).checkBudget(); err == nil {
		t.Fatal("starts from 'the future' were ignored")
	}
}

func TestBreakerAndForce(t *testing.T) {
	f := &fakeTablet{mono: time.Hour, held: errors.New("stock: the off switch is set")}
	if _, err := f.guard(idle).restart(true); err == nil || !strings.HasPrefix(err.Error(), "xovi is held off, not restarting xochitl: stock: the off switch") {
		t.Fatalf("force must not override the breaker: %v", err)
	}
	f = &fakeTablet{mono: time.Hour, starts: []time.Duration{time.Hour - 3*time.Minute, time.Hour - 2*time.Minute, time.Hour - time.Minute}}
	if _, err := f.guard(idle).restart(true); err == nil || !strings.Contains(err.Error(), "restart budget") {
		t.Fatalf("force must not override the budget: %v", err)
	}
	f = &fakeTablet{mono: time.Hour}
	g := f.guard(time.Now()) // just used
	if _, err := g.restart(false); err == nil || !strings.HasPrefix(err.Error(), "busy:") {
		t.Fatalf("got %v", err)
	}
	if _, err := g.restart(true); err != nil {
		t.Fatalf("force skips the idle check: %v", err)
	}
}

func TestParseJournalStarts(t *testing.T) {
	out := `{"__MONOTONIC_TIMESTAMP":"12500000","__CURSOR":"s=1"}
-- No entries --
{"__MONOTONIC_TIMESTAMP":"bad"}
not json {
{"__MONOTONIC_TIMESTAMP":"600000001"}
`
	got := parseJournalStarts(out)
	want := []time.Duration{12500 * time.Millisecond, 600000001 * time.Microsecond}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v", got)
	}
}

// ---- input ----

func ev(typ, code uint16, val int32) []byte {
	b := make([]byte, eventSize)
	off := 2 * strconv.IntSize / 8
	binary.LittleEndian.PutUint16(b[off:], typ)
	binary.LittleEndian.PutUint16(b[off+2:], code)
	binary.LittleEndian.PutUint32(b[off+4:], uint32(val))
	return b
}

func events(es ...[]byte) []byte { return bytes.Join(es, nil) }

// trickle hands out a few bytes per Read, splitting events across reads.
type trickle struct{ b []byte }

func (t *trickle) Read(p []byte) (int, error) {
	if len(t.b) == 0 {
		return 0, errors.New("done")
	}
	n := 5
	if n > len(t.b) {
		n = len(t.b)
	}
	n = copy(p[:n], t.b)
	t.b = t.b[n:]
	return n, nil
}

func used(t *testing.T, f eventFeeder, data []byte) bool {
	t.Helper()
	start := time.Now().Add(-time.Hour)
	a := newActivity(start)
	feedEvents(&trickle{data}, f, a, "the pen was used", func() time.Time { return start.Add(30 * time.Minute) })
	return !a.last.Equal(start)
}

func TestPenRestingOnTheEdgeIsIdle(t *testing.T) {
	var es [][]byte
	es = append(es, ev(evKey, 320, 1)) // BTN_TOOL_PEN: in range
	for i := 0; i < 500; i++ {         // jitter around one spot, as on the magnetic edge
		es = append(es, ev(evAbs, absX, 20000+int32(i%7)*10), ev(evAbs, absY, 300+int32(i%5)*12), ev(0, 0, 0))
	}
	es = append(es, ev(evKey, 320, 0), ev(evKey, 320, 1)) // out of range and back
	if used(t, &penParser{}, events(es...)) {
		t.Fatal("a pen resting in one place counted as use")
	}
}

func TestPenUse(t *testing.T) {
	moved := events(ev(evAbs, absX, 5000), ev(evAbs, absY, 5000), ev(0, 0, 0), ev(evAbs, absX, 5150), ev(0, 0, 0))
	if !used(t, &penParser{}, moved) {
		t.Fatal("pen hovering 150 units across not counted")
	}
	if !used(t, &penParser{}, events(ev(evKey, btnTouch, 1))) {
		t.Fatal("pen tip down not counted")
	}
	if !used(t, &penParser{}, events(ev(evAbs, absPressure, 900))) {
		t.Fatal("pressure not counted")
	}
	if used(t, &penParser{}, events(ev(evAbs, absPressure, 0), ev(evKey, btnTouch, 0))) {
		t.Fatal("tip up alone counted")
	}
	// Small moves that add up are use too, once the total passes the slop.
	var es [][]byte
	es = append(es, ev(evAbs, absX, 1000), ev(evAbs, absY, 1000))
	for x := int32(1010); x <= 1200; x += 10 {
		es = append(es, ev(evAbs, absX, x))
	}
	if !used(t, &penParser{}, events(es...)) {
		t.Fatal("a slow stroke not counted")
	}
}

func TestTouchUse(t *testing.T) {
	if !used(t, touchParser{}, events(ev(evAbs, absMTTrackingID, 17))) {
		t.Fatal("new contact not counted")
	}
	if !used(t, touchParser{}, events(ev(evAbs, absMTPositionX, 800))) {
		t.Fatal("moving contact not counted")
	}
	if used(t, touchParser{}, events(ev(evAbs, absMTTrackingID, -1), ev(0, 0, 0), ev(4, 4, 1))) {
		t.Fatal("contact lifted / sync / misc counted as use")
	}
}

func TestActivityWindow(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	a := newActivity(t0)
	if err := a.busy(t0.Add(30*time.Second), idleFor); err == nil || !strings.Contains(err.Error(), "started watching 30 s ago") {
		t.Fatalf("just after start the agent cannot know: %v", err)
	}
	if err := a.busy(t0.Add(61*time.Second), idleFor); err != nil {
		t.Fatal(err)
	}
	a.mark("the pen was used", t0.Add(100*time.Second))
	if err := a.busy(t0.Add(120*time.Second), idleFor); err == nil || err.Error() != "busy: the pen was used 20 s ago; try again when the tablet has been left alone for 60 s" {
		t.Fatalf("got %v", err)
	}
	if err := a.busy(t0.Add(161*time.Second), idleFor); err != nil {
		t.Fatal(err)
	}
	a.setErr("pen", errors.New("permission denied"))
	if err := a.busy(t0.Add(time.Hour), idleFor); err == nil || !strings.Contains(err.Error(), "cannot watch the pen") {
		t.Fatalf("an unwatched pen must refuse: %v", err)
	}
	a.setErr("pen", nil)
	if err := a.busy(t0.Add(time.Hour), idleFor); err != nil {
		t.Fatal(err)
	}
}
