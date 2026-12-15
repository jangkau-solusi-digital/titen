package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// maxRetryAfterHeader caps a parsed Retry-After before MaxRetryAfter applies, so absurd values can't overflow.
const maxRetryAfterHeader = time.Hour

// DefaultRetryStatuses are the response codes retried by default (see WithRetryStatuses). 500 is not among them:
// the server may have done the work.
func DefaultRetryStatuses() []int {
	return []int{
		http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	}
}

// retry is the retry layer. It returns the response of the last attempt and the cancel func of that attempt's
// context, which the caller runs when the body is closed.
func (t *transport) retry(ctx context.Context, c *call) (*http.Response, context.CancelFunc, error) {
	maxAttempts := t.attemptLimit(c)
	req := c.req

	for attempt := 0; ; attempt++ {
		resp, cancel, err := t.attempt(ctx, c, req, attempt)
		if attempt+1 >= maxAttempts {
			return resp, cancel, err
		}

		next, wait, ok := t.prepareRetry(ctx, c, attempt, result{resp: resp, err: err})
		if !ok {
			return resp, cancel, err
		}

		if resp != nil {
			drain(resp.Body)
		}
		cancel()

		if !retry.Sleep(ctx, wait) {
			closeReqBody(next)
			return nil, noop, ctx.Err()
		}

		req = next
	}
}

// attemptLimit returns how many attempts the call may make, and counts the call in the host's retry budget.
func (t *transport) attemptLimit(c *call) int {
	if t.cfg.retryOff {
		return 1
	}

	if c.host != nil {
		c.host.budget.Request()
	}

	if !replayable(c.req) {
		return 1
	}

	return t.cfg.retry.MaxAttempts
}

// attempt sends req once, under the per-attempt timeout.
func (t *transport) attempt(ctx context.Context, c *call, req *http.Request, n int) (*http.Response, context.CancelFunc, error) {
	actx, cancel := withTimeout(ctx, t.cfg.attemptTimeout)
	actx = context.WithValue(actx, attemptKey{}, attemptInfo{peer: c.peer, resend: n})

	c.attempts = n + 1
	resp, err := t.next.RoundTrip(req.WithContext(actx))

	return resp, cancel, err
}

// prepareRetry decides whether attempt's result is worth another try. When it is, it returns the next request
// (body rewound) and how long to wait first, and records the retry; otherwise ok is false and the caller returns
// this attempt's result.
func (t *transport) prepareRetry(
	ctx context.Context, c *call, attempt int, res result,
) (next *http.Request, wait time.Duration, ok bool) {
	reason := retryReason(ctx, t.cfg.retryStatuses, res.resp, res.err)
	if reason == "" {
		return nil, 0, false
	}

	wait = retryDelay(&t.cfg.retry, attempt, responseHeader(res.resp))
	if retry.PastDeadline(ctx, wait) {
		t.skipRetry(ctx, c, outcomeDeadline, reason)
		return nil, 0, false
	}
	if c.host != nil && !c.host.budget.AllowRetry() {
		t.skipRetry(ctx, c, outcomeBudgetExhausted, reason)
		return nil, 0, false
	}

	next, ok = rewind(ctx, c.req)
	if !ok {
		return nil, 0, false
	}

	t.recordRetry(ctx, c, retryEvent{err: res.err, reason: reason, wait: wait, resend: attempt + 1})

	return next, wait, true
}

// recordRetry counts a resend, adds a span event to the caller's span and logs a warning.
func (t *transport) recordRetry(ctx context.Context, c *call, ev retryEvent) {
	countRetry(ctx, c, outcomeRetried)

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRetry, trace.WithAttributes(
			semconv.HTTPRequestResendCount(ev.resend),
			attribute.String("titen.http.client.retry.reason", ev.reason),
			attribute.Float64("titen.http.client.retry.delay", ev.wait.Seconds())))
	}

	if log.Enabled(ctx, log.WarnLevel) {
		log.Warn(ctx, "http request retry", c.logFields(log.Str("url", RedactURL(c.req.URL)),
			log.Int("attempt", ev.resend), log.Str("reason", ev.reason), log.Dur("delay_ms", ev.wait), log.Err(ev.err))...)
	}
}

// skipRetry counts a retry that was warranted but not made (deadline or budget) and adds a span event.
func (t *transport) skipRetry(ctx context.Context, c *call, outcome, reason string) {
	countRetry(ctx, c, outcome)

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRetrySkipped, trace.WithAttributes(
			attribute.String("outcome", outcome),
			attribute.String("titen.http.client.retry.reason", reason)))
	}
}

// retryReason returns why the attempt should be retried, or "" when it should not.
// ctx is the call context (total timeout); when it is done, retrying is pointless.
func retryReason(ctx context.Context, statuses []int, resp *http.Response, err error) string {
	if err == nil {
		if slices.Contains(statuses, resp.StatusCode) {
			return strconv.Itoa(resp.StatusCode)
		}

		return ""
	}

	switch {
	case ctx.Err() != nil, permanent(err):
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return reasonTimeout // the per-attempt timeout fired
	default:
		return reasonConnection
	}
}

// retryDelay returns how long to wait before retry number attempt+1 (attempt counts from 0): the server's
// Retry-After (capped at MaxRetryAfter) when h has one, else rc's full-jitter backoff. h is the response header
// (nil after a connection error).
func retryDelay(rc *retry.Config, attempt int, h http.Header) time.Duration {
	if d, ok := retryAfter(h.Get("Retry-After"), time.Now()); ok {
		return rc.CapRetryAfter(d)
	}

	return rc.Backoff(attempt)
}

// countRetry adds one retry decision to titen.http.client.retry.attempts.
func countRetry(ctx context.Context, c *call, outcome string) {
	retryAttempts.Get().Add(ctx, 1, c.attrs(attribute.String("outcome", outcome)))
}

// replayable reports whether req may be sent more than once.
func replayable(req *http.Request) bool {
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace, http.MethodPut, http.MethodDelete, "":
	default:
		if req.Header.Get(IdempotencyKeyHeader) == "" {
			return false
		}
	}

	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

// rewind returns a copy of orig bound to ctx with a fresh body, ready to be sent again.
func rewind(ctx context.Context, orig *http.Request) (*http.Request, bool) {
	next := orig.WithContext(ctx)
	if orig.GetBody == nil || orig.Body == nil || orig.Body == http.NoBody {
		return next, true
	}

	b, err := orig.GetBody()
	if err != nil {
		return nil, false
	}
	next.Body = b

	return next, true
}

// permanent reports transport errors that a retry cannot fix.
func permanent(err error) bool {
	var (
		certErr    *tls.CertificateVerificationError
		unknownCA  x509.UnknownAuthorityError
		hostErr    x509.HostnameError
		invalidErr x509.CertificateInvalidError
	)

	return errors.Is(err, context.Canceled) ||
		errors.As(err, &certErr) ||
		errors.As(err, &unknownCA) ||
		errors.As(err, &hostErr) ||
		errors.As(err, &invalidErr)
}

// responseHeader returns resp's header, or nil when there is no response.
func responseHeader(resp *http.Response) http.Header {
	if resp == nil {
		return nil
	}

	return resp.Header
}

// retryAfter parses a Retry-After value: delay-seconds or an HTTP-date.
func retryAfter(v string, now time.Time) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}

	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs < 0 {
			return 0, false
		}

		secs = min(secs, int64(maxRetryAfterHeader/time.Second))

		return time.Duration(secs) * time.Second, true
	}

	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0), true
	}

	return 0, false
}
