package client

import (
	"net/http"
	"time"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// WithBreaker overrides the per-host circuit breaker settings. Zero fields keep their defaults (see
// breaker.Config: open at ≥ 50% failures over ≥ 20 requests in 10s, half-open after 30s with 3 probes).
// Only connection errors, timeouts and 5xx responses count as failures.
func WithBreaker(bc breaker.Config) Option {
	return func(c *config) {
		c.breaker = bc
		c.breakerOff = false
	}
}

// WithCoalescing turns on request coalescing (off by default): identical GET and HEAD requests without a body
// that are in flight at the same time share one upstream request, and every caller gets its own copy of the
// response. Requests are identical when method, full URL and the response-varying headers match (see
// CoalesceConfig). Use it for hot, read-only lookups (config, prices, profiles) where a burst of the same call
// would otherwise hit the downstream N times. Zero fields of cc keep their defaults.
func WithCoalescing(cc CoalesceConfig) Option {
	return func(c *config) { c.coalesce = &cc }
}

// WithMaxResponseBytes limits how many bytes of a response body can be read (default 10 MiB); reading beyond it
// returns ErrResponseTooLarge. Zero keeps the default, a negative value disables the limit.
func WithMaxResponseBytes(n int64) Option {
	return func(c *config) { c.maxResponseBytes = n }
}

// WithName names the downstream service this client talks to, for example "payments". It's recorded as
// service.peer.name on every span and metric of the client, so dashboards and alerts read "payments" instead of
// a hostname. Build one client per downstream and name each one. Without a name, service.peer.name is the
// request host (the same bounded value as server.address).
func WithName(name string) Option {
	return func(c *config) { c.name = name }
}

// WithRateLimit limits the client to rps requests per second per key (default key: the request host), with bursts
// of up to burst requests (burst <= 0 means 1). Off by default; rps <= 0 turns it off.
//
// The limiter lives in this process: with 5 replicas the downstream sees up to 5 × rps. Use WithRateLimiter with a
// shared store when the quota must hold across the fleet. The last of WithRateLimit and WithRateLimiter wins.
func WithRateLimit(rps float64, burst int) Option {
	return func(c *config) {
		c.limiter = nil
		c.rateLimit = ratelimit.Limit{}
		if rps > 0 {
			c.rateLimit = ratelimit.PerSecond(rps, max(burst, 1))
		}
	}
}

// WithRateLimitFailClosed makes a limiter error fail the request with an error wrapping ErrRateLimited and the
// limiter's error. By default the client fails open: the error is logged and counted and the request goes out,
// because a broken limiter store should not take the whole integration down.
func WithRateLimitFailClosed() Option {
	return func(c *config) { c.rateLimitFailClosed = true }
}

// WithRateLimitKey sets the key requests are limited by (default: the request host, req.URL.Host, so every replica
// shares one quota per downstream). Use it for per-tenant quotas, for example:
//
//	client.WithRateLimitKey(func(r *http.Request) string {
//		return r.URL.Host + "|" + tenant.FromContext(r.Context())
//	})
//
// Keep the key space bounded: every distinct key is a bucket in the limiter.
func WithRateLimitKey(key func(*http.Request) string) Option {
	return func(c *config) { c.rateLimitKey = key }
}

// WithRateLimiter limits requests with l, for example a Redis/Valkey limiter from github.com/jangkau-solusi-digital/titen/db/redis
// so the quota holds across replicas. When l has no slot, the request waits for Result.RetryAfter and asks again,
// until its deadline; see WithRateLimitKey for the key and WithRateLimitFailClosed for limiter errors.
// The last of WithRateLimit and WithRateLimiter wins; nil turns rate limiting off.
func WithRateLimiter(l ratelimit.Limiter) Option {
	return func(c *config) {
		c.limiter = l
		c.rateLimit = ratelimit.Limit{}
	}
}

// WithRetry overrides the retry policy. Zero fields keep their defaults (see retry.Config: 3 attempts, 100ms→2s
// full-jitter backoff, Retry-After capped at 10s, a per-host budget of 10 + 20% of requests per 10s).
//
// Only requests that are safe to send twice are retried: idempotent methods (GET, HEAD, OPTIONS, TRACE, PUT,
// DELETE) or any request carrying an Idempotency-Key header, and only when the body can be replayed (no body, or
// http.Request.GetBody set, which http.NewRequest does for bytes/strings readers).
func WithRetry(rc retry.Config) Option {
	return func(c *config) {
		c.retry = rc
		c.retryOff = false
	}
}

// WithRetryStatuses sets the response codes that are retried (default DefaultRetryStatuses: 429, 502, 503, 504).
// 500 is not retried by default because the server may have done the work; add it here to retry it. No codes
// keeps the default.
func WithRetryStatuses(codes ...int) Option {
	return func(c *config) { c.retryStatuses = codes }
}

// WithShutdownTimeout bounds how long Shutdown (and ShutdownTransport) waits for in-flight requests before it
// closes idle connections and reports the requests still running (default 5s). A sooner ctx deadline wins.
// A value <= 0 keeps the default.
func WithShutdownTimeout(d time.Duration) Option {
	return func(c *config) { c.shutdownTimeout = d }
}

// WithTimeout sets the per-attempt and total timeouts (defaults 5s and 15s). The per-attempt timeout also bounds
// reading the final response body. A zero value keeps the default, a negative value disables that timeout
// (for example for large downloads). A sooner context deadline always wins.
func WithTimeout(attempt, total time.Duration) Option {
	return func(c *config) {
		c.attemptTimeout = attempt
		c.totalTimeout = total
	}
}

// WithTransport replaces the base transport (default: BaseTransport()). The titen layers wrap it.
func WithTransport(base http.RoundTripper) Option {
	return func(c *config) { c.base = base }
}

// WithoutBreaker disables the per-host circuit breaker.
func WithoutBreaker() Option {
	return func(c *config) { c.breakerOff = true }
}

// WithoutRequestIDForwarding stops copying the request ID from the context (titen.RequestID) into the
// X-Request-Id header of outgoing requests. Forwarding is on by default so one ID follows a request across services.
func WithoutRequestIDForwarding() Option {
	return func(c *config) { c.requestIDOff = true }
}

// WithoutRetry disables retries: every request gets exactly one attempt.
func WithoutRetry() Option {
	return func(c *config) { c.retryOff = true }
}

// newConfig applies opts and fills in the defaults for everything left at zero.
func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}

	if c.attemptTimeout == 0 {
		c.attemptTimeout = DefaultAttemptTimeout
	}
	if c.totalTimeout == 0 {
		c.totalTimeout = DefaultTotalTimeout
	}
	if c.shutdownTimeout <= 0 {
		c.shutdownTimeout = DefaultShutdownTimeout
	}
	if c.maxResponseBytes == 0 {
		c.maxResponseBytes = DefaultMaxResponseBytes
	}

	if len(c.retryStatuses) == 0 {
		c.retryStatuses = DefaultRetryStatuses()
	}

	c.retry = c.retry.WithDefaults()
	c.breaker = c.breaker.WithDefaults()

	return c
}
