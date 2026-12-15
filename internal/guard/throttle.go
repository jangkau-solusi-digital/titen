package guard

import (
	"sync/atomic"
	"time"
)

// LogInterval spaces repetitive log lines, such as limiter errors: when a store is down every call fails the same
// way, and the error counters already have the exact numbers.
const LogInterval = time.Second

// LogThrottle lets one event through per LogInterval, without locks. The zero value is ready to use.
type LogThrottle struct {
	last atomic.Int64 // unix nanoseconds of the last allowed event
}

// Allow reports whether an event at now may pass, at most one per LogInterval.
func (l *LogThrottle) Allow(now time.Time) bool {
	last := l.last.Load()
	if now.UnixNano()-last < int64(LogInterval) {
		return false
	}

	return l.last.CompareAndSwap(last, now.UnixNano())
}
