package ratelimit

import (
	"context"
	"math"
	"time"
)

// Limiter decides whether one more event for a key is allowed right now.
//
// Implementations must be safe for concurrent use. An error means the decision could not be made (for example
// the shared store is unreachable); the caller chooses whether to fail open or closed.
type Limiter interface {
	Allow(ctx context.Context, key string) (Result, error)
}

// Limit is a token-bucket limit: Rate events per second on average, with bursts of up to Burst events.
type Limit struct {
	Rate  float64
	Burst int
}

// Result is the outcome of one Allow call.
type Result struct {
	// RetryAfter is how long to wait before the next event can be allowed (0 when Allowed).
	RetryAfter time.Duration

	// Remaining is how many more events are allowed right now, when the store knows it (-1 otherwise).
	Remaining int

	// Allowed reports whether the event may proceed.
	Allowed bool
}

// PerSecond returns a limit of rate events per second with the given burst.
func PerSecond(rate float64, burst int) Limit { return Limit{Rate: rate, Burst: burst} }

// PerMinute returns a limit of n events per minute with the given burst.
func PerMinute(n float64, burst int) Limit { return Limit{Rate: n / 60, Burst: burst} }

// RetryAfterSeconds rounds RetryAfter up to whole seconds, as the Retry-After header expects (at least 1).
func (r Result) RetryAfterSeconds() int {
	return max(1, int(math.Ceil(r.RetryAfter.Seconds())))
}
