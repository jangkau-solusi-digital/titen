package server

import (
	"net/http"
	"time"

	"github.com/rs/zerolog"

	"github.com/jangkau-solusi-digital/titen/log"
)

// canonicalLog emits one "request" line per request when it finishes: the request summary, the body log (when on)
// and every field the request's code added through log.Add.
func (s *stack) canonicalLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx := log.NewBag(r.Context())

		next.ServeHTTP(w, r.WithContext(ctx))

		st := stateFrom(ctx)
		status := st.w.statusCode()
		e := log.Summary(ctx, levelFor(status)).
			Str("method", methodName(r.Method)).
			Str("route", st.route).
			Str("path", r.URL.Path).
			Int("status", status).
			Dur("duration_ms", time.Since(start)).
			Int64("bytes", st.w.bytes).
			Str("client_ip", st.clientIP) // request_id comes from the request's logger (see requestID)

		if s.bodyLog != nil {
			e = s.bodyLog.appendTo(e, r, st)
		}

		log.AppendBag(ctx, e).Msg("request")
	})
}

// levelFor maps a status to the line's level: info, warn for 4xx, error for 5xx.
func levelFor(status int) zerolog.Level {
	switch {
	case status >= http.StatusInternalServerError:
		return zerolog.ErrorLevel
	case status >= http.StatusBadRequest:
		return zerolog.WarnLevel
	default:
		return zerolog.InfoLevel
	}
}
