//go:build !linux

package runtimemetrics

import "time"

// processCPUTime is only implemented on Linux, where titen services run in production.
func processCPUTime() (user, system time.Duration, ok bool) { return 0, 0, false }

// processRSS is only implemented on Linux, where titen services run in production.
func processRSS() (int64, bool) { return 0, false }
