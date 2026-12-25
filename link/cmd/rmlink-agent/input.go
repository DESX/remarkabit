package main

// Watching the pen and the touchscreen, so the agent never restarts xochitl
// while someone is writing. It only reads the evdev devices (no grab), so
// xochitl sees every event as before. What counts as use (from tools/rmdrive.py):
//   - pen (Wacom, event1): tip down (BTN_TOUCH or pressure), or a position more
//     than penSlop units from the last one counted. A pen resting on the magnetic
//     edge stays in range and keeps its interrupt busy, but its position stays
//     put, so it does not count; neither does coming into or leaving range.
//   - touchscreen (pt_mt, event2): a new contact or a contact moving. Its interrupt
//     ticks on its own every few seconds, but that produces no events.
// The kernel drops unchanged values, so a still contact sends nothing.

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"sync"
	"time"
)

const (
	evKey           = 1
	evAbs           = 3
	btnTouch        = 330
	absX            = 0
	absY            = 1
	absPressure     = 24
	absMTPositionX  = 53
	absMTPositionY  = 54
	absMTTrackingID = 57
	penSlop         = 100 // digitizer units, under 7 screen px
)

// eventSize is sizeof(struct input_event): a timeval of two C longs, then
// type, code (u16) and value (s32). 16 bytes on the tablet (armv7).
var eventSize = 2*strconv.IntSize/8 + 8

type eventFeeder interface {
	feed(typ, code uint16, val int32) bool // true: this event is use
}

type penParser struct {
	x, y, ax, ay           int32
	haveX, haveY, anchored bool
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func (p *penParser) feed(typ, code uint16, val int32) bool {
	switch {
	case typ == evKey && code == btnTouch:
		return val == 1
	case typ == evAbs && code == absPressure:
		return val > 0
	case typ == evAbs && (code == absX || code == absY):
		if code == absX {
			p.x, p.haveX = val, true
		} else {
			p.y, p.haveY = val, true
		}
		if !p.haveX || !p.haveY {
			return false
		}
		if !p.anchored {
			p.ax, p.ay, p.anchored = p.x, p.y, true
			return false
		}
		if abs32(p.x-p.ax) > penSlop || abs32(p.y-p.ay) > penSlop {
			p.ax, p.ay = p.x, p.y
			return true
		}
	}
	return false
}

type touchParser struct{}

func (touchParser) feed(typ, code uint16, val int32) bool {
	switch {
	case typ == evAbs && code == absMTTrackingID:
		return val >= 0
	case typ == evAbs && (code == absMTPositionX || code == absMTPositionY):
		return true
	case typ == evKey && code == btnTouch:
		return val == 1
	}
	return false
}

// activity remembers when the pen or touchscreen was last used.
type activity struct {
	mu   sync.Mutex
	last time.Time
	what string
	errs map[string]error
}

func newActivity(now time.Time) *activity {
	return &activity{last: now, what: "the agent started watching", errs: map[string]error{}}
}

func (a *activity) mark(what string, t time.Time) {
	a.mu.Lock()
	a.last, a.what = t, what
	a.mu.Unlock()
}

func (a *activity) setErr(dev string, err error) {
	a.mu.Lock()
	if err == nil {
		delete(a.errs, dev)
	} else {
		a.errs[dev] = err
	}
	a.mu.Unlock()
}

// busy returns an error if the pen or touchscreen was used within window of
// now, or if they cannot be watched.
func (a *activity) busy(now time.Time, window time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for dev, err := range a.errs {
		return fmt.Errorf("busy: cannot watch the %s (%v), so not restarting xochitl", dev, err)
	}
	if ago := now.Sub(a.last); ago < window {
		return fmt.Errorf("busy: %s %d s ago; try again when the tablet has been left alone for %d s",
			a.what, int(ago.Seconds()), int(window.Seconds()))
	}
	return nil
}

// feedEvents decodes input_events from r into f, marking a on use. It returns on read errors.
func feedEvents(r io.Reader, f eventFeeder, a *activity, what string, now func() time.Time) error {
	buf := make([]byte, eventSize*64)
	off := 2 * strconv.IntSize / 8
	have := 0
	for {
		n, err := r.Read(buf[have:])
		have += n
		i := 0
		for ; i+eventSize <= have; i += eventSize {
			e := buf[i:]
			typ := uint16(e[off]) | uint16(e[off+1])<<8
			code := uint16(e[off+2]) | uint16(e[off+3])<<8
			val := int32(uint32(e[off+4]) | uint32(e[off+5])<<8 | uint32(e[off+6])<<16 | uint32(e[off+7])<<24)
			if f.feed(typ, code, val) {
				a.mark(what, now())
			}
		}
		have = copy(buf, buf[i:have])
		if err != nil {
			return err
		}
	}
}

// watchInput follows one input device for as long as the agent runs. After
// any error it counts as just used, since nobody watched it meanwhile.
func watchInput(path, dev string, f eventFeeder, a *activity) {
	var lastErr string
	for {
		r, err := os.Open(path)
		if err == nil {
			a.setErr(dev, nil)
			a.mark("the "+dev+" watch started", time.Now())
			err = feedEvents(r, f, a, "the "+dev+" was used", time.Now)
			r.Close()
			if errors.Is(err, io.EOF) {
				err = errors.New("device closed")
			}
		}
		a.setErr(dev, err)
		if err.Error() != lastErr {
			log.Printf("input: %s (%s): %v", dev, path, err)
			lastErr = err.Error()
		}
		time.Sleep(10 * time.Second)
	}
}
