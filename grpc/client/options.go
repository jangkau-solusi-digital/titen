package grpcclient

import (
	"context"
	"slices"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// DefaultRetryCodes are the status codes retried by default (see WithRetryCodes): Unavailable (the server or the
// connection is down) and ResourceExhausted (the server shed load). Calls that hit the per-attempt timeout are
// retried too. Internal and Unknown are not: the server may already have done the work.
func DefaultRetryCodes() []codes.Code {
	return []codes.Code{codes.Unavailable, codes.ResourceExhausted}
}

// WithBreaker overrides the circuit breaker settings. Zero fields keep their defaults (see breaker.Config: open at
// ≥ 50% failures over ≥ 20 calls in 10s, half-open after 30s with 3 probes). Only Unavailable, Internal, Unknown,
// DataLoss and DeadlineExceeded count as failures, and never a call its caller cancelled.
func WithBreaker(bc breaker.Config) Option {
	return func(c *config) {
		c.breaker = bc
		c.breakerOff = false
	}
}

// WithDialOption adds raw grpc.DialOptions, applied after titen's (escape hatch: authority, custom resolvers,
// per-RPC credentials, ...). Don't add retries through a service config here: titen already retries.
func WithDialOption(opts ...grpc.DialOption) Option {
	return func(c *config) { c.dialOpts = append(c.dialOpts, opts...) }
}

// WithIdempotentMethods marks methods as safe to retry, by full name ("/orders.v1.Orders/GetOrder"). Use it when
// the proto doesn't declare option idempotency_level for them.
func WithIdempotentMethods(methods ...string) Option {
	return func(c *config) {
		if c.idempotent == nil {
			c.idempotent = make(map[string]bool, len(methods))
		}

		for _, m := range methods {
			c.idempotent[m] = true
		}
	}
}

// WithInsecure sends calls in plaintext (no TLS), for in-cluster traffic or a service mesh that adds mTLS. The
// default is TLS with the system roots.
func WithInsecure() Option {
	return func(c *config) { c.creds = insecure.NewCredentials() }
}

// WithKeepalive turns on client keepalive pings. Off by default: a server rejects pings sent more often than its
// enforcement policy allows (5 minutes in grpc-go unless configured) and closes the connection with
// "too_many_pings". titen's grpc/server allows one every 10s, so Time >= 10s is safe against it.
func WithKeepalive(kp keepalive.ClientParameters) Option {
	return func(c *config) { c.keepalive = &kp }
}

// WithMaxRecvMsgSize limits the size of a response message (default 4 MiB). Larger messages fail with
// ResourceExhausted.
func WithMaxRecvMsgSize(n int) Option {
	return func(c *config) { c.maxRecvMsgSize = n }
}

// WithName names the downstream service this client talks to, for example "payments". It's recorded as
// service.peer.name on every span, metric and log line of the client, so dashboards and alerts read "payments"
// instead of a hostname. Without a name, service.peer.name is the target host.
func WithName(name string) Option {
	return func(c *config) { c.name = name }
}

// WithRateLimit limits the client to rps calls per second per key (default key: the target), with bursts of up to
// burst calls (burst <= 0 means 1). Off by default; rps <= 0 turns it off.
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

// WithRateLimitFailClosed makes a limiter error fail the call with an error wrapping ErrRateLimited and the
// limiter's error. By default the client fails open: the error is logged and counted and the call goes out,
// because a broken limiter store should not take the whole integration down.
func WithRateLimitFailClosed() Option {
	return func(c *config) { c.rateLimitFailClosed = true }
}

// WithRateLimitKey sets the key calls are limited by (default: the target, so every replica shares one quota per
// downstream). method is the full method name. Keep the key space bounded: every distinct key is a bucket.
func WithRateLimitKey(key func(ctx context.Context, method string) string) Option {
	return func(c *config) { c.rateLimitKey = key }
}

// WithRateLimiter limits calls with l, for example a Redis/Valkey limiter from github.com/jangkau-solusi-digital/titen/db/redis so
// the quota holds across replicas. When l has no slot, the call waits for Result.RetryAfter and asks again, until
// its deadline. The last of WithRateLimit and WithRateLimiter wins; nil turns rate limiting off.
func WithRateLimiter(l ratelimit.Limiter) Option {
	return func(c *config) {
		c.limiter = l
		c.rateLimit = ratelimit.Limit{}
	}
}

// WithRetry overrides the retry policy. Zero fields keep their defaults (see retry.Config: 3 attempts, 100ms→2s
// full-jitter backoff, server pushback capped at 10s, a budget of 10 + 20% of calls per 10s).
//
// Only unary calls that are safe to send twice are retried: the method's proto declares idempotency_level
// NO_SIDE_EFFECTS or IDEMPOTENT, it is listed with WithIdempotentMethods, or the call carries an idempotency key
// (WithIdempotencyKey). Streams are never retried.
func WithRetry(rc retry.Config) Option {
	return func(c *config) {
		c.retry = rc
		c.retryOff = false
	}
}

// WithRetryCodes sets the status codes that are retried (default DefaultRetryCodes: Unavailable and
// ResourceExhausted). No codes keeps the default.
func WithRetryCodes(cs ...codes.Code) Option {
	return func(c *config) { c.retryCodes = cs }
}

// WithServiceConfig replaces the default service config (DefaultServiceConfig, round_robin load balancing) with a
// JSON service config. Leave retryPolicy out of it: titen retries on its own.
func WithServiceConfig(json string) Option {
	return func(c *config) { c.serviceConfig = json }
}

// WithShutdownTimeout bounds how long Shutdown waits for in-flight calls before it closes the connection
// (default 5s). A sooner ctx deadline wins. A value <= 0 keeps the default.
func WithShutdownTimeout(d time.Duration) Option {
	return func(c *config) { c.shutdownTimeout = d }
}

// WithStreamInterceptor adds stream interceptors. They run inside titen's (after the rate limit and breaker), in
// the order given.
func WithStreamInterceptor(in ...grpc.StreamClientInterceptor) Option {
	return func(c *config) { c.stream = append(c.stream, in...) }
}

// WithTimeout sets the per-attempt and total timeouts of unary calls (defaults 5s and 15s). A zero value keeps the
// default, a negative value disables that timeout. A sooner context deadline always wins. Streams get no default
// deadline: they are often long-lived, so give them one through their context.
func WithTimeout(attempt, total time.Duration) Option {
	return func(c *config) {
		c.attemptTimeout = attempt
		c.totalTimeout = total
	}
}

// WithTransportCredentials sets the transport credentials, for example credentials.NewTLS with a private CA or a
// client certificate. The default is TLS 1.2+ with the system roots.
func WithTransportCredentials(creds credentials.TransportCredentials) Option {
	return func(c *config) { c.creds = creds }
}

// WithUnaryInterceptor adds unary interceptors. They run inside titen's, once per attempt, in the order given.
func WithUnaryInterceptor(in ...grpc.UnaryClientInterceptor) Option {
	return func(c *config) { c.unary = append(c.unary, in...) }
}

// WithoutBreaker disables the circuit breaker.
func WithoutBreaker() Option {
	return func(c *config) { c.breakerOff = true }
}

// WithoutRequestIDForwarding stops copying the request ID from the context (titen.RequestID) into the x-request-id
// metadata of outgoing calls. Forwarding is on by default so one ID follows a request across services.
func WithoutRequestIDForwarding() Option {
	return func(c *config) { c.requestIDOff = true }
}

// WithoutRetry disables retries: every call gets exactly one attempt.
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
	if c.maxRecvMsgSize <= 0 {
		c.maxRecvMsgSize = DefaultMaxRecvMsgSize
	}
	if c.serviceConfig == "" {
		c.serviceConfig = DefaultServiceConfig
	}
	if len(c.retryCodes) == 0 {
		c.retryCodes = DefaultRetryCodes()
	}

	c.retry = c.retry.WithDefaults()
	c.breaker = c.breaker.WithDefaults()

	return c
}

// rateLimiter returns the configured limiter: the shared one, an in-process one for WithRateLimit, or nil.
func (c *config) rateLimiter() ratelimit.Limiter {
	if c.limiter != nil {
		return c.limiter
	}
	if c.rateLimit.Rate > 0 {
		return ratelimit.NewMemory(c.rateLimit)
	}

	return nil
}

// retryable reports whether code is one of the retried status codes.
func (c *config) retryable(code codes.Code) bool { return slices.Contains(c.retryCodes, code) }
