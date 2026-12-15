// Package retry is the retry policy titen's HTTP and gRPC clients and Kafka producer/consumer share: one
// [Config] with production defaults, full-jitter exponential backoff, a retry [Budget], and context-aware waiting
// ([Sleep], [PastDeadline]).
//
// It gives you the building blocks, not a loop: the HTTP client has to rewind request bodies and honour
// Retry-After, the Kafka producer waits on a timer because franz-go's callbacks must not block, and the consumer
// waits for a circuit breaker between attempts. Each writes its own few-line loop around these pieces, and so can
// you.
//
// # Quick start
//
// A retry loop around your own call, with backoff, the caller's deadline and a budget:
//
//	import (
//		"context"
//
//		"github.com/jangkau-solusi-digital/titen/resilience/retry"
//	)
//
//	var (
//		cfg    = retry.Config{}.WithDefaults() // 3 attempts, 100ms→2s full jitter, budget 10 + 20% per 10s
//		budget = retry.NewBudget(cfg)          // one per dependency
//	)
//
//	func withRetry(ctx context.Context, call func(context.Context) error) error {
//		budget.Request()
//
//		for attempt := 0; ; attempt++ {
//			err := call(ctx)
//			if err == nil || attempt+1 >= cfg.MaxAttempts {
//				return err
//			}
//
//			wait := cfg.Backoff(attempt)
//			if retry.PastDeadline(ctx, wait) || !budget.AllowRetry() {
//				return err // no time left, or the dependency already gets enough retries
//			}
//
//			if !retry.Sleep(ctx, wait) {
//				return ctx.Err()
//			}
//		}
//	}
//
// Retry only what is safe to send twice and only errors that may go away: the loop above retries everything.
//
// # Configuration
//
// Every titen module that retries takes a [Config], so the knobs are the same everywhere. A few of them, from
// github.com/jangkau-solusi-digital/titen/http/client, grpc/client and queue/kafka:
//
//	client.WithRetry(retry.Config{MaxAttempts: 5})
//	grpcclient.WithRetry(retry.Config{MaxAttempts: 4})
//	kafka.WithProduceRetry(retry.Config{BaseDelay: 50 * time.Millisecond})
//	kafka.WithConsumeRetry(retry.Config{BudgetRatio: -1}) // no budget
//
// Zero fields keep their defaults, so set only what you change.
//
// # Defaults
//
// Each default is a [Config] zero field and a Default constant, and each one is covered by a test that fails if
// it changes.
//
//   - MaxAttempts 3 ([DefaultMaxAttempts]), the first attempt included; 1 turns retries off. Two retries ride
//     out a blip (a dropped connection, a pod restarting) without multiplying the load of a real outage.
//   - BaseDelay 100ms and MaxDelay 2s ([DefaultBaseDelay], [DefaultMaxDelay]): attempt n waits a random duration
//     in [0, min(2s, 100ms·2ⁿ)]. The first retry comes quickly enough for a user who is waiting, and the cap keeps
//     the whole sequence inside a typical request timeout.
//   - MaxRetryAfter 10s ([DefaultMaxRetryAfter]) caps a delay the server asked for (HTTP Retry-After, gRPC
//     pushback or RetryInfo), so a misbehaving server can't park a request for minutes. Kafka ignores it.
//   - Budget: 10 retries per 10s window always ([DefaultBudgetMin], [DefaultBudgetWindow]), plus 20% of the
//     requests in that window ([DefaultBudgetRatio]). A negative BudgetRatio disables it. See Why a budget.
//
// # Why a budget?
//
// Three attempts per request sounds harmless until the dependency is down: then every caller sends 3× its normal
// traffic at the moment it can least take it. The budget caps retries at a share of real traffic (20% by
// default), with a small floor so a quiet service can still retry. Keep one [Budget] per dependency (the HTTP
// client keeps one per host).
//
// # Why full jitter?
//
// Plain exponential backoff makes clients that failed together retry together, in waves. Waiting a random
// duration between zero and the exponential ceiling spreads them out, and it needs no coordination.
//
// # Telemetry
//
// The package records nothing itself, and has no OpenTelemetry dependency. The modules that retry record each
// attempt: the HTTP client puts http.request.resend_count on its client spans and counts retries in
// titen.http.client.retry.attempts, and the gRPC client does the same with titen.grpc.client.resend_count and
// titen.grpc.client.retry.attempts.
//
// # Gotchas
//
//   - Apply [Config.WithDefaults] before calling [Config.Backoff]: on a zero Config, Backoff never waits.
//     [NewBudget] applies the defaults itself.
//   - Call [Budget.Request] once per logical request (its first attempt), not per attempt, or the budget grows
//     with the retries it is meant to cap.
//   - Keep one [Budget] per dependency: a budget shared by unrelated dependencies lets one of them spend the
//     others' retries.
//   - [Sleep] returns false when ctx ends first: stop retrying then. [PastDeadline] tells you before you wait
//     whether the wait would outlive ctx's deadline.
package retry
