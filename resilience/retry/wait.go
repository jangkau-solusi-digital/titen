package retry

import (
	"context"
	"time"
)

// PastDeadline reports whether ctx's deadline comes before d has elapsed, so waiting d before a retry is pointless.
func PastDeadline(ctx context.Context, d time.Duration) bool {
	dl, ok := ctx.Deadline()

	return ok && time.Until(dl) < d
}

// Sleep waits for d or until ctx ends, and reports whether ctx is still alive (the full wait elapsed).
func Sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}

	tm := time.NewTimer(d)
	defer tm.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-tm.C:
		return true
	}
}
