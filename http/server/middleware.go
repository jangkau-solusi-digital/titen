package server

import (
	"context"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/internal/bulkhead"
	"github.com/jangkau-solusi-digital/titen/internal/clientip"
)

// stack is the configured middleware chain; wrap applies it to a handler.
type stack struct {
	cfg        *config
	cors       *corsPolicy
	bodyLog    *bodyLogger
	bulkhead   *bulkhead.Bulkhead
	secHeaders []headerKV
	hsts       []string
}

// Middleware returns titen's server middleware as a plain net/http middleware, configured by the same options as
// New. New applies it already; use it to serve a handler with your own http.Server, or from framework adapters.
// The order, outermost first: request ID, OpenTelemetry (otelhttp), canonical log line, recovery, security
// headers, CORS, body limit, body capture (with body logging), request deadline, in-flight limit (bulkhead),
// optional rate limit.
//
// Build it after titen.Setup: otelhttp binds its instruments to the meter provider installed at that moment.
func Middleware(opts ...Option) func(http.Handler) http.Handler {
	cfg := newConfig(opts)
	return newStack(&cfg).wrap
}

func newStack(cfg *config) *stack {
	s := &stack{
		cfg:        cfg,
		bulkhead:   bulkhead.New(cfg.maxInFlight),
		secHeaders: buildSecurityHeaders(cfg.headerOverrides),
		hsts:       buildHSTS(cfg.headerOverrides),
	}

	if cfg.cors != nil {
		s.cors = newCORSPolicy(*cfg.cors)
	}

	if cfg.bodyLog != nil {
		s.bodyLog = newBodyLogger(*cfg.bodyLog)
	}

	return s
}

// wrap builds the chain from the inside out, so the last layer added is the first to run.
func (s *stack) wrap(h http.Handler) http.Handler {
	next := routeCapture(h)
	if s.cfg.limiter != nil {
		next = s.rateLimit(next)
	}

	next = s.limitInFlight(next)
	next = s.deadline(next)
	if s.bodyLog != nil {
		next = s.captureBodies(next)
	}

	next = s.bodyLimit(next)
	if s.cors != nil {
		next = s.cors.middleware(next)
	}

	next = s.securityHeaders(next)
	next = recoverPanic(next)
	next = s.canonicalLog(next)
	next = otelLayer(next)
	next = s.requestID(next)

	return s.entry(next)
}

// entry creates the request state, resolves the client IP and installs the outer panic recovery.
func (s *stack) entry(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := &reqState{
			errorWriter: s.cfg.errorWriter,
			clientIP: clientip.Resolve(r.RemoteAddr, s.cfg.trusted, func() []string {
				return r.Header.Values("X-Forwarded-For")
			}),
		}
		rw := &responseWriter{ResponseWriter: w, st: st}
		st.w = rw

		// Always overwritten, so frameworks reading it (gin's TrustedPlatform) see the trusted IP, never a spoof.
		r.Header.Set(ClientIPHeader, st.clientIP)
		r = r.WithContext(context.WithValue(r.Context(), stateKey{}, st))

		defer recoverOuter(rw, r)
		next.ServeHTTP(rw, r)
	})
}

// otelLayer runs otelhttp (span, semconv metrics, _OTHER for unknown methods). Inside the span it records the
// request ID and the trusted client IP (otelhttp reads X-Forwarded-For blindly) and sets X-Trace-Id, and after the
// handler sets Pattern so otelhttp names the span "{method} {route}" and puts http.route on the metrics.
func otelLayer(next http.Handler) http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		st := stateFrom(ctx)
		st.spanCtx = ctx

		span := trace.SpanFromContext(ctx)
		span.SetAttributes(semconv.ClientAddress(st.clientIP), attribute.String(RequestIDAttr, st.requestID))
		if sc := span.SpanContext(); sc.IsValid() {
			w.Header().Set(TraceIDHeader, sc.TraceID().String())
		}

		next.ServeHTTP(w, r)

		if st.route != "" {
			r.Pattern = st.route // r is otelhttp's request: it reads Pattern after we return
			span.SetAttributes(semconv.HTTPRoute(st.route))
		}
	})

	return otelhttp.NewHandler(inner, "")
}

// methodName bounds the method like semconv does: unknown methods become _OTHER.
func methodName(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return m
	}

	return "_OTHER"
}
