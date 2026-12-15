# resilience

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/resilience.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/resilience)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![License](https://img.shields.io/badge/license-MIT-blue)

Rate limiting, retries and circuit breakers in one small module with no OpenTelemetry dependency. titen's HTTP, gRPC
and Kafka modules all take these same `ratelimit.Limiter`, `retry.Config` and `breaker.Config` types with the same
production defaults, so a policy reads the same in every service. You can use them around your own calls too.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen/resilience
```

## Quick start

### Rate limit

A token bucket per key, here a client IP:

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "rate limit:", err)
		os.Exit(1)
	}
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
```

### Retry

The building blocks of a retry loop: attempts, full-jitter backoff, the context's deadline and a retry budget:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "retry:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg := retry.Config{BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond}.WithDefaults()
	budget := retry.NewBudget(cfg)

	calls := 0
	call := func() error {
		calls++
		if calls < 3 {
			return errors.New("inventory: 503")
		}

		return nil
	}

	budget.Request()

	var err error
	for attempt := 0; ; attempt++ {
		if err = call(); err == nil || attempt+1 >= cfg.MaxAttempts {
			break
		}

		wait := cfg.Backoff(attempt)
		if retry.PastDeadline(ctx, wait) || !budget.AllowRetry() || !retry.Sleep(ctx, wait) {
			break
		}
	}

	fmt.Println("calls:", calls)

	return err
}
```

### Circuit breaker

A dependency that keeps failing gets cut off, and calls fail fast with `breaker.ErrOpen`:

```go
package main

import (
	"errors"
	"fmt"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
)

func main() {
	b := breaker.New("inventory", breaker.Config{MinRequests: 3}, func(from, to breaker.State) {
		fmt.Println("state:", from, "->", to)
	})

	for i := 1; i <= 4; i++ {
		done, err := b.Allow()
		if err != nil {
			fmt.Println("call", i, "rejected:", errors.Is(err, breaker.ErrOpen))
			continue
		}

		done(errors.New("inventory: 503"))
	}
}
```

## Documentation

- [ratelimit](https://jangkau-solusi-digital.github.io/titen/docs/packages/resilience/ratelimit/): the `Limiter` interface
  and a bounded in-memory limiter
- [retry](https://jangkau-solusi-digital.github.io/titen/docs/packages/resilience/retry/): full-jitter backoff, a retry
  budget and context-aware waiting
- [breaker](https://jangkau-solusi-digital.github.io/titen/docs/packages/resilience/breaker/): a circuit breaker and a bounded
  per-key set
- [API on pkg.go.dev](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/resilience)
