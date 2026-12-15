package server

import (
	"net/http"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/reqid"
	"github.com/jangkau-solusi-digital/titen/log"
)

// requestID accepts a well-formed incoming X-Request-Id (1 to 128 of [A-Za-z0-9._:-], so it can't inject anything
// into logs, headers or the JSON error body) and otherwise generates one (a UUIDv7 by default: time ordered, so IDs
// sort by arrival and index well). The ID is echoed on the response, stored in the context for titen.RequestID (and
// so forwarded downstream by titen/http/client), added to every log line of the request, and put on the span by
// otelLayer.
func (s *stack) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := reqid.Resolve(r.Header.Get(RequestIDHeader), s.cfg.newRequestID)

		stateFrom(r.Context()).requestID = id
		w.Header().Set(RequestIDHeader, id)

		ctx := titen.WithRequestID(r.Context(), id)
		logger := log.Ctx(ctx).With().Str("request_id", id).Logger()

		next.ServeHTTP(w, r.WithContext(logger.WithContext(ctx)))
	})
}
