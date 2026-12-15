package client

import (
	"context"
	"errors"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
)

// errServerStatus is the failure reported to the breaker for a 5xx response.
var errServerStatus = errors.New("http client: server error status")

// breaker is the circuit-breaker layer: it rejects calls to an open host and reports each call's final outcome.
// The breaker sees each logical request once, after retries. Only connection errors, timeouts and 5xx responses
// count as failures; 4xx responses are successes and a request cancelled by its caller is not counted.
func (t *transport) breaker(ctx context.Context, c *call) (*http.Response, context.CancelFunc, error) {
	if c.host == nil || c.host.breaker == nil {
		return t.retry(ctx, c)
	}

	done, err := c.host.breaker.Allow()
	if err != nil {
		t.recordRejection(ctx, c)
		closeReqBody(c.req)

		return nil, noop, errs.Wrap(err, "http client")
	}

	resp, cancel, err := t.retry(ctx, c)
	done(breakerOutcome(c.caller.Err() != nil, resp, err))

	return resp, cancel, err
}

// recordRejection counts a breaker rejection and adds a span event to the caller's span.
func (t *transport) recordRejection(ctx context.Context, c *call) {
	breakerRejections.Get().Add(ctx, 1, c.attrs())

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventRejected, trace.WithAttributes(
			attribute.String("server.address", c.host.name),
			semconv.ServicePeerName(c.peer),
			attribute.String("titen.http.client.breaker.state", c.host.breaker.State().String())))
	}
}

// newHostBreaker builds the breaker for a host. ctx is used for state-change metrics and logs, which happen inside
// whichever request observes the change.
func newHostBreaker(ctx context.Context, cfg breaker.Config, h *host) *breaker.Breaker {
	b := breaker.New(h.name, cfg, func(from, to breaker.State) {
		breakerState.Get().Record(ctx, int64(to), h.attrs)
		log.Warn(ctx, "http client circuit breaker state changed", log.Str("service_peer_name", h.peer),
			log.Str("server_address", h.name), log.Str("from", from.String()), log.Str("to", to.String()))
	})
	breakerState.Get().Record(ctx, int64(breaker.Closed), h.attrs)

	return b
}

// breakerOutcome maps a logical request's result to what the breaker should count.
// callerDone reports that the request's own context ended (cancelled or past the caller's deadline).
func breakerOutcome(callerDone bool, resp *http.Response, err error) error {
	switch {
	case err != nil && callerDone:
		return breaker.ErrExcluded // the caller gave up; says nothing about the host
	case err != nil:
		return err
	case resp.StatusCode >= http.StatusInternalServerError:
		return errServerStatus
	}

	return nil
}
