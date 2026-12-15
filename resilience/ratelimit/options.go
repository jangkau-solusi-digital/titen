package ratelimit

import "time"

// MemoryOption configures NewMemory.
type MemoryOption func(*Memory)

// WithIdleTTL forgets buckets that saw no event for d (an idle bucket is full anyway, so forgetting is free).
// Non-positive values keep the default, 10 minutes.
func WithIdleTTL(d time.Duration) MemoryOption {
	return func(m *Memory) {
		if d > 0 {
			m.idleTTL = d
		}
	}
}

// WithMaxKeys bounds how many keys are tracked; the least recently used bucket is evicted beyond it.
// Non-positive values keep the default, 100,000.
func WithMaxKeys(n int) MemoryOption {
	return func(m *Memory) {
		if n > 0 {
			m.maxKeys = n
		}
	}
}
