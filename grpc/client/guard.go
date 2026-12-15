package grpcclient

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/guard"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// guarded runs send behind the rate limit and the circuit breaker. The breaker sees each logical call once, after
// retries.
func (c *Conn) guarded(ctx context.Context, cl *call, send func(context.Context) error) error {
	done, err := c.admit(ctx, cl)
	if err != nil {
		return err
	}

	err = send(ctx)
	done(err)

	return err
}

// admit waits for a rate-limit slot and asks the breaker for permission. On success it returns the func that
// reports the call's final error to the breaker; streams call it when the stream ends.
func (c *Conn) admit(ctx context.Context, cl *call) (done func(error), err error) {
	if err := c.limit(ctx, cl); err != nil {
		return nil, err
	}

	if c.breaker == nil {
		return func(error) {}, nil
	}

	report, err := c.breaker.Allow()
	if err != nil {
		c.recordRejection(ctx, cl)
		return nil, &callError{code: codes.Unavailable, err: errs.Wrap(err, "grpc client")}
	}

	return func(err error) { report(breakerOutcome(cl.caller, err)) }, nil
}

// limit waits for a rate-limit slot, when rate limiting is on.
func (c *Conn) limit(ctx context.Context, cl *call) error {
	if c.limiter == nil {
		return nil
	}

	start := time.Now()
	err := c.waitForSlot(ctx, cl)
	c.recordLimitWait(ctx, cl, time.Since(start), err)

	if err != nil {
		return &callError{code: codes.ResourceExhausted, err: err}
	}

	return nil
}

// waitForSlot asks the limiter until it allows the call (see guard.WaitForSlot); a limiter error goes to
// limiterFailed.
func (c *Conn) waitForSlot(ctx context.Context, cl *call) error {
	key := c.target
	if c.cfg.rateLimitKey != nil {
		key = c.cfg.rateLimitKey(ctx, cl.method)
	}

	allow := func(ctx context.Context) (bool, time.Duration, error) {
		res, err := c.limiter.Allow(ctx, key)
		return res.Allowed, res.RetryAfter, err
	}

	return guard.WaitForSlot(ctx, allow, ErrRateLimited, func(err error) error { return c.limiterFailed(ctx, err) })
}

// limiterFailed handles a limiter error: fail open (nil) by default, or an ErrRateLimited error when configured
// to fail closed.
func (c *Conn) limiterFailed(ctx context.Context, err error) error {
	outcome := outcomeFailOpen
	if c.cfg.rateLimitFailClosed {
		outcome = outcomeFailClosed
	}

	rateLimitErrors.Get().Add(ctx, 1, c.attrs, metric.WithAttributes(attribute.String("outcome", outcome)))

	if c.limitErrs.Allow(time.Now()) {
		log.Warn(ctx, "grpc client rate limiter failed", log.Str("service_peer_name", c.peer),
			log.Str("server_address", c.host), log.Str("outcome", outcome), log.Err(err))
	}

	if c.cfg.rateLimitFailClosed {
		return fmt.Errorf("%w: limiter: %w", ErrRateLimited, err)
	}

	return nil
}

// recordLimitWait records the wait histogram and, when the call actually waited or gave up, a span event.
func (c *Conn) recordLimitWait(ctx context.Context, cl *call, waited time.Duration, err error) {
	outcome := outcomeOK
	if err != nil {
		outcome = outcomeError
	}

	rateLimitWait.Get().Record(ctx, waited.Seconds(), c.callAttrs(cl, attribute.String("outcome", outcome)))

	if !guard.Waited(waited, err) {
		return
	}

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRateLimit, trace.WithAttributes(
			attribute.Float64("titen.grpc.client.ratelimit.wait", waited.Seconds()),
			attribute.String("outcome", outcome)))
	}
}

// recordRejection counts a breaker rejection and adds a span event to the caller's span.
func (c *Conn) recordRejection(ctx context.Context, cl *call) {
	breakerRejections.Get().Add(ctx, 1, c.callAttrs(cl))

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRejected, trace.WithAttributes(
			attribute.String("titen.grpc.client.breaker.state", c.breaker.State().String())))
	}
}

// newBreaker builds the connection's breaker. State changes are recorded and logged with a background context:
// they happen inside whichever call observes them.
func (c *Conn) newBreaker() *breaker.Breaker {
	ctx := context.Background()

	b := breaker.New(c.host, c.cfg.breaker, func(from, to breaker.State) {
		breakerState.Get().Record(ctx, int64(to), c.attrs)
		log.Warn(ctx, "grpc client circuit breaker state changed", log.Str("service_peer_name", c.peer),
			log.Str("server_address", c.host), log.Str("from", from.String()), log.Str("to", to.String()))
	})
	breakerState.Get().Record(ctx, int64(breaker.Closed), c.attrs)

	return b
}

// breakerOutcome maps a call's final error to what the breaker should count. Only codes that say the downstream
// is unhealthy count as failures; a call whose caller gave up says nothing about the downstream.
func breakerOutcome(caller context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case caller.Err() != nil, retry.PastDeadline(caller, 0):
		// The deadline check covers a server's DEADLINE_EXCEEDED arriving before the caller's own timer has fired.
		return breaker.ErrExcluded
	}

	switch status.Code(err) {
	case codes.Unavailable, codes.Internal, codes.Unknown, codes.DataLoss, codes.DeadlineExceeded:
		return err
	default:
		return nil
	}
}
