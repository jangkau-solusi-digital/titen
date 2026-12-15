package client

import (
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
)

var _ http.RoundTripper = attemptTransport{}

// attemptKey carries attemptInfo to attemptTransport (below otelhttp).
type attemptKey struct{}

// attemptInfo is what the attempt layer needs from the call.
type attemptInfo struct {
	peer   string // service.peer.name
	resend int    // http.request.resend_count: 0 for the first attempt
}

// attemptTransport sits under otelhttp, so the attempt's CLIENT span and otelhttp's labeler are in the request
// context. It adds service.peer.name and url.template to the span and to http.client.request.duration, sets
// http.request.resend_count, replaces otelhttp's url.full with a redacted one, and honours KeepHeader.
type attemptTransport struct {
	next http.RoundTripper
}

// RoundTrip implements http.RoundTripper for one attempt.
func (a attemptTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := r.Context()
	annotateAttempt(r)

	resp, err := a.next.RoundTrip(r)
	if err == nil && resp.Header.Get(titen.KeepHeader) == "1" {
		titen.KeepTrace(ctx)
	}

	return resp, err
}

// annotateAttempt labels the attempt's metric point and adds the call's attributes to its span.
func annotateAttempt(r *http.Request) {
	ctx := r.Context()
	info, _ := ctx.Value(attemptKey{}).(attemptInfo)

	attrs := callAttributes(r, info)
	if labeler, ok := otelhttp.ClientLabelerFromContext(ctx); ok {
		labeler.Add(attrs...)
	}

	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}

	span.SetAttributes(attrs...)
	if info.resend > 0 {
		span.SetAttributes(semconv.HTTPRequestResendCount(info.resend))
	}
	if r.URL.RawQuery != "" || r.URL.User != nil {
		span.SetAttributes(semconv.URLFull(RedactURL(r.URL)))
	}
}

// callAttributes are the bounded attributes titen adds to otelhttp's span and metric: service.peer.name and,
// when the caller set one with WithRoute, url.template.
func callAttributes(r *http.Request, info attemptInfo) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, 2)
	if info.peer != "" {
		attrs = append(attrs, semconv.ServicePeerName(info.peer))
	}
	if route := routeOf(r); route != "" {
		attrs = append(attrs, semconv.URLTemplate(route))
	}

	return attrs
}
