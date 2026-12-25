package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"time"
)

// watchMain: "watch SECONDS": passive. Reads the real pen (event1, read only,
// nothing injected) and, for pen samples while the tip is down, times how long
// until the pixel under the nib is dark in xochitl's screen buffer: kernel
// event time to ink drawn. Works the same in a notebook (xochitl's own ink)
// and in an app. Samples where the pixel was dark already are skipped; one is
// timed at a time (the others are counted, not timed). The e-ink panel's own
// refresh comes on top.
func watchMain(args []string) {
	secs := 60.0
	if len(args) > 0 {
		fmt.Sscan(args[0], &secs)
	}
	f, err := os.Open("/dev/input/event1")
	if err != nil {
		panic(err)
	}
	ax, ay := absRange(f, absX), absRange(f, absY)
	pid, base, err := screenAddr()
	if err != nil {
		panic(err)
	}
	mem, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		panic(err)
	}
	defer mem.Close()
	dark := func(x, y int) bool { // the nib's pixel or one next to it
		for dy := -1; dy <= 1; dy++ {
			var b [12]byte
			yy, xx := y+dy, x-1
			if yy < 0 || yy >= 1872 || xx < 0 || xx+2 >= 1404 {
				continue
			}
			mem.ReadAt(b[:], int64(base)+int64((yy*1404+xx)*4))
			for k := 0; k < 3; k++ {
				if (int(b[4*k])+int(b[4*k+1])+int(b[4*k+2]))/3 < 110 {
					return true
				}
			}
		}
		return false
	}
	type sample struct {
		t    time.Time
		x, y int
	}
	samples := make(chan sample, 1)
	go func() {
		var buf [16]byte
		var rx, ry int32
		tip := false
		for {
			if _, err := f.Read(buf[:]); err != nil {
				close(samples)
				return
			}
			sec := int64(binary.LittleEndian.Uint32(buf[0:]))
			usec := int64(binary.LittleEndian.Uint32(buf[4:]))
			typ, code := binary.LittleEndian.Uint16(buf[8:]), binary.LittleEndian.Uint16(buf[10:])
			val := int32(binary.LittleEndian.Uint32(buf[12:]))
			switch {
			case typ == evKey && code == btnTouch:
				tip = val != 0
			case typ == evAbs && code == absX:
				rx = val
			case typ == evAbs && code == absY:
				ry = val
			case typ == 0 && code == 0 && tip:
				s := sample{time.Unix(sec, usec*1000),
					int(float64(ry) * 1404 / float64(ay.Max)), int((1 - float64(rx)/float64(ax.Max)) * 1872)}
				select {
				case samples <- s:
				default: // busy timing one
				}
			}
		}
	}()
	end := time.Now().Add(time.Duration(secs * float64(time.Second)))
	var ms []float64
	skipped, lost := 0, 0
	for time.Now().Before(end) {
		var s sample
		select {
		case s = <-samples:
		case <-time.After(200 * time.Millisecond):
			continue
		}
		if dark(s.x, s.y) && time.Since(s.t) < 2*time.Millisecond {
			skipped++ // already ink there (or already drawn: too quick to tell)
			continue
		}
		for !dark(s.x, s.y) && time.Since(s.t) < 400*time.Millisecond {
			time.Sleep(time.Millisecond)
		}
		if !dark(s.x, s.y) {
			lost++ // not inked where the nib was (not a drawing area, or an eraser)
			continue
		}
		ms = append(ms, float64(time.Since(s.t).Microseconds())/1000)
		time.Sleep(200 * time.Millisecond) // a few samples a second: little load of its own
	}
	sort.Float64s(ms)
	if len(ms) == 0 {
		fmt.Printf("pen to ink: no samples timed (%d already dark, %d never inked)\n", skipped, lost)
		return
	}
	q := func(p float64) float64 { return ms[int(p*float64(len(ms)-1))] }
	fmt.Printf("pen to ink (kernel event to dark pixel in xochitl's buffer), ms: min %.1f median %.1f p90 %.1f p95 %.1f max %.1f (n=%d; %d already dark, %d never inked)\n",
		ms[0], q(0.5), q(0.9), q(0.95), ms[len(ms)-1], len(ms), skipped, lost)
}
