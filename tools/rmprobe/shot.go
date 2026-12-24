package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// fbRegion finds xochitl's screen buffer: the anonymous mapping that follows
// its /dev/fb0 mapping (the rM2 renders in software into that memory).
func fbRegion() (pid int, start, end uint64, err error) {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		n, e2 := strconv.Atoi(e.Name())
		if e2 != nil {
			continue
		}
		comm, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", n))
		if strings.TrimSpace(string(comm)) == "xochitl" {
			pid = n
		}
	}
	if pid == 0 {
		return 0, 0, 0, fmt.Errorf("xochitl not running")
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	after := false
	for sc.Scan() {
		line := sc.Text()
		if after {
			var a, b uint64
			fmt.Sscanf(strings.Fields(line)[0], "%x-%x", &a, &b)
			return pid, a, b, nil
		}
		if strings.HasSuffix(line, "/dev/fb0") {
			after = true
		}
	}
	return 0, 0, 0, fmt.Errorf("no /dev/fb0 mapping in xochitl")
}

const frameBytes = 1404 * 1872 * 4

type mapping struct {
	a, b       uint64
	perm, name string
}

func xochitlMaps() (int, []mapping, error) {
	pid, _, _, err := fbRegion()
	if err != nil {
		return 0, nil, err
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	var ms []mapping
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 5 {
			continue
		}
		var m mapping
		fmt.Sscanf(fs[0], "%x-%x", &m.a, &m.b)
		m.perm = fs[1]
		if len(fs) > 5 {
			m.name = fs[5]
		}
		ms = append(ms, m)
	}
	return pid, ms, nil
}

// looksLikeScreen: xochitl's screen buffer is opaque grey (BGRA with B = G = R,
// A = 0xff); check a spread of pixels.
func looksLikeScreen(mem *os.File, addr uint64) bool {
	var px [4]byte
	good := 0
	const n = 600
	for k := 0; k < n; k++ {
		off := uint64(k) * (frameBytes / 4 / n) * 4
		if _, err := mem.ReadAt(px[:], int64(addr+off)); err != nil {
			return false
		}
		if px[3] == 0xff && px[0] == px[1] && px[1] == px[2] {
			good++
		}
	}
	return good >= n*97/100
}

// screenAddr finds the screen buffer in xochitl's memory. Usually it is at a
// fixed offset in the mapping after /dev/fb0 (reSnap's layout); after some
// restarts that mapping is small and the buffer is a mapping of its own.
func screenAddr() (int, uint64, error) {
	pid, ms, err := xochitlMaps()
	if err != nil {
		return 0, 0, err
	}
	mem, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		return 0, 0, err
	}
	defer mem.Close()
	var cands []uint64
	for i, m := range ms {
		if m.name == "/dev/fb0" && i+1 < len(ms) && ms[i+1].b-ms[i+1].a >= 2629640+frameBytes {
			cands = append(cands, ms[i+1].a+2629640)
		}
	}
	for _, m := range ms {
		if m.name == "" && strings.HasPrefix(m.perm, "rw") && m.b-m.a >= frameBytes && m.b-m.a <= frameBytes+(1<<20) {
			cands = append(cands, m.a, m.b-frameBytes)
		}
	}
	for _, c := range cands {
		if looksLikeScreen(mem, c) {
			return pid, c, nil
		}
	}
	return 0, 0, fmt.Errorf("screen buffer not found (%d candidates)", len(cands))
}

// shot writes the screen (BGRA 1404x1872) to stdout; with offset/length, that
// part of the mapping after /dev/fb0 instead (for exploring).
func shot(offset, length uint64) error {
	if offset == 0 && length == 0 {
		pid, addr, err := screenAddr()
		if err != nil {
			return err
		}
		m, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
		if err != nil {
			return err
		}
		defer m.Close()
		buf := make([]byte, frameBytes)
		if _, err := m.ReadAt(buf, int64(addr)); err != nil {
			return err
		}
		_, err = os.Stdout.Write(buf)
		return err
	}
	pid, start, end, err := fbRegion()
	if err != nil {
		return err
	}
	if length == 0 || start+offset+length > end {
		length = end - start - offset
	}
	m, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		return err
	}
	defer m.Close()
	buf := make([]byte, length)
	if _, err := m.ReadAt(buf, int64(start+offset)); err != nil {
		return err
	}
	_, err = os.Stdout.Write(buf)
	return err
}
