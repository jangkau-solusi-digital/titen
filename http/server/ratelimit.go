package server

import (
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/log"
)

var rateLimitErrors = otelx.Int64Counter(ScopeName, "titen.ratelimit.errors",
	metric.WithDescription("Rate limiter calls that failed (for example the shared store was unreachable)."),
	metric.WithUnit("{error}"))

// rateLimit asks the limiter about every request, keyed by WithRateLimitKey (the client IP by default). Excess
// requests get 429 with the limiter's Retry-After. When the limiter fails the request goes through (fail open) unless
// WithRateLimitFailClosed is set; either way the error is counted and lands on the canonical log line.
func (s *stack) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := s.cfg.rateKey(r)
		if key == "" {
			next.ServeHTTP(w, r)
			return
		}

		res, err := s.cfg.limiter.Allow(r.Context(), key)

		switch {
		case err != nil && s.cfg.rateFailClosed:
			s.recordLimiterError(r, err)
			reject(w, r, http.StatusServiceUnavailable, ReasonRateLimitUnavailable, "rate limiter unavailable", 1)
		case err != nil:
			s.recordLimiterError(r, err)
			next.ServeHTTP(w, r)
		case !res.Allowed:
			reject(w, r, http.StatusTooManyRequests, ReasonRateLimit, "rate limit exceeded", res.RetryAfterSeconds())
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// recordLimiterError counts a limiter failure and puts it on the canonical log line, so an outage of the shared
// store shows up once per request instead of as a second log line per request.
func (s *stack) recordLimiterError(r *http.Request, err error) {
	mode := "open"
	if s.cfg.rateFailClosed {
		mode = "closed"
	}

	rateLimitErrors.Get().Add(r.Context(), 1, metric.WithAttributes(attribute.String("titen.fail_mode", mode)))
	log.Add(r.Context(), log.NamedErr("rate_limit_error", err))
}

// clientIPKey is the default rate-limit key: the client IP the server trusts.
func clientIPKey(r *http.Request) string { return ClientIP(r.Context()) }
