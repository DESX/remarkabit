package main

// The restart guard: every restart of xochitl the agent makes ("restart") first
// passes three checks, so no caller (rmctl over the link, scripts/deploy.sh,
// make restart) can reboot the tablet or interrupt someone writing:
//
//  1. the boot breaker allows xovi (boot.sh status: no off switch, not tripped,
//     tested OS, xovi installed);
//  2. the restart budget: systemd allows xochitl 4 starts in 10 minutes and the
//     next failure runs remarkable-fail, which reboots the tablet. So the agent
//     refuses while xochitl has started 3 or more times (any cause) in the last
//     10 minutes, counted from the journal on the monotonic clock, as systemd does;
//  3. nobody used the pen or the touchscreen in the last minute (input.go).
//
// force skips only the last check; the budget and the breaker cannot be skipped.

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxStarts   = 3                // refuse while this many starts are in the window
	startWindow = 10 * time.Minute // systemd's StartLimitIntervalSec for xochitl
	idleFor     = 60 * time.Second // no pen or touch for this long before a restart
	// journal message ids: unit started, unit failed to start
	msgStarted = "39f53479d3a045ac8e11786248231fbf"
	msgFailed  = "be02cf6855d2428ba40df7e9d022f03d"
)

type guard struct {
	mu      sync.Mutex
	breaker func() error                    // nil if xovi may start
	starts  func() ([]time.Duration, error) // xochitl starts this boot, monotonic since boot
	mono    func() time.Duration            // monotonic now since boot; <0 if unknown
	wall    func() time.Time
	input   *activity
	start   func() (string, error) // restarts xochitl with xovi
	own     []time.Duration        // our own restarts, in case the journal lags
}

// startsInWindow returns the starts within the last startWindow, oldest first.
func (g *guard) startsInWindow(now time.Duration) ([]time.Duration, error) {
	js, err := g.starts()
	if err != nil {
		return nil, err
	}
	all := append([]time.Duration(nil), js...)
	for _, o := range g.own {
		seen := false
		for _, j := range js {
			if d := j - o; d > -5*time.Second && d < 5*time.Second {
				seen = true
				break
			}
		}
		if !seen {
			all = append(all, o)
		}
	}
	var in []time.Duration
	for _, s := range all {
		if now-s < startWindow { // also counts anything "in the future": better safe
			in = append(in, s)
		}
	}
	sort.Slice(in, func(i, j int) bool { return in[i] < in[j] })
	return in, nil
}

func (g *guard) checkBudget() error {
	now := g.mono()
	if now < 0 {
		return errors.New("restart budget: cannot read the monotonic clock; not restarting xochitl")
	}
	in, err := g.startsInWindow(now)
	if err != nil {
		return fmt.Errorf("restart budget: cannot read xochitl's start history (%v); not restarting it", err)
	}
	if len(in) < maxStarts {
		return nil
	}
	// The count drops below maxStarts when the start at index len-maxStarts leaves the window.
	wait := in[len(in)-maxStarts] + startWindow - now + 5*time.Second
	at := g.wall().Add(wait).UTC()
	return fmt.Errorf("restart budget: %d starts of xochitl in 10 min, try at %s UTC (in %d min); "+
		"one more could reach systemd's limit, which reboots the tablet", len(in), at.Format("15:04"), int(wait.Minutes()+0.999))
}

func (g *guard) check(force bool) error {
	if err := g.breaker(); err != nil {
		return fmt.Errorf("xovi is held off, not restarting xochitl: %v (to re-arm over USB: ssh rm2 sh %s arm)", err, *bootScript)
	}
	if err := g.checkBudget(); err != nil {
		return err
	}
	if force {
		return nil
	}
	return g.input.busy(time.Now(), idleFor)
}

// restart checks, then restarts xochitl with xovi.
func (g *guard) restart(force bool) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.check(force); err != nil {
		return "", err
	}
	if now := g.mono(); now >= 0 {
		g.own = append(g.own, now)
	}
	return g.start()
}

// parseJournalStarts reads `journalctl -o json` lines and returns their monotonic times.
func parseJournalStarts(out string) []time.Duration {
	var ts []time.Duration
	for _, l := range strings.Split(out, "\n") {
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var e struct {
			Mono string `json:"__MONOTONIC_TIMESTAMP"`
		}
		if json.Unmarshal([]byte(l), &e) != nil {
			continue
		}
		if us, err := strconv.ParseInt(e.Mono, 10, 64); err == nil && us >= 0 {
			ts = append(ts, time.Duration(us)*time.Microsecond)
		}
	}
	return ts
}

func journalStarts() ([]time.Duration, error) {
	out, err := run(20*time.Second, "journalctl", "-b", "-o", "json", "--no-pager",
		"--output-fields=__MONOTONIC_TIMESTAMP",
		"MESSAGE_ID="+msgStarted, "MESSAGE_ID="+msgFailed, "UNIT=xochitl.service")
	if err != nil {
		return nil, fmt.Errorf("journalctl: %v", err)
	}
	return parseJournalStarts(out), nil
}

// bootStatus runs `boot.sh status`: nil if xovi may start, else its reason
// ("stock: ..."; a missing script fails too).
func bootStatus() error {
	out, err := run(10*time.Second, "/bin/sh", *bootScript, "status")
	out = strings.TrimSpace(out)
	if err != nil {
		if out == "" {
			out = err.Error()
		}
		return errors.New(out)
	}
	return nil
}

func startXovi() (string, error) {
	out, err := run(90*time.Second, *xoviStart)
	st, _ := run(10*time.Second, "systemctl", "is-active", "xochitl")
	if err != nil {
		return strings.TrimSpace(st), fmt.Errorf("%v: %s", err, out)
	}
	return strings.TrimSpace(st), nil
}
