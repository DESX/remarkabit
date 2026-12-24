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

// shot writes `length` bytes of the screen buffer from `offset` to stdout.
func shot(offset, length uint64) error {
	pid, start, end, err := fbRegion()
	if err != nil {
		return err
	}
	if offset == 0 && length == 0 {
		// OS 3.24+: BGRA 1404x1872 portrait at this offset (reSnap / goMarkableStream).
		offset, length = 2629640, 1404*1872*4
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
