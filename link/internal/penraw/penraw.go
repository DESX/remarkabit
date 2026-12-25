// Package penraw turns the pen digitizer's raw input events (/dev/input/event1
// on the reMarkable 2) into numbered pen samples. The digitizer only senses the
// pen, so no touch can end, delay or remove a sample here: touch is not an input.
package penraw

import (
	"encoding/binary"
	"sync"
)

const (
	evSyn, evKey, evAbs   = 0, 1, 3
	synReport, synDropped = 0, 3
	absX, absY            = 0, 1
	btnTouch              = 0x14a
	MaxX, MaxY            = 20967, 15725 // rM2 axis ranges; read EVIOCGABS on the device
)

// Sample is one pen report. X and Y are fractions of the portrait screen (0..1).
type Sample struct {
	Seq  uint64
	X, Y float64
	Down bool
}

// Decoder holds the pen's state between reads. EventSize is 16 on the tablet
// (armv7) and 24 on 64-bit machines.
type Decoder struct {
	EventSize    int
	x, y         int32
	haveX, haveY bool
	down         bool
	dropped      bool
	rest         []byte
}

// Feed decodes b (any split of the event stream) and calls emit once per report.
func (d *Decoder) Feed(b []byte, emit func(x, y float64, down bool)) {
	d.rest = append(d.rest, b...)
	n := d.EventSize
	for len(d.rest) >= n {
		e := d.rest[n-8 : n]
		typ, code := binary.LittleEndian.Uint16(e), binary.LittleEndian.Uint16(e[2:])
		val := int32(binary.LittleEndian.Uint32(e[4:]))
		d.rest = d.rest[n:]
		switch {
		case typ == evSyn && code == synDropped:
			// The kernel's buffer overflowed: ignore up to the next report. The
			// stroke goes on; the caller should re-read BTN_TOUCH (EVIOCGKEY).
			d.dropped = true
		case typ == evSyn && code == synReport:
			if d.dropped {
				d.dropped = false
			} else if d.haveX && d.haveY {
				// Digitizer X runs up the screen, Y across it.
				emit(float64(d.y)/MaxY, 1-float64(d.x)/MaxX, d.down)
			}
		case d.dropped:
		case typ == evAbs && code == absX:
			d.x, d.haveX = val, true
		case typ == evAbs && code == absY:
			d.y, d.haveY = val, true
		case typ == evKey && code == btnTouch:
			d.down = val != 0
		}
	}
}

// Ring keeps the last samples under sequence numbers, so a slow reader asks for
// what it has not seen and either gets all of it or is told some is gone.
type Ring struct {
	mu   sync.Mutex
	buf  []Sample
	next uint64 // the next sample's Seq; the first is 1
	wake chan struct{}
}

func NewRing(size int) *Ring {
	return &Ring{buf: make([]Sample, size), next: 1, wake: make(chan struct{})}
}

func (r *Ring) Add(x, y float64, down bool) {
	r.mu.Lock()
	r.buf[r.next%uint64(len(r.buf))] = Sample{r.next, x, y, down}
	r.next++
	close(r.wake)
	r.wake = make(chan struct{})
	r.mu.Unlock()
}

// After returns every sample newer than seq, whether older ones were already
// overwritten, and a channel that closes when the next sample arrives.
func (r *Ring) After(seq uint64) (s []Sample, lost bool, wake <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	first := seq + 1
	if n := uint64(len(r.buf)); r.next > n && first < r.next-n {
		first, lost = r.next-n, true
	}
	for q := first; q < r.next; q++ {
		s = append(s, r.buf[q%uint64(len(r.buf))])
	}
	return s, lost, r.wake
}
