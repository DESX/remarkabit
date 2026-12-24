package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"time"
)

// latencyMain: "latency X Y N": put the pen down at screen X,Y and move it right
// in N steps of 24 px. After each step, time how long until the middle of the
// new piece of line is dark in xochitl's screen buffer (the app has drawn it;
// the e-ink panel's own refresh comes on top of this).
func latencyMain(f *os.File, ax, ay, ap absInfo, args []string) {
	num := func(i int) float64 { v, _ := strconv.ParseFloat(args[i], 64); return v }
	x0, y0, n := num(0), num(1), int(num(2))
	pid, start, _, err := fbRegion()
	if err != nil {
		panic(err)
	}
	mem, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		panic(err)
	}
	defer mem.Close()
	base := int64(start) + 2629640
	px := func(x, y int) bool {
		var b [4]byte
		mem.ReadAt(b[:], base+int64((y*1404+x)*4))
		return (int(b[0])+int(b[1])+int(b[2]))/3 < 110
	}
	to := func(x, y float64) (int32, int32) {
		return int32(float64(ax.Max) * (1 - y/1872)), int32(float64(ay.Max) * (x / 1404))
	}
	rx, ry := to(x0, y0)
	emit(f, evKey, btnToolPen, 1)
	emit(f, evAbs, absX, rx)
	emit(f, evAbs, absY, ry)
	syn(f)
	time.Sleep(30 * time.Millisecond)
	emit(f, evAbs, absPressure, ap.Max/2)
	emit(f, evKey, btnTouch, 1)
	syn(f)
	time.Sleep(100 * time.Millisecond)
	var ms []float64
	for k := 1; k <= n; k++ {
		x := x0 + float64(k)*24
		cx, cy := int(x-12), int(y0)
		rx, ry := to(x, y0)
		emit(f, evAbs, absX, rx)
		emit(f, evAbs, absY, ry)
		syn(f)
		t0 := time.Now()
		for !px(cx, cy) && time.Since(t0) < 500*time.Millisecond {
			time.Sleep(200 * time.Microsecond)
		}
		ms = append(ms, float64(time.Since(t0).Microseconds())/1000)
		time.Sleep(40 * time.Millisecond)
	}
	emit(f, evAbs, absPressure, 0)
	emit(f, evKey, btnTouch, 0)
	syn(f)
	time.Sleep(20 * time.Millisecond)
	emit(f, evKey, btnToolPen, 0)
	syn(f)
	sort.Float64s(ms)
	fmt.Printf("latency ms: min %.1f median %.1f p95 %.1f max %.1f (n=%d)\n",
		ms[0], ms[len(ms)/2], ms[len(ms)*95/100], ms[len(ms)-1], len(ms))
}
