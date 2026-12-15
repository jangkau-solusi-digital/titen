package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/log"
)

// overloadedRetryDelay is the retry delay suggested to callers shed by the bulkhead.
const overloadedRetryDelay = time.Second

var (
	rejected = otelx.Int64Counter(ScopeName, "titen.grpc.server.rejected",
		metric.WithDescription("Calls rejected by the server's protections before or instead of the handler."),
		metric.WithUnit("{call}"))

	rateLimitErrors = otelx.Int64Counter(ScopeName, "titen.ratelimit.errors",
		metric.WithDescription("Rate limiter calls that failed (for example the shared store was unreachable)."),
		metric.WithUnit("{error}"))
)

// rejection is a call the server refuses before the handler: the status the caller gets, the reason counted on
// titen.grpc.server.rejected, and when the caller may try again.
type rejection struct {
	reason     string
	msg        string
	retryAfter time.Duration
	code       codes.Code
}

// protect runs the deadline, the bulkhead and the rate limit, in that order, around the handler.
func (c *chain) protect(ctx context.Context, st *rpcState, handler func(context.Context) error) error {
	ctx, cancel, own := c.deadline(ctx, st)
	defer cancel()

	err := c.limitInFlight(ctx, func(ctx context.Context) error {
		return c.rateLimit(ctx, st, handler)
	})

	if own && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		countRejected(ctx, reasonTimeout)
	}

	return err
}

// deadline gives unary calls the request timeout unless the caller's deadline is sooner. It reports whether the
// deadline is the server's own, so expiries the server caused are counted. Streams get none.
func (c *chain) deadline(ctx context.Context, st *rpcState) (context.Context, context.CancelFunc, bool) {
	if st.stream {
		return ctx, func() {}, false
	}

	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= c.cfg.requestTimeout {
		return ctx, func() {}, false
	}

	ctx, cancel := context.WithTimeout(ctx, c.cfg.requestTimeout)

	return ctx, cancel, true
}

// limitInFlight caps calls in flight; when full, a call waits at most 20ms (bulkhead.MaxWait) and is then shed with
// codes.Unavailable, which clients may retry against another replica.
func (c *chain) limitInFlight(ctx context.Context, next func(context.Context) error) error {
	c.bulkhead.ReportActive(ScopeName, "titen.grpc.server.active_calls", "Calls holding an in-flight slot.")

	if !c.bulkhead.Acquire(ctx) {
		return reject(ctx, rejection{
			code: codes.Unavailable, reason: reasonOverloaded, msg: "server overloaded", retryAfter: overloadedRetryDelay,
		})
	}
	defer c.bulkhead.Release()

	return next(ctx)
}

// rateLimit asks the limiter about every call, keyed by WithRateLimitKey (the client IP by default). Excess calls
// fail with ResourceExhausted and the limiter's retry delay. When the limiter fails the call goes through (fail open)
// unless WithRateLimitFailClosed is set; either way the error is counted and lands on the canonical log line.
func (c *chain) rateLimit(ctx context.Context, st *rpcState, next func(context.Context) error) error {
	if c.cfg.limiter == nil {
		return next(ctx)
	}

	key := c.cfg.rateKey(ctx, st.fullMethod)
	if key == "" {
		return next(ctx)
	}

	res, err := c.cfg.limiter.Allow(ctx, key)

	switch {
	case err != nil && c.cfg.rateFailClosed:
		c.recordLimiterError(ctx, err)
		return reject(ctx, rejection{
			code: codes.Unavailable, reason: reasonRateLimitErr, msg: "rate limiter unavailable", retryAfter: overloadedRetryDelay,
		})
	case err != nil:
		c.recordLimiterError(ctx, err)
		return next(ctx)
	case !res.Allowed:
		return reject(ctx, rejection{
			code: codes.ResourceExhausted, reason: reasonRateLimit, msg: "rate limit exceeded", retryAfter: res.RetryAfter,
		})
	default:
		return next(ctx)
	}
}

// recordLimiterError counts a limiter failure and puts it on the canonical log line, so an outage of the shared
// store shows up once per call instead of as a second log line per call.
func (c *chain) recordLimiterError(ctx context.Context, err error) {
	mode := "open"
	if c.cfg.rateFailClosed {
		mode = "closed"
	}

	rateLimitErrors.Get().Add(ctx, 1, metric.WithAttributes(attribute.String("titen.fail_mode", mode)))
	log.Add(ctx, log.NamedErr("rate_limit_error", err))
}

// recovered runs next and turns a panic into codes.Internal (never echoing the panic value), logs it with the stack
// and records it on the server span as an exception.
func recovered(ctx context.Context, next func(context.Context) error) (err error) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}

		stack := debug.Stack()
		perr := fmt.Errorf("panic: %v", v)

		span := trace.SpanFromContext(ctx)
		span.RecordError(perr, trace.WithAttributes(semconv.ExceptionStacktrace(string(stack))))
		span.SetStatus(otelcodes.Error, "panic")
		log.Error(ctx, "panic recovered", log.Err(perr), log.Str("stack", string(stack)))

		err = status.Error(codes.Internal, "internal error")
	}()

	return next(ctx)
}

// recoverOuter is the last line of defence: it catches panics from the outer layers themselves (handler panics are
// recovered further in, so the log line and the span see codes.Internal).
func recoverOuter(ctx context.Context, err *error) {
	v := recover()
	if v == nil {
		return
	}

	log.Error(ctx, "panic recovered", log.Str("panic", fmt.Sprint(v)), log.Str("stack", string(debug.Stack())))
	*err = status.Error(codes.Internal, "internal error")
}

// reject fails a call the server refused to handle, with a RetryInfo detail telling the caller when to try again.
func reject(ctx context.Context, r rejection) error {
	countRejected(ctx, r.reason)

	st := status.New(r.code, r.msg)
	if withInfo, err := st.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(r.retryAfter)}); err == nil {
		st = withInfo
	}

	return st.Err()
}

func countRejected(ctx context.Context, reason string) {
	rejected.Get().Add(ctx, 1, metric.WithAttributes(attribute.String("titen.reason", reason)))
}
