//go:build faults

package main

import (
	"os"
	"time"
)

// Broken agents for link/test-update.sh, never in a normal build:
// go build -tags faults -ldflags "-X main.fault=crash". They pass the self-test
// and fail on trial.
var fault string

func init() {
	if os.Getenv("RMLINK_TRIAL") == "" {
		return
	}
	switch fault {
	case "crash": // at start
		os.Exit(3)
	case "hang": // starts, never connects
		time.Sleep(time.Hour)
	case "late": // connects, then dies within the minimum time
		go func() { time.Sleep(1500 * time.Millisecond); os.Exit(4) }()
	}
}
