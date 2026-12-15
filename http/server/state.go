package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/jangkau-solusi-digital/titen"
)

// Instrumented reports whether ctx belongs to a request that already went through the titen middleware stack.
// Framework adapters use it to avoid instrumenting a request twice.
func Instrumented(ctx context.Context) bool { return stateFrom(ctx) != nil }

// SetRoute records the route template (e.g. "/orders/:id") of the current request. The server span is named
// "{method} {route}", and http.route is set on the span, the metrics and the canonical log line.
// net/http ServeMux patterns are picked up automatically; routers like gin call it from their middleware.
// It must be called from the goroutine serving the request.
func SetRoute(ctx context.Context, route string) {
	if st := stateFrom(ctx); st != nil && route != "" {
		st.route = route
	}
}

// RequestID returns the current request's ID ("" outside the middleware). It is the same as titen.RequestID,
// which other modules use (titen/http/client forwards it downstream as X-Request-Id).
func RequestID(ctx context.Context) string { return titen.RequestID(ctx) }

// ClientIP returns the client IP of the current request, honouring X-Forwarded-For only from trusted proxies.
func ClientIP(ctx context.Context) string {
	if st := stateFrom(ctx); st != nil {
		return st.clientIP
	}

	return ""
}

func stateFrom(ctx context.Context) *reqState {
	st, _ := ctx.Value(stateKey{}).(*reqState)
	return st
}

// routeCapture picks up the pattern a net/http ServeMux matched: the mux sets Pattern on the request it was given.
func routeCapture(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer captureRoute(r) // deferred: a panicking handler still gets its route on the span and log line
		h.ServeHTTP(w, r)
	})
}

func captureRoute(r *http.Request) {
	if r.Pattern == "" {
		return
	}

	if st := stateFrom(r.Context()); st != nil && st.route == "" {
		st.route = routeFromPattern(r.Pattern)
	}
}

// routeFromPattern turns a ServeMux pattern ("GET example.com/orders/{id}") into a route ("/orders/{id}").
func routeFromPattern(p string) string {
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[i:]
	}

	return ""
}
