package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

const (
	absMtSlot, absMtTouchMajor, absMtPosX, absMtPosY, absMtTrackingID, absMtPressure = 0x2f, 0x30, 0x35, 0x36, 0x39, 0x3a
)

var trackingID int32 = 9000

// touchMain: "touch info" prints axis ranges; "touch tap X Y" taps at screen
// pixels; "touch swipe X0 Y0 X1 Y1" drags. Screen pixels are portrait 1404x1872.
func touchMain(args []string) {
	f, err := os.OpenFile("/dev/input/event2", os.O_RDWR, 0)
	if err != nil {
		panic(err)
	}
	rx, ry := absRange(f, absMtPosX), absRange(f, absMtPosY)
	if len(args) == 0 || args[0] == "info" {
		fmt.Printf("mt x %+v\nmt y %+v\n", rx, ry)
		return
	}
	num := func(i int) float64 { v, _ := strconv.ParseFloat(args[i], 64); return v }
	// Mapping, set by calibration (see README): screen (x,y) -> touch (tx,ty).
	m := func(x, y float64) (int32, int32) {
		tx := float64(rx.Max) * x / 1404
		ty := float64(ry.Max) * (1 - y/1872)
		if os.Getenv("RMPROBE_TOUCH_RAW") != "" {
			return int32(x), int32(y)
		}
		return int32(tx), int32(ty)
	}
	trackingID++
	down := func(x, y float64) {
		tx, ty := m(x, y)
		emit(f, evAbs, absMtSlot, 0)
		emit(f, evAbs, absMtTrackingID, trackingID)
		emit(f, evAbs, absMtPosX, tx)
		emit(f, evAbs, absMtPosY, ty)
		emit(f, evAbs, absMtPressure, 80)
		emit(f, evAbs, absMtTouchMajor, 8)
		syn(f)
	}
	movep := func(x, y float64) {
		tx, ty := m(x, y)
		emit(f, evAbs, absMtSlot, 0)
		emit(f, evAbs, absMtPosX, tx)
		emit(f, evAbs, absMtPosY, ty)
		syn(f)
	}
	up := func() {
		emit(f, evAbs, absMtSlot, 0)
		emit(f, evAbs, absMtTrackingID, -1)
		syn(f)
	}
	switch args[0] {
	case "tap":
		down(num(1), num(2))
		time.Sleep(80 * time.Millisecond)
		up()
	case "palm": // palm X Y MS [N]: N contacts (default 1) held near X,Y for MS ms, wobbling a little
		x0, y0, ms := num(1), num(2), num(3)
		n := 1
		if len(args) > 4 {
			n = int(num(4))
		}
		offs := [][2]float64{{0, 0}, {70, 25}, {130, 70}, {40, 110}, {160, 140}}
		for c := 0; c < n && c < len(offs); c++ {
			emit(f, evAbs, absMtSlot, int32(c))
			emit(f, evAbs, absMtTrackingID, trackingID+int32(c))
			tx, ty := m(x0+offs[c][0], y0+offs[c][1])
			emit(f, evAbs, absMtPosX, tx)
			emit(f, evAbs, absMtPosY, ty)
			emit(f, evAbs, absMtPressure, 80)
			emit(f, evAbs, absMtTouchMajor, 20)
		}
		syn(f)
		end := time.Now().Add(time.Duration(ms) * time.Millisecond)
		for k := 0; time.Now().Before(end); k++ {
			time.Sleep(20 * time.Millisecond)
			for c := 0; c < n && c < len(offs); c++ {
				emit(f, evAbs, absMtSlot, int32(c))
				tx, ty := m(x0+offs[c][0]+float64((k+c)%5)*4, y0+offs[c][1]+float64((k+2*c)%3)*4)
				emit(f, evAbs, absMtPosX, tx)
				emit(f, evAbs, absMtPosY, ty)
			}
			syn(f)
		}
		for c := 0; c < n && c < len(offs); c++ {
			emit(f, evAbs, absMtSlot, int32(c))
			emit(f, evAbs, absMtTrackingID, -1)
		}
		syn(f)
		trackingID += int32(n)
	case "swipe":
		x0, y0, x1, y1 := num(1), num(2), num(3), num(4)
		down(x0, y0)
		for k := 1; k <= 20; k++ {
			time.Sleep(15 * time.Millisecond)
			movep(x0+(x1-x0)*float64(k)/20, y0+(y1-y0)*float64(k)/20)
		}
		up()
	}
}
