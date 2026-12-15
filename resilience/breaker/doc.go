// Package breaker is the circuit breaker titen's HTTP and gRPC clients and Kafka producer/consumer share: one
// [Config] with production defaults, a [Breaker] built on github.com/sony/gobreaker/v2, and a bounded [Set] of
// breakers per key.
//
// A breaker watches a dependency's failures. When too many calls fail it opens and calls fail fast with [ErrOpen],
// instead of piling up timeouts on a dependency that is already down. After a while it goes half-open, lets a few
// probes through, and closes again once they succeed.
//
// # Quick start
//
// Keep one breaker per dependency and ask it before every call:
//
//	import (
//		"context"
//
//		"github.com/jangkau-solusi-digital/titen/resilience/breaker"
//	)
//
//	// Opens when at least 50% of at least 20 calls in 10s failed.
//	var inventory = breaker.New("inventory", breaker.Config{}, nil)
//
//	func callInventory(ctx context.Context, call func(context.Context) error) error {
//		done, err := inventory.Allow()
//		if err != nil {
//			return err // errors.Is(err, breaker.ErrOpen): don't call the dependency
//		}
//
//		err = call(ctx)
//		done(err) // nil = success, anything else = failure
//
//		return err
//	}
//
// # Configuration
//
// Every titen module with a breaker takes a [Config], so the knobs are the same everywhere. A few of them, from
// github.com/jangkau-solusi-digital/titen/http/client, grpc/client and queue/kafka:
//
//	client.WithBreaker(breaker.Config{OpenTimeout: 10 * time.Second})
//	grpcclient.WithBreaker(breaker.Config{FailureRatio: 0.3})
//	kafka.WithProduceBreaker(breaker.Config{})
//	kafka.WithConsumeBreaker(breaker.Config{MinRequests: 5})
//
// Zero fields keep their defaults, so set only what you change.
//
// # Defaults
//
// Each default is a [Config] zero field and a Default constant, and each one is covered by a test that fails if
// it changes.
//
//   - FailureRatio 0.5 ([DefaultFailureRatio]): a dependency failing half its calls is down for practical
//     purposes, while scattered errors never trip the breaker.
//   - MinRequests 20 ([DefaultMinRequests]): at low traffic two failures out of three say little, so the breaker
//     waits for enough requests before it judges.
//   - Window 10s ([DefaultWindow]), counted in 1s buckets: the breaker reacts within seconds, and old failures
//     roll off one second at a time instead of all at once.
//   - OpenTimeout 30s ([DefaultOpenTimeout]): long enough for a restart or a scale-up to land, short enough that
//     a recovered dependency isn't shunned for long.
//   - HalfOpenRequests 3 ([DefaultHalfOpenRequests]): one lucky probe proves little, three are still cheap. Three
//     successes close the breaker, one failure opens it again.
//
// # Reporting outcomes
//
// Report what the call says about the dependency, not about the caller: nil for a success, the error for a
// failure, and an error wrapping [ErrExcluded] when it says nothing (the caller cancelled, or bad input that would
// fail anywhere). The HTTP client counts only connection errors, timeouts and 5xx; the gRPC client only
// Unavailable, Internal, Unknown, DataLoss and DeadlineExceeded; the Kafka producer only retriable broker errors.
//
// # One breaker per key
//
// [NewSet] builds a breaker per host, topic or tenant on first use, up to a bound. Beyond it new keys get none, so a
// flood of distinct keys can't grow memory or metric series without limit:
//
//	topics := breaker.NewSet(256, func(topic string) *breaker.Breaker {
//		return breaker.New(topic, breaker.Config{}, nil)
//	})
//
//	if b := topics.Get(topic); b != nil {
//		// ask b.Allow() before producing to topic
//	}
//
// # Telemetry
//
// The package itself records nothing, and has no OpenTelemetry dependency: the onChange callback of [New] hands
// you every transition, and [State]'s numeric value (0 closed, 1 half-open, 2 open) is what titen's
// *.breaker.state gauges report.
//
// # Gotchas
//
//   - onChange runs inside the Allow or done call that observed the change: record a gauge or log a line there,
//     and keep it quick.
//   - Call done exactly once per allowed call. A done that is never called keeps a half-open probe slot taken.
//   - [Set.Get] returns nil once the set is full and the key is new: go ahead without a breaker then.
//   - For Kafka consumers keep OpenTimeout well under the group's rebalance timeout (60s by default): a consumer
//     waiting on an open breaker holds up rebalances.
//   - [ErrOpen] is the same error as client.ErrCircuitOpen, grpcclient.ErrCircuitOpen and kafka.ErrCircuitOpen, so
//     errors.Is matches any of the four names.
package breaker
