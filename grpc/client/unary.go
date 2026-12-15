package grpcclient

import (
	"context"
	"errors"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// unary is titen's unary interceptor: request ID → total timeout → rate limit → breaker → retry, then each attempt
// goes down the rest of the chain (the caller's interceptors, then the stats handler: one CLIENT span per attempt).
func (c *Conn) unary(
	ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker,
	opts ...grpc.CallOption,
) error {
	if !c.life.Acquire() {
		return classify(&callError{code: codes.Canceled, err: ErrClientClosed})
	}
	defer c.life.Release()

	ctx = c.forwardRequestID(ctx)
	cl := c.newCall(ctx, method)
	start := time.Now()

	callCtx, cancel := withTimeout(ctx, c.cfg.totalTimeout)
	defer cancel()

	err := c.guarded(callCtx, cl, func(ctx context.Context) error {
		return c.retry(ctx, cl, func(actx context.Context, extra grpc.CallOption) error {
			return invoker(actx, method, req, reply, cc, append(opts[:len(opts):len(opts)], extra)...)
		})
	})
	err = classify(err)
	c.logCall(ctx, cl, err, time.Since(start))

	return err
}

// retry runs attempt until it succeeds, the result isn't worth retrying, or the attempts, budget or deadline run
// out. Each attempt gets the per-attempt timeout and a trailer option, for server pushback.
func (c *Conn) retry(ctx context.Context, cl *call, attempt func(context.Context, grpc.CallOption) error) error {
	maxAttempts := c.attemptLimit(ctx, cl)

	for n := 0; ; n++ {
		res := c.attempt(ctx, cl, n, attempt)
		if res.err == nil || n+1 >= maxAttempts {
			return res.err
		}

		wait, ok := c.prepareRetry(ctx, cl, n, res)
		if !ok {
			return res.err
		}

		if !retry.Sleep(ctx, wait) {
			return status.FromContextError(ctx.Err()).Err()
		}
	}
}

// attemptLimit returns how many attempts the call may make, and counts the call in the retry budget.
func (c *Conn) attemptLimit(ctx context.Context, cl *call) int {
	if c.cfg.retryOff {
		return 1
	}

	c.budget.Request()

	if !c.idempotent(ctx, cl.method) {
		return 1
	}

	return c.cfg.retry.MaxAttempts
}

// attempt sends the call once under the per-attempt timeout.
func (c *Conn) attempt(
	ctx context.Context, cl *call, n int, send func(context.Context, grpc.CallOption) error,
) attemptResult {
	actx, cancel := withTimeout(ctx, c.cfg.attemptTimeout)
	defer cancel()

	if n > 0 {
		actx = context.WithValue(actx, attemptKey{}, n)
	}

	cl.attempts = n + 1

	var res attemptResult
	res.err = send(actx, grpc.Trailer(&res.trailer))
	res.timedOut = res.err != nil && ctx.Err() == nil && errors.Is(actx.Err(), context.DeadlineExceeded)

	return res
}

// prepareRetry decides whether a failed attempt is worth another try and how long to wait first, and records the
// retry; ok is false when the caller should return this attempt's error.
func (c *Conn) prepareRetry(ctx context.Context, cl *call, n int, res attemptResult) (wait time.Duration, ok bool) {
	reason := c.retryReason(ctx, res.err, res.timedOut)
	if reason == "" {
		return 0, false
	}

	wait, ok = c.retryDelay(n, res.err, res.trailer)
	if !ok {
		return 0, false // the server asked us not to retry
	}

	if retry.PastDeadline(ctx, wait) {
		c.skipRetry(ctx, cl, outcomeDeadline, reason)
		return 0, false
	}
	if !c.budget.AllowRetry() {
		c.skipRetry(ctx, cl, outcomeBudgetExhausted, reason)
		return 0, false
	}

	c.recordRetry(ctx, cl, retryEvent{err: res.err, reason: reason, wait: wait, resend: n + 1})

	return wait, true
}

// retryReason returns why the attempt should be retried, or "" when it should not. ctx is the call context (total
// timeout); when it is done, retrying is pointless.
func (c *Conn) retryReason(ctx context.Context, err error, timedOut bool) string {
	switch code := status.Code(err); {
	case ctx.Err() != nil:
		return ""
	case timedOut:
		return reasonTimeout
	case c.cfg.retryable(code):
		return code.String()
	default:
		return ""
	}
}

// retryDelay returns how long to wait before retry number n+1: the server's grpc-retry-pushback-ms trailer, else a
// google.rpc.RetryInfo detail in the error (both capped at MaxRetryAfter), else the full-jitter backoff. ok is false
// when the pushback says not to retry (a negative or malformed value, as gRFC A6 specifies).
func (c *Conn) retryDelay(n int, err error, trailer metadata.MD) (time.Duration, bool) {
	if vals := trailer.Get(pushbackKey); len(vals) > 0 {
		ms, perr := strconv.ParseInt(vals[0], 10, 64)
		if perr != nil || ms < 0 {
			return 0, false
		}

		return c.cfg.retry.CapRetryAfter(time.Duration(min(ms, maxPushback.Milliseconds())) * time.Millisecond), true
	}

	if d, ok := retryInfoDelay(err); ok {
		return c.cfg.retry.CapRetryAfter(min(d, maxPushback)), true
	}

	return c.cfg.retry.Backoff(n), true
}

// recordRetry counts a resend, adds a span event to the caller's span and logs a warning.
func (c *Conn) recordRetry(ctx context.Context, cl *call, ev retryEvent) {
	retryAttempts.Get().Add(ctx, 1, c.callAttrs(cl, attribute.String("outcome", outcomeRetried)))

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRetry, trace.WithAttributes(
			attribute.Int(attrResendCount, ev.resend),
			attribute.String("titen.grpc.client.retry.reason", ev.reason),
			attribute.Float64("titen.grpc.client.retry.delay", ev.wait.Seconds())))
	}

	if log.Enabled(ctx, log.WarnLevel) {
		log.Warn(ctx, "grpc call retry", c.logFields(cl, log.Int("attempt", ev.resend), log.Str("reason", ev.reason),
			log.Dur("delay_ms", ev.wait), log.Err(ev.err))...)
	}
}

// skipRetry counts a retry that was warranted but not made (deadline or budget) and adds a span event.
func (c *Conn) skipRetry(ctx context.Context, cl *call, outcome, reason string) {
	retryAttempts.Get().Add(ctx, 1, c.callAttrs(cl, attribute.String("outcome", outcome)))

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRetrySkipped, trace.WithAttributes(
			attribute.String("outcome", outcome),
			attribute.String("titen.grpc.client.retry.reason", reason)))
	}
}

// retryInfoDelay returns the delay of a google.rpc.RetryInfo detail in err's status, the way Google APIs and
// titen's grpc/server say when to come back.
func retryInfoDelay(err error) (time.Duration, bool) {
	for _, d := range status.Convert(err).Details() {
		if ri, ok := d.(*errdetails.RetryInfo); ok && ri.GetRetryDelay() != nil {
			return max(ri.GetRetryDelay().AsDuration(), 0), true
		}
	}

	return 0, false
}
