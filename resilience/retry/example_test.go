package retry_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// A hand-written retry loop: attempts, backoff, deadline and budget.
func Example() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "retry:", err)
		os.Exit(1)
	}

	// Output:
	// calls: 3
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

func ExampleConfig_WithDefaults() {
	cfg := retry.Config{MaxAttempts: 5}.WithDefaults()

	fmt.Println(cfg.MaxAttempts, cfg.BaseDelay, cfg.MaxDelay, cfg.BudgetRatio, cfg.BudgetMin, cfg.BudgetWindow)

	// Output:
	// 5 100ms 2s 0.2 10 10s
}

func ExampleNewBudget() {
	budget := retry.NewBudget(retry.Config{BudgetMin: 1, BudgetRatio: 0.5})

	for range 4 {
		budget.Request()
	}

	allowed := 0
	for range 10 {
		if budget.AllowRetry() {
			allowed++
		}
	}

	fmt.Println("retries allowed:", allowed) // 1 + 50% of 4

	// Output:
	// retries allowed: 3
}

func ExampleSleep() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	fmt.Println("waited:", retry.Sleep(ctx, time.Hour))

	// Output:
	// waited: false
}

// PastDeadline says before you wait whether the wait would outlive the context.
func ExamplePastDeadline() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	fmt.Println(retry.PastDeadline(ctx, time.Hour), retry.PastDeadline(ctx, time.Millisecond))

	// Output:
	// true false
}
