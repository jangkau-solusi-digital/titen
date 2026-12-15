package client

import (
	"context"
	"io"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/guard"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

var _ http.RoundTripper = (*transport)(nil)

// transport is the titen chain. The layers (coalesce → limit → breaker → retry) are methods rather than separate
// RoundTrippers so they share per-call state without context values.
type transport struct {
	base      http.RoundTripper          // for CloseIdleConnections
	next      http.RoundTripper          // otelhttp → attemptTransport → base
	limiter   ratelimit.Limiter          // nil when rate limiting is off
	limitKey  func(*http.Request) string // rate-limit key, the request host by default
	hosts     *hostRegistry              // nil when both retry and breaker are off
	coalescer *coalescer                 // nil unless WithCoalescing
	life      guard.Lifecycle            // in-flight logical requests and the shutdown state
	cfg       config
	limitErrs guard.LogThrottle // at most one limiter-error log line per second
}

// RoundTrip implements http.RoundTripper. It runs one logical request through the chain; the returned body keeps
// the request's timeouts alive and ends the request (for Shutdown) when closed.
func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.life.Acquire() {
		closeReqBody(req)
		return nil, ErrClientClosed
	}

	req = t.forwardRequestID(req)

	start := time.Now()
	c := t.newCall(req)
	ctx, cancelTotal := withTimeout(req.Context(), t.cfg.totalTimeout)

	resp, cancelAttempt, err := t.coalesce(ctx, c)
	t.logCall(req.Context(), c, result{resp: resp, err: err}, time.Since(start))

	if err != nil {
		cancelAttempt()
		cancelTotal()
		t.life.Release()

		return nil, err
	}

	resp.Body = &body{
		rc:            resp.Body,
		max:           t.cfg.maxResponseBytes,
		cancelAttempt: cancelAttempt,
		cancelTotal:   cancelTotal,
		release:       t.life.Release,
	}

	return resp, nil
}

// CloseIdleConnections lets http.Client.CloseIdleConnections reach the base transport.
func (t *transport) CloseIdleConnections() {
	if ci, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		ci.CloseIdleConnections()
	}
}

// forwardRequestID copies titen.RequestID(ctx) into X-Request-Id unless the caller set the header already or
// forwarding is off. The request is cloned first: a RoundTripper must not modify the caller's request.
func (t *transport) forwardRequestID(req *http.Request) *http.Request {
	if t.cfg.requestIDOff || req.Header.Get(titen.RequestIDHeader) != "" {
		return req
	}

	id := titen.RequestID(req.Context())
	if id == "" {
		return req
	}

	clone := req.Clone(req.Context())
	clone.Header.Set(titen.RequestIDHeader, id)

	return clone
}

// newCall starts the per-call state for req.
func (t *transport) newCall(req *http.Request) *call {
	c := &call{req: req, caller: req.Context(), method: methodAttr(req.Method), route: routeOf(req)}
	if t.hosts != nil {
		c.host = t.hosts.get(req.URL)
	}

	c.peer = peerName(t.cfg, c.hostName())

	return c
}

// logCall writes one line per logical request: debug on success, error on final failure
// (transport error, breaker/rate-limit rejection, 5xx, or 429).
func (t *transport) logCall(ctx context.Context, c *call, res result, d time.Duration) {
	resp, err := res.resp, res.err
	failed := err != nil || resp.StatusCode >= http.StatusInternalServerError ||
		resp.StatusCode == http.StatusTooManyRequests

	lvl := log.DebugLevel
	if failed {
		lvl = log.ErrorLevel
	}

	if !log.Enabled(ctx, lvl) {
		return
	}

	msg := "http request"
	if failed {
		msg = "http request failed"
	}

	outcome := log.Err(err)
	if err == nil {
		outcome = log.Int("status", resp.StatusCode)
	}

	log.Level(ctx, lvl, msg, c.logFields(log.Str("url", RedactURL(c.req.URL)), log.Int("attempts", c.attempts),
		log.Dur("duration_ms", d), outcome)...)
}

// hostName is the bounded server.address of the call.
func (c *call) hostName() string {
	if c.host != nil {
		return c.host.name
	}

	return c.req.URL.Hostname()
}

// attrs is the bounded attribute set every per-call metric shares: server.address, service.peer.name,
// http.request.method and, when known, url.template, followed by extra.
func (c *call) attrs(extra ...attribute.KeyValue) metric.MeasurementOption {
	kvs := make([]attribute.KeyValue, 0, 4+len(extra))
	kvs = append(kvs,
		attribute.String("server.address", c.hostName()),
		semconv.ServicePeerName(c.peer),
		semconv.HTTPRequestMethodKey.String(c.method))
	if c.route != "" {
		kvs = append(kvs, semconv.URLTemplate(c.route))
	}

	return metric.WithAttributes(append(kvs, extra...)...)
}

// logFields returns the call's downstream, method and route template followed by extra, for a log line.
func (c *call) logFields(extra ...log.Field) []log.Field {
	fields := make([]log.Field, 0, 3+len(extra))
	fields = append(fields, log.Str("service_peer_name", c.peer), log.Str("method", c.req.Method))
	if c.route != "" {
		fields = append(fields, log.Str("url_template", c.route))
	}

	return append(fields, extra...)
}

// withTimeout is context.WithTimeout that treats d <= 0 as "no timeout".
func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, noop
	}

	return context.WithTimeout(ctx, d)
}

// noop is the cancel func of a context titen did not wrap.
func noop() {}

// closeReqBody honours the RoundTripper contract (always close the request body) on paths that never send it.
func closeReqBody(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}

// drain reads a little of a discarded body so the connection can be reused, then closes it.
func drain(rc io.ReadCloser) {
	_, _ = io.CopyN(io.Discard, rc, 64<<10)
	_ = rc.Close()
}
