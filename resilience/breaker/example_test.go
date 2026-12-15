package breaker_test

import (
	"errors"
	"fmt"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
)

// A breaker in front of a dependency that keeps failing.
func Example() {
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

	// Output:
	// state: closed -> open
	// call 4 rejected: true
}

func ExampleNew() {
	b := breaker.New("payments", breaker.Config{}, nil)

	done, err := b.Allow()
	if err != nil {
		return // fail fast: the dependency is down
	}
	done(nil) // the call succeeded

	fmt.Println(b.Name(), b.State(), int64(b.State()))

	// Output:
	// payments closed 0
}

func ExampleConfig_WithDefaults() {
	cfg := breaker.Config{OpenTimeout: 0}.WithDefaults()

	fmt.Println(cfg.FailureRatio, cfg.MinRequests, cfg.Window, cfg.OpenTimeout, cfg.HalfOpenRequests)

	// Output:
	// 0.5 20 10s 30s 3
}

func ExampleNewSet() {
	topics := breaker.NewSet(2, func(topic string) *breaker.Breaker {
		return breaker.New(topic, breaker.Config{}, nil)
	})

	fmt.Println(topics.Get("orders") != nil, topics.Get("payments") != nil, topics.Get("refunds") != nil)

	// Output:
	// true true false
}

func ExampleErrExcluded() {
	b := breaker.New("search", breaker.Config{MinRequests: 1}, nil)

	done, _ := b.Allow()
	done(fmt.Errorf("caller cancelled: %w", breaker.ErrExcluded)) // says nothing about the dependency

	fmt.Println(b.State())

	// Output:
	// closed
}
