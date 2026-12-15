package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

var rejected = otelx.Int64Counter(ScopeName, "titen.http.server.rejected",
	metric.WithDescription("Requests rejected by the server's protections before or instead of the handler."),
	metric.WithUnit("{request}"))

// bodyLimit rejects a declared Content-Length over the limit with 413 up front and caps undeclared (chunked) bodies
// with http.MaxBytesReader, whose *http.MaxBytesError handlers should map to 413.
func (s *stack) bodyLimit(next http.Handler) http.Handler {
	limit := s.cfg.maxBodyBytes

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > limit {
			countRejected(r.Context(), reasonBodyLimit)
			w.Header().Set("Connection", "close")
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")

			return
		}

		if r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}

		next.ServeHTTP(w, r)
	})
}

// deadline puts a deadline on the request context. There is no extra goroutine, so the handler never races a
// timeout writer and its panics still reach recovery. A handler that gives up when ctx expires and writes nothing
// gets 503.
func (s *stack) deadline(next http.Handler) http.Handler {
	d := s.cfg.requestTimeout

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()

		next.ServeHTTP(w, r.WithContext(ctx))

		if st := stateFrom(ctx); !st.w.wroteHeader && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			countRejected(ctx, reasonTimeout)
			writeError(w, http.StatusServiceUnavailable, "request timed out")
		}
	})
}

// limitInFlight caps in-flight requests; when full, a request waits at most 20ms (bulkhead.MaxWait) and is then
// shed with 503 + Retry-After.
func (s *stack) limitInFlight(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// http.server.active_requests (semconv), registered on the first request, so a stack that never serves
		// (titen/http/gin's fallback stack behind http/server) reports nothing.
		s.bulkhead.ReportActive(ScopeName, "http.server.active_requests", "Number of active HTTP server requests.")

		if !s.bulkhead.Acquire(r.Context()) {
			reject(w, r, http.StatusServiceUnavailable, reasonOverloaded, "server overloaded", 1)
			return
		}
		defer s.bulkhead.Release()

		next.ServeHTTP(w, r)
	})
}

// reject answers a request the server refused to handle, with Retry-After and the standard JSON error body.
func reject(w http.ResponseWriter, r *http.Request, code int, reason, msg string, retryAfterSeconds int) {
	countRejected(r.Context(), reason)
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
	writeError(w, code, msg)
}

func countRejected(ctx context.Context, reason string) {
	rejected.Get().Add(ctx, 1, metric.WithAttributes(attribute.String("titen.reason", reason)))
}
