package grpcclient

import (
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// titen-only metrics. rpc.client.call.duration (semconv) comes from otelgrpc, one point per attempt. Attributes are
// bounded: server.address (the target host), service.peer.name (WithName, else the host), rpc.method and outcome.
var (
	retryAttempts = otelx.Int64Counter(ScopeName, "titen.grpc.client.retry.attempts",
		metric.WithDescription("Retry decisions: outcome=retried is a resend; budget_exhausted and deadline are retries that were skipped."),
		metric.WithUnit("{attempt}"))

	breakerState = otelx.NewLazy(ScopeName, func(m metric.Meter) (metric.Int64Gauge, error) {
		return m.Int64Gauge("titen.grpc.client.breaker.state",
			metric.WithDescription("Circuit breaker state per downstream: 0 closed, 1 half-open, 2 open."),
			metric.WithUnit("{state}"))
	})

	breakerRejections = otelx.Int64Counter(ScopeName, "titen.grpc.client.breaker.rejections",
		metric.WithDescription("Calls rejected by an open or half-open circuit breaker without being sent."),
		metric.WithUnit("{call}"))

	rateLimitWait = otelx.Float64Histogram(ScopeName, "titen.grpc.client.ratelimit.wait",
		metric.WithDescription("Time spent waiting for the client-side rate limiter."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0, 0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10))

	rateLimitErrors = otelx.Int64Counter(ScopeName, "titen.grpc.client.ratelimit.errors",
		metric.WithDescription("Rate limiter errors: outcome=fail_open sent the call anyway, fail_closed failed it."),
		metric.WithUnit("{error}"))
)
