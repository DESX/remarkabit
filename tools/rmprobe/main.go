// rmprobe: debugging aid for the reMarkable 2: writes synthetic Wacom pen events into the
// reMarkable 2 digitizer (/dev/input/event1), so app input can be tested
// over SSH without a person holding the pen.
//
//	rmprobe info                       print the axis ranges
//	rmprobe raw X Y X Y ...            stroke through digitizer coordinates
//	rmprobe screen X Y X Y ...         stroke through screen pixels (1404x1872, portrait)
package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

const (
	evSyn, evKey, evAbs                  = 0, 1, 3
	absX, absY, absPressure, absDistance = 0x00, 0x01, 0x18, 0x19
	btnToolPen, btnTouch                 = 0x140, 0x14a
)

type absInfo struct{ Value, Min, Max, Fuzz, Flat, Res int32 }

func absRange(f *os.File, axis uintptr) absInfo {
	var a absInfo
	req := uintptr(0x80000000 | (unsafe.Sizeof(a) << 16) | ('E' << 8) | (0x40 + axis))
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&a))); e != 0 {
		panic(e)
	}
	return a
}

func emit(f *os.File, typ, code uint16, val int32) {
	var b [16]byte // armv7 input_event: timeval{int32,int32}, u16, u16, s32
	now := time.Now()
	binary.LittleEndian.PutUint32(b[0:], uint32(now.Unix()))
	binary.LittleEndian.PutUint32(b[4:], uint32(now.Nanosecond()/1000))
	binary.LittleEndian.PutUint16(b[8:], typ)
	binary.LittleEndian.PutUint16(b[10:], code)
	binary.LittleEndian.PutUint32(b[12:], uint32(val))
	if _, err := f.Write(b[:]); err != nil {
		panic(err)
	}
}

func syn(f *os.File) { emit(f, evSyn, 0, 0) }

func main() {
	if len(os.Args) > 1 && os.Args[1] == "shot" {
		var off, n uint64
		if len(os.Args) > 2 {
			off, _ = strconv.ParseUint(os.Args[2], 0, 64)
		}
		if len(os.Args) > 3 {
			n, _ = strconv.ParseUint(os.Args[3], 0, 64)
		}
		if err := shot(off, n); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "watch" {
		watchMain(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "touch" {
		touchMain(os.Args[2:])
		return
	}
	f, err := os.OpenFile("/dev/input/event1", os.O_RDWR, 0)
	if err != nil {
		panic(err)
	}
	ax, ay, ap := absRange(f, absX), absRange(f, absY), absRange(f, absPressure)
	if len(os.Args) > 1 && os.Args[1] == "latency" {
		latencyMain(f, ax, ay, ap, os.Args[2:])
		return
	}
	if len(os.Args) < 2 || os.Args[1] == "info" {
		fmt.Printf("x %+v\ny %+v\npressure %+v\n", ax, ay, ap)
		return
	}
	hover := os.Args[1] == "hover" // pen in proximity, never touching
	if hover {
		os.Args[1] = "screen"
	}
	var pts [][2]int32
	for i := 2; i+1 < len(os.Args); i += 2 {
		x, _ := strconv.ParseFloat(os.Args[i], 64)
		y, _ := strconv.ParseFloat(os.Args[i+1], 64)
		if os.Args[1] == "screen" {
			// rM2: digitizer X runs along the screen's height (bottom to top), Y along its width.
			rx := float64(ax.Max) * (1 - y/1872)
			ry := float64(ay.Max) * (x / 1404)
			x, y = rx, ry
		}
		pts = append(pts, [2]int32{int32(x), int32(y)})
	}
	// Interpolate so moves arrive like a real pen (~ every 4 px, 200 Hz).
	press := ap.Max / 2
	emit(f, evKey, btnToolPen, 1)
	emit(f, evAbs, absX, pts[0][0])
	emit(f, evAbs, absY, pts[0][1])
	emit(f, evAbs, absDistance, 10)
	syn(f)
	time.Sleep(30 * time.Millisecond)
	if hover {
		for _, p := range pts {
			emit(f, evAbs, absX, p[0])
			emit(f, evAbs, absY, p[1])
			emit(f, evAbs, absDistance, 20)
			syn(f)
			time.Sleep(10 * time.Millisecond)
		}
		emit(f, evKey, btnToolPen, 0)
		syn(f)
		return
	}
	emit(f, evAbs, absPressure, press)
	emit(f, evAbs, absDistance, 0)
	emit(f, evKey, btnTouch, 1)
	syn(f)
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		dx, dy := float64(b[0]-a[0]), float64(b[1]-a[1])
		// RMPROBE_STEP: digitizer units per event (default 50, about 3 screen px); larger = faster writing
		step := 50.0
		if v, err := strconv.ParseFloat(os.Getenv("RMPROBE_STEP"), 64); err == nil && v > 0 {
			step = v
		}
		n := int((abs(dx)+abs(dy))/step) + 1
		for k := 1; k <= n; k++ {
			emit(f, evAbs, absX, a[0]+int32(dx*float64(k)/float64(n)))
			emit(f, evAbs, absY, a[1]+int32(dy*float64(k)/float64(n)))
			emit(f, evAbs, absPressure, press)
			syn(f)
			time.Sleep(5 * time.Millisecond)
		}
	}
	// RMPROBE_HOLD_MS: keep the nib down at the end, so a test can look at the screen mid-stroke.
	if ms, err := strconv.Atoi(os.Getenv("RMPROBE_HOLD_MS")); err == nil && ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	emit(f, evAbs, absPressure, 0)
	emit(f, evKey, btnTouch, 0)
	syn(f)
	time.Sleep(20 * time.Millisecond)
	emit(f, evKey, btnToolPen, 0)
	syn(f)
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
