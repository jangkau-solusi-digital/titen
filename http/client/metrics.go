package client

import (
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// titen-only metrics. http.client.request.duration (semconv) comes from otelhttp, one point per attempt.
// Attributes are bounded: server.address (capped at maxHosts, then "_OTHER"), service.peer.name (WithName, else the
// host), http.request.method ("_OTHER" for unknown methods), url.template (WithRoute only) and outcome.
var (
	retryAttempts = otelx.Int64Counter(ScopeName, "titen.http.client.retry.attempts",
		metric.WithDescription("Retry decisions: outcome=retried is a resend; budget_exhausted and deadline are retries that were skipped."),
		metric.WithUnit("{attempt}"))

	breakerState = otelx.NewLazy(ScopeName, func(m metric.Meter) (metric.Int64Gauge, error) {
		return m.Int64Gauge("titen.http.client.breaker.state",
			metric.WithDescription("Circuit breaker state per host: 0 closed, 1 half-open, 2 open."),
			metric.WithUnit("{state}"))
	})

	breakerRejections = otelx.Int64Counter(ScopeName, "titen.http.client.breaker.rejections",
		metric.WithDescription("Requests rejected by an open or half-open circuit breaker without being sent."),
		metric.WithUnit("{request}"))

	rateLimitWait = otelx.Float64Histogram(ScopeName, "titen.http.client.ratelimit.wait",
		metric.WithDescription("Time spent waiting for the client-side rate limiter."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0, 0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10))

	coalescedRequests = otelx.Int64Counter(ScopeName, "titen.http.client.coalesced",
		metric.WithDescription("Requests that joined an identical in-flight request: outcome=shared got its response, fallback sent their own (body over the buffer cap)."),
		metric.WithUnit("{request}"))

	rateLimitErrors = otelx.Int64Counter(ScopeName, "titen.http.client.ratelimit.errors",
		metric.WithDescription("Rate limiter errors: outcome=fail_open sent the request anyway, fail_closed failed it."),
		metric.WithUnit("{error}"))
)
