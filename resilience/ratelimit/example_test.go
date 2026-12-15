package ratelimit_test

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// One token bucket per key: a client IP here, a tenant or a host just as well.
func Example() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "rate limit:", err)
		os.Exit(1)
	}

	// Output:
	// request 1 allowed=true
	// request 2 allowed=true
	// request 3 allowed=false
}

func run(ctx context.Context) error {
	limiter := ratelimit.NewMemory(ratelimit.PerSecond(1, 2)) // 1 event per second, bursts of 2

	for i := 1; i <= 3; i++ {
		res, err := limiter.Allow(ctx, "203.0.113.7")
		if err != nil {
			return err // only shared stores fail; the memory limiter never does
		}

		fmt.Printf("request %d allowed=%v\n", i, res.Allowed)
	}

	return nil
}

// NewMemory bounds the keys it tracks, so a flood of spoofed IPs can't grow memory without limit.
func ExampleNewMemory() {
	limiter := ratelimit.NewMemory(ratelimit.PerMinute(60, 10),
		ratelimit.WithMaxKeys(10_000),      // evict the least recently used client beyond this
		ratelimit.WithIdleTTL(time.Minute), // forget a client idle for a minute
	)

	res, _ := limiter.Allow(context.Background(), "user-42")
	fmt.Println("allowed:", res.Allowed)

	// Output:
	// allowed: true
}

func ExampleResult_RetryAfterSeconds() {
	limiter := ratelimit.NewMemory(ratelimit.PerMinute(1, 1))
	_, _ = limiter.Allow(context.Background(), "user-42")

	res, _ := limiter.Allow(context.Background(), "user-42")
	fmt.Println("allowed:", res.Allowed, "retry after (s):", res.RetryAfterSeconds())

	// Output:
	// allowed: false retry after (s): 60
}
