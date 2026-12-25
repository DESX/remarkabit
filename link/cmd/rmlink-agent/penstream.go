package main

// The pen, read from the digitizer directly and streamed to the apps over a
// loopback WebSocket (/pen on the app API), plus a ring buffer of the raw pen
// and touch events for evidence (/inklog).
//
// Why: xochitl hands the pen to apps as mouse events, and a palm on the screen
// moves, presses and releases that same mouse. Qt then cancels or restarts the
// pen's stroke ("pen up (canceled)", "new press before the release", "grab
// lost while down" in the user's try on 2026-12-25), so text breaks although
// no pen sample is near the palm. The digitizer (event1) only ever reports the
// pen: a stroke drawn from it cannot be cut by a hand.
//
// Stream (text frames, one or more lines each):
//   h 2 <screen w> <screen h> <boot> <seq> <digitizer 0|1>    on connect
//   s <seq> <ms> <x> <y> <pressure> <flags>   one pen report (screen pixels,
//                                             portrait); flags 1 tip down,
//                                             2 in range, 4 eraser end
//   d <0|1>                                   the digitizer closed / opened
//   l                                         samples were lost before the next
//
// /pen?after=N&boot=B first replays the kept samples after N (the last ~8 s),
// if B is this agent's boot id, so an app that lost its connection carries on
// the same stroke with nothing missing.

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
)

const (
	screenW, screenH          = 1404, 1872
	evSyn                     = 0
	btnToolPen, btnToolRubber = 0x140, 0x141 // evKey, evAbs, btnTouch, absX, absY, absPressure: input.go
)

type rawEvent struct {
	Dev       uint8 // 1 pen, 2 touch
	Sec       int64
	Usec      int32
	Typ, Code uint16
	Val       int32
}

func (e rawEvent) ms() int64 { return e.Sec*1000 + int64(e.Usec)/1000 }

// ring keeps the newest events.
type ring struct {
	mu  sync.Mutex
	buf []rawEvent
	n   int // events added in all
}

func newRing(size int) *ring { return &ring{buf: make([]rawEvent, size)} }

func (r *ring) add(e rawEvent) {
	r.mu.Lock()
	r.buf[r.n%len(r.buf)] = e
	r.n++
	r.mu.Unlock()
}

// since returns the kept events at or after ms, oldest first.
func (r *ring) since(ms int64) []rawEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := min(r.n, len(r.buf))
	out := make([]rawEvent, 0, k)
	for i := r.n - k; i < r.n; i++ {
		if e := r.buf[i%len(r.buf)]; e.ms() >= ms {
			out = append(out, e)
		}
	}
	return out
}

var inkRing = newRing(300000)

// penDecoder turns digitizer events into samples, one per SYN_REPORT.
type penDecoder struct {
	maxX, maxY          float64
	x, y, p             int32
	tip, pen, rubber    bool
	sawTouchKey         bool
	lastX, lastY, lastP int32
	lastFlags           int
	started             bool
	// After SYN_DROPPED the kernel has thrown events away: ignore the rest
	// up to the next SYN_REPORT, then read the real state from the device
	// (resync), so a lost tip-up cannot leave a stroke drawing in the air.
	dropped bool
	resync  func(d *penDecoder)
}

const synDropped = 3

func newPenDecoder(maxX, maxY int32) *penDecoder {
	if maxX <= 0 {
		maxX = 20966
	}
	if maxY <= 0 {
		maxY = 15725
	}
	return &penDecoder{maxX: float64(maxX), maxY: float64(maxY)}
}

type penSample struct {
	T     int64
	X, Y  float64
	P     int32
	Flags int
}

func (s penSample) line() string {
	return fmt.Sprintf("s %d %.1f %.1f %d %d", s.T, s.X, s.Y, s.P, s.Flags)
}

// feed takes one event; at a report's end it returns the sample if anything changed.
func (d *penDecoder) feed(e rawEvent) (penSample, bool) {
	if d.dropped && e.Typ != evSyn {
		return penSample{}, false
	}
	switch e.Typ {
	case evKey:
		switch e.Code {
		case btnTouch:
			d.tip, d.sawTouchKey = e.Val != 0, true
		case btnToolPen:
			d.pen = e.Val != 0
		case btnToolRubber:
			d.rubber = e.Val != 0
		}
	case evAbs:
		switch e.Code {
		case absX:
			d.x = e.Val
		case absY:
			d.y = e.Val
		case absPressure:
			d.p = e.Val
		}
	case evSyn:
		if e.Code == synDropped {
			d.dropped = true
			return penSample{}, false
		}
		if e.Code != 0 {
			return penSample{}, false
		}
		if d.dropped {
			d.dropped = false
			if d.resync != nil {
				d.resync(d)
			}
		}
		tip := d.tip || !d.sawTouchKey && d.p > 0
		flags := 0
		if tip {
			flags |= 1
		}
		if d.pen || d.rubber || tip {
			flags |= 2
		}
		if d.rubber {
			flags |= 4
		}
		if d.started && d.x == d.lastX && d.y == d.lastY && d.p == d.lastP && flags == d.lastFlags {
			return penSample{}, false
		}
		d.started, d.lastX, d.lastY, d.lastP, d.lastFlags = true, d.x, d.y, d.p, flags
		// rM2: the digitizer's X runs along the screen's height (bottom to top), Y along its width.
		return penSample{
			T:     e.ms(),
			X:     float64(d.y) * screenW / d.maxY,
			Y:     (1 - float64(d.x)/d.maxX) * screenH,
			P:     d.p,
			Flags: flags,
		}, true
	}
	return penSample{}, false
}

// absMax reads an axis's maximum (EVIOCGABS); 0 if unknown.
func absMax(f *os.File, axis uint) int32 {
	var info [6]int32
	req := uintptr(2<<30) | unsafe.Sizeof(info)<<16 | uintptr('E')<<8 | uintptr(0x40+axis)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&info[0]))); errno != 0 {
		return 0
	}
	return info[2]
}

// absValue is an axis's current value (EVIOCGABS), ok false on error.
func absValue(f *os.File, axis uint) (int32, bool) {
	var info [6]int32
	req := uintptr(2<<30) | unsafe.Sizeof(info)<<16 | uintptr('E')<<8 | uintptr(0x40+axis)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&info[0]))); errno != 0 {
		return 0, false
	}
	return info[0], true
}

// keysDown reads which keys are down (EVIOCGKEY).
func keysDown(f *os.File) ([96]byte, bool) {
	var bits [96]byte
	req := uintptr(2<<30) | uintptr(len(bits))<<16 | uintptr('E')<<8 | 0x18
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&bits[0]))); errno != 0 {
		return bits, false
	}
	return bits, true
}

func resyncFrom(f *os.File, why string) func(d *penDecoder) {
	return func(d *penDecoder) {
		if bits, ok := keysDown(f); ok {
			on := func(k int) bool { return bits[k/8]&(1<<(k%8)) != 0 }
			d.tip, d.pen, d.rubber = on(btnTouch), on(btnToolPen), on(btnToolRubber)
		} else {
			d.tip = false // when in doubt, the tip is up: never ink the air
		}
		if v, ok := absValue(f, absX); ok {
			d.x = v
		}
		if v, ok := absValue(f, absY); ok {
			d.y = v
		}
		if v, ok := absValue(f, absPressure); ok {
			d.p = v
		}
		log.Printf("ink: %s; read the pen's state (tip %v)", why, d.tip)
	}
}

// penHub numbers every sample, keeps the newest, and hands each to every
// connected app.
type penHub struct {
	mu      sync.Mutex
	clients map[chan string]bool
	seq     int64
	recent  []string // "s <seq> ..." lines, oldest first
	first   int64    // seq of recent[0]
	device  bool
	boot    string
}

const penKeep = 4096 // ~8 s of writing at 500 reports a second

var pens = newPenHub()

func newPenHub() *penHub {
	return &penHub{clients: map[chan string]bool{}, boot: strconv.FormatInt(time.Now().UnixNano()&0xffffffffff, 36), first: 1}
}

// attach adds a client; it returns the hello line and the kept samples after
// `after` (if boot is this hub's), so nothing between is lost or doubled.
func (h *penHub) attach(after int64, boot string) (chan string, string, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := make(chan string, 8192)
	h.clients[c] = true
	dev := 0
	if h.device {
		dev = 1
	}
	hello := fmt.Sprintf("h 2 %d %d %s %d %d", screenW, screenH, h.boot, h.seq, dev)
	var replay []string
	if boot == h.boot && after < h.seq {
		if after+1 < h.first {
			replay = append(replay, "l")
			after = h.first - 1
		}
		replay = append(replay, h.recent[after+1-h.first:]...)
	}
	return c, hello, replay
}

func (h *penHub) remove(c chan string) {
	h.mu.Lock()
	if h.clients[c] {
		delete(h.clients, c)
		close(c)
	}
	h.mu.Unlock()
}

func (h *penHub) fanout(line string) {
	for c := range h.clients {
		select {
		case c <- line:
		default:
			// Far behind (8192 lines, ~16 s of writing): cut it off rather than
			// lose samples silently; the app reconnects and replays.
			log.Printf("pen stream: a client is too slow; closing it")
			delete(h.clients, c)
			close(c)
		}
	}
}

func (h *penHub) send(s penSample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	line := "s " + strconv.FormatInt(h.seq, 10) + " " + s.line()[2:]
	h.recent = append(h.recent, line)
	if len(h.recent) > penKeep {
		n := len(h.recent) - penKeep
		h.recent = append(h.recent[:0:0], h.recent[n:]...)
		h.first += int64(n)
	}
	h.fanout(line)
}

func (h *penHub) setDevice(up bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.device == up {
		return
	}
	h.device = up
	if up {
		h.fanout("d 1")
	} else {
		h.fanout("d 0")
	}
}

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // loopback listener only

// servePen is /pen: the pen stream.
func servePen(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	c, hello, replay := pens.attach(after, r.URL.Query().Get("boot"))
	defer pens.remove(c)
	go func() { // the app closing is seen as a read error
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				pens.remove(c)
				return
			}
		}
	}()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(strings.Join(append([]string{hello}, replay...), "\n"))); err != nil {
		return
	}
	for line := range c {
		// Whatever is queued goes in the same frame.
		var b strings.Builder
		b.WriteString(line)
	drain:
		for b.Len() < 32<<10 {
			select {
			case l, ok := <-c:
				if !ok {
					break drain
				}
				b.WriteByte('\n')
				b.WriteString(l)
			default:
				break drain
			}
		}
		if err := conn.WriteMessage(websocket.TextMessage, []byte(b.String())); err != nil {
			return
		}
	}
}

// readRaw follows a device for as long as the agent runs, handing each event
// to f. It reopens the device soon after an error (100 ms, backing off to 2 s).
func readRaw(path string, dev uint8, opened func(*os.File), closed func(), f func(rawEvent)) {
	var lastErr string
	wait := 100 * time.Millisecond
	for {
		file, err := os.Open(path)
		if err == nil {
			t0 := time.Now()
			if opened != nil {
				opened(file)
			}
			err = decodeRaw(file, dev, f)
			file.Close()
			if closed != nil {
				closed()
			}
			if time.Since(t0) > 5*time.Second {
				wait = 100 * time.Millisecond
			}
		}
		if err != nil && err.Error() != lastErr {
			log.Printf("ink: %s: %v", path, err)
			lastErr = err.Error()
		}
		time.Sleep(wait)
		wait = min(2*wait, 2*time.Second)
	}
}

func decodeRaw(r io.Reader, dev uint8, f func(rawEvent)) error {
	buf := make([]byte, eventSize*64)
	ws := strconv.IntSize / 8 // timeval fields are longs
	have := 0
	for {
		n, err := r.Read(buf[have:])
		have += n
		i := 0
		for ; i+eventSize <= have; i += eventSize {
			e := buf[i:]
			le := func(o, n int) int64 {
				var v uint64
				for k := n - 1; k >= 0; k-- {
					v = v<<8 | uint64(e[o+k])
				}
				return int64(v)
			}
			off := 2 * ws
			f(rawEvent{
				Dev:  dev,
				Sec:  le(0, ws),
				Usec: int32(le(ws, ws)),
				Typ:  uint16(le(off, 2)),
				Code: uint16(le(off+2, 2)),
				Val:  int32(uint32(le(off+4, 4))),
			})
		}
		have = copy(buf, buf[i:have])
		if err != nil {
			return err
		}
	}
}

// startInk follows the pen (stream and ring) and the touchscreen (ring only:
// touch never reaches a stroke).
func startInk(penPath, touchPath string) {
	if penPath != "" {
		var dec *penDecoder
		go readRaw(penPath, 1, func(f *os.File) {
			dec = newPenDecoder(absMax(f, absX), absMax(f, absY))
			// The pen may already be down: start from its real state, not zeros.
			resyncFrom(f, "the digitizer opened")(dec)
			dec.resync = resyncFrom(f, "pen events dropped by the kernel")
			pens.setDevice(true)
		}, func() { pens.setDevice(false) }, func(e rawEvent) {
			inkRing.add(e)
			if s, ok := dec.feed(e); ok {
				pens.send(s)
			}
		})
	}
	if touchPath != "" {
		go readRaw(touchPath, 2, nil, nil, inkRing.add)
	}
}

// serveInkLog is /inklog?sec=N: writes the last N seconds (default 300) of raw
// pen and touch events, the pen samples and strokes made from them, and the
// apps' own log lines, to a file under ~/.local/state/remarkabit/inklog/.
func serveInkLog(w http.ResponseWriter, r *http.Request) {
	sec, _ := strconv.Atoi(r.URL.Query().Get("sec"))
	if sec <= 0 || sec > 3600 {
		sec = 300
	}
	note := r.URL.Query().Get("note")
	now := time.Now()
	from := now.Add(-time.Duration(sec) * time.Second)
	evs := inkRing.since(from.UnixMilli())
	dir := "/home/root/.local/state/remarkabit/inklog"
	if d := os.Getenv("RMLINK_INKLOG_DIR"); d != "" {
		dir = d
	}
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, now.UTC().Format("20060102-150405")+".txt")
	f, err := os.Create(path)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(500)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "# remarkabit ink log %s, last %d s, note %q\n", now.UTC().Format(time.RFC3339), sec, note)
	fmt.Fprintf(f, "# dev 1 = pen (event1), 2 = touch (event2); time = kernel ms (UTC epoch)\n")
	dec := newPenDecoder(0, 0)
	strokes, samples, inStroke, strokeN := 0, 0, false, 0
	for _, e := range evs {
		fmt.Fprintf(f, "e %d %d %d %d %d\n", e.Dev, e.ms(), e.Typ, e.Code, e.Val)
		if e.Dev != 1 {
			continue
		}
		if s, ok := dec.feed(e); ok {
			samples++
			fmt.Fprintln(f, s.line())
			tip := s.Flags&1 != 0
			if tip {
				strokeN++
			}
			if tip && !inStroke {
				strokes++
				inStroke, strokeN = true, 1
				fmt.Fprintf(f, "# stroke %d down at %.0f,%.0f\n", strokes, s.X, s.Y)
			} else if !tip && inStroke {
				inStroke = false
				fmt.Fprintf(f, "# stroke %d up: %d samples\n", strokes, strokeN)
			}
		}
	}
	// The apps' own lines (pen chat, Diagram, maze) for the same time.
	out, _ := exec.Command("journalctl", "-u", "xochitl", "--no-pager", "-o", "short-precise",
		"--since", "@"+strconv.FormatInt(from.Unix(), 10)).Output()
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, "[remarkabit]") {
			fmt.Fprintln(f, "j "+l)
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "file": path, "events": len(evs), "pen samples": samples, "strokes": strokes})
}
