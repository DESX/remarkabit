package penraw

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func ev(typ, code uint16, val int32) []byte { // struct input_event on armv7
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b[8:], typ)
	binary.LittleEndian.PutUint16(b[10:], code)
	binary.LittleEndian.PutUint32(b[12:], uint32(val))
	return b
}
func cat(b ...[]byte) []byte { return bytes.Join(b, nil) }

// stroke: hover in, tip down, n reports, tip up, out of range.
func stroke(x, y int32, n int) []byte {
	b := cat(ev(1, 0x140, 1), ev(3, 0, x), ev(3, 1, y), ev(0, 0, 0), ev(1, btnTouch, 1), ev(0, 0, 0))
	for i := 1; i <= n; i++ {
		b = append(b, cat(ev(3, 1, y+int32(i)*20), ev(3, 24, int32(1000+i%7)), ev(0, 0, 0))...)
	}
	return append(b, cat(ev(1, btnTouch, 0), ev(0, 0, 0), ev(1, 0x140, 0), ev(0, 0, 0))...)
}

// replay feeds raw in chunks of `chunk` bytes, through a Ring read only now and
// then (a busy UI), and returns the strokes as sample counts.
func replay(t *testing.T, raw []byte, chunk int) (strokes []int, samples int) {
	t.Helper()
	d, r := Decoder{EventSize: 16}, NewRing(4096)
	var seq uint64
	down := false
	read := func() {
		got, lost, _ := r.After(seq)
		if lost {
			t.Fatal("samples lost in the ring")
		}
		for _, s := range got {
			if s.Seq != seq+1 {
				t.Fatalf("sample %d after %d", s.Seq, seq)
			}
			seq = s.Seq
			if s.Down && !down {
				strokes = append(strokes, 0)
			}
			if s.Down {
				strokes[len(strokes)-1]++
				samples++
			}
			down = s.Down
		}
	}
	for i := 0; i < len(raw); i += chunk {
		d.Feed(raw[i:min(i+chunk, len(raw))], r.Add)
		if i/chunk%50 == 0 {
			read()
		}
	}
	read()
	return
}

func TestStrokesWhole(t *testing.T) {
	raw := cat(stroke(20000, 1000, 200), stroke(19000, 3000, 1), stroke(18000, 5000, 500))
	for _, chunk := range []int{16, 7, 1024, 1 << 20} { // split anywhere
		s, _ := replay(t, raw, chunk)
		if len(s) != 3 || s[0] != 201 || s[1] != 2 || s[2] != 501 {
			t.Fatalf("chunk %d: strokes %v", chunk, s)
		}
	}
}

func TestOverflowDoesNotCutTheStroke(t *testing.T) {
	raw := cat(ev(3, 0, 1), ev(3, 1, 1), ev(1, btnTouch, 1), ev(0, 0, 0),
		ev(0, synDropped, 0), ev(3, 1, 9), ev(0, 0, 0),
		ev(3, 1, 30), ev(0, 0, 0), ev(1, btnTouch, 0), ev(0, 0, 0))
	if s, _ := replay(t, raw, 16); len(s) != 1 || s[0] != 2 {
		t.Fatalf("strokes %v", s)
	}
}

func TestRingSaysWhenItOverran(t *testing.T) {
	r := NewRing(4)
	for i := 0; i < 6; i++ {
		r.Add(0, 0, true)
	}
	if s, lost, _ := r.After(0); !lost || len(s) != 4 || s[0].Seq != 3 {
		t.Fatal(s, lost)
	}
	if s, lost, _ := r.After(2); lost || len(s) != 4 {
		t.Fatal(s, lost)
	}
}

// Real writing with a palm on the glass, recorded on the tablet (docs/palm-breaks-writing.md):
// testdata/*.pen.ev is event1. Strokes must equal the tip-down edges in the raw
// file, and samples the reports sent while down.
func TestRecorded(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.pen.ev")
	if len(files) == 0 {
		t.Skip("no recording yet")
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		edges, reports, down, xy := 0, 0, false, 0
		for i := 0; i+16 <= len(raw); i += 16 {
			typ, code := binary.LittleEndian.Uint16(raw[i+8:]), binary.LittleEndian.Uint16(raw[i+10:])
			val := int32(binary.LittleEndian.Uint32(raw[i+12:]))
			switch {
			case typ == evSyn && code == synDropped:
				t.Fatalf("%s: the recording itself overflowed", f)
			case typ == evAbs && code <= 1:
				xy |= 1 << code
			case typ == evKey && code == btnTouch:
				if val != 0 && !down {
					edges++
				}
				down = val != 0
			case typ == evSyn && code == synReport && down && xy == 3:
				reports++
			}
		}
		s, n := replay(t, raw, 512)
		if len(s) != edges || n != reports {
			t.Fatalf("%s: %d strokes, %d samples; the pen made %d, %d", f, len(s), n, edges, reports)
		}
	}
}
