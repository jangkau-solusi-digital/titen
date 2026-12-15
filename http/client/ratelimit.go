package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/internal/guard"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// limit is the rate-limit layer: it waits for a slot, then hands the call to the breaker.
func (t *transport) limit(ctx context.Context, c *call) (*http.Response, context.CancelFunc, error) {
	if t.limiter == nil {
		return t.breaker(ctx, c)
	}

	start := time.Now()
	err := t.waitForSlot(ctx, c)
	t.recordLimitWait(ctx, c, time.Since(start), err)

	if err != nil {
		closeReqBody(c.req)
		return nil, noop, err
	}

	return t.breaker(ctx, c)
}

// waitForSlot asks the limiter until it allows the call (see guard.WaitForSlot); a limiter error goes to
// limiterFailed.
func (t *transport) waitForSlot(ctx context.Context, c *call) error {
	key := t.limitKey(c.req)
	allow := func(ctx context.Context) (bool, time.Duration, error) {
		res, err := t.limiter.Allow(ctx, key)
		return res.Allowed, res.RetryAfter, err
	}

	return guard.WaitForSlot(ctx, allow, ErrRateLimited, func(err error) error { return t.limiterFailed(ctx, c, err) })
}

// limiterFailed handles a limiter error: fail open (nil) by default, or an ErrRateLimited error when configured
// to fail closed.
func (t *transport) limiterFailed(ctx context.Context, c *call, err error) error {
	outcome := outcomeFailOpen
	if t.cfg.rateLimitFailClosed {
		outcome = outcomeFailClosed
	}

	rateLimitErrors.Get().Add(ctx, 1, metric.WithAttributes(
		attribute.String("server.address", c.hostName()), semconv.ServicePeerName(c.peer),
		attribute.String("outcome", outcome)))

	if t.limitErrs.Allow(time.Now()) {
		log.Warn(ctx, "http client rate limiter failed", log.Str("service_peer_name", c.peer),
			log.Str("server_address", c.hostName()), log.Str("outcome", outcome), log.Err(err))
	}

	if t.cfg.rateLimitFailClosed {
		return fmt.Errorf("%w: limiter: %w", ErrRateLimited, err)
	}

	return nil
}

// recordLimitWait records the wait histogram and, when the call actually waited or gave up, a span event.
func (t *transport) recordLimitWait(ctx context.Context, c *call, waited time.Duration, err error) {
	outcome := outcomeOK
	if err != nil {
		outcome = outcomeError
	}

	rateLimitWait.Get().Record(ctx, waited.Seconds(), c.attrs(attribute.String("outcome", outcome)))

	if !guard.Waited(waited, err) {
		return
	}

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRateLimit, trace.WithAttributes(
			attribute.Float64("titen.http.client.ratelimit.wait", waited.Seconds()),
			attribute.String("outcome", outcome)))
	}
}

// rateLimiter returns the configured limiter: the shared one, an in-process one for WithRateLimit, or nil.
func (c *config) rateLimiter() ratelimit.Limiter {
	if c.limiter != nil {
		return c.limiter
	}
	if c.rateLimit.Rate > 0 {
		return ratelimit.NewMemory(c.rateLimit)
	}

	return nil
}

// rateLimitKeyFunc returns the configured key func, or the request host.
func (c *config) rateLimitKeyFunc() func(*http.Request) string {
	if c.rateLimitKey != nil {
		return c.rateLimitKey
	}

	return hostKey
}

// hostKey is the default rate-limit key: one quota per downstream host (host:port).
func hostKey(r *http.Request) string {
	return r.URL.Host
}
