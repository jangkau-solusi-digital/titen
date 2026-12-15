package runtimemetrics

import (
	"bytes"
	"os"
	"strconv"
	"syscall"
	"time"
)

// processCPUTime returns the user and system CPU time used by this process so far.
func processCPUTime() (user, system time.Duration, ok bool) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, 0, false
	}

	return time.Duration(ru.Utime.Nano()), time.Duration(ru.Stime.Nano()), true
}

// processRSS returns the current resident set size in bytes, from /proc/self/statm (pages).
func processRSS() (int64, bool) {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, false
	}

	fields := bytes.Fields(b)
	if len(fields) < 2 {
		return 0, false
	}

	pages, err := strconv.ParseInt(string(fields[1]), 10, 64)
	if err != nil {
		return 0, false
	}

	return pages * int64(os.Getpagesize()), true
}
