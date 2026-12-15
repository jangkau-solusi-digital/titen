package guard

import (
	"context"
	"fmt"
	"time"
)

// minLimitWait keeps a limiter that answers "not allowed" with a zero wait from turning the wait into a spin.
const minLimitWait = time.Millisecond

// AllowFunc asks a rate limiter for one slot: whether it is granted, and if not, how long until the next one.
// Callers adapt their ratelimit.Limiter to it (this package can't import the resilience module).
type AllowFunc func(ctx context.Context) (allowed bool, retryAfter time.Duration, err error)

// WaitForSlot asks allow until it grants a slot, sleeping the returned wait in between. It gives up with an error
// wrapping limited as soon as the next slot would land past ctx's deadline, rather than sleeping to fail anyway,
// or when ctx ends while waiting. When the limiter itself fails, onErr decides: nil lets the call through (fail
// open), an error stops it. A limiter error caused by ctx ending is never a reason to let the call through.
func WaitForSlot(ctx context.Context, allow AllowFunc, limited error, onErr func(error) error) error {
	for {
		ok, retryAfter, err := allow(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("%w: %w", limited, ctx.Err())
			}

			return onErr(err)
		}
		if ok {
			return nil
		}

		wait := max(retryAfter, minLimitWait)
		if dl, has := ctx.Deadline(); has && time.Until(dl) < wait {
			return fmt.Errorf("%w: next slot in %s is past the deadline", limited, wait)
		}
		if !sleep(ctx, wait) {
			return fmt.Errorf("%w: %w", limited, ctx.Err())
		}
	}
}

// Waited reports whether a rate-limit wait of d is worth a span event: the call actually waited, or gave up.
func Waited(d time.Duration, err error) bool { return d > minLimitWait || err != nil }

// sleep waits for d or until ctx ends, and reports whether the full wait elapsed.
func sleep(ctx context.Context, d time.Duration) bool {
	tm := time.NewTimer(d)
	defer tm.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-tm.C:
		return true
	}
}
