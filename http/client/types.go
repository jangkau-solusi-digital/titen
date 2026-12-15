package client

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// ScopeName is the instrumentation scope of the titen.http.client.* metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/http/client"

// Client and base transport defaults. Every one is covered by a test that fails if it changes.
const (
	// DefaultAttemptTimeout bounds one attempt, so a hung connection is retried well before the total runs out.
	DefaultAttemptTimeout = 5 * time.Second

	// DefaultTotalTimeout bounds the logical request, retries and backoff included: room for the default three
	// attempts.
	DefaultTotalTimeout = 15 * time.Second

	// DefaultMaxResponseBytes stops a misbehaving downstream from filling the caller's memory.
	DefaultMaxResponseBytes = 10 << 20 // 10 MiB

	// DefaultDialTimeout fails fast on an unreachable host instead of waiting for the OS's minutes-long TCP timeout.
	DefaultDialTimeout = 5 * time.Second

	// DefaultTLSHandshakeTimeout bounds a stalled handshake the same way.
	DefaultTLSHandshakeTimeout = 5 * time.Second

	// DefaultResponseHeaderTimeout catches a server that accepts the request and never answers.
	DefaultResponseHeaderTimeout = 10 * time.Second

	// DefaultMaxIdleConns caps idle connections across all hosts.
	DefaultMaxIdleConns = 512

	// DefaultMaxIdleConnsPerHost replaces net/http's 2, which makes a busy client reopen connections constantly.
	DefaultMaxIdleConnsPerHost = 32

	// DefaultIdleConnTimeout matches net/http.DefaultTransport, which pools connections for this long.
	DefaultIdleConnTimeout = 90 * time.Second

	// DefaultShutdownTimeout bounds how long Shutdown waits for in-flight requests.
	DefaultShutdownTimeout = 5 * time.Second
)

// IdempotencyKeyHeader marks a non-idempotent request (POST, PATCH) as safe to retry.
const IdempotencyKeyHeader = "Idempotency-Key"

const (
	// maxHosts bounds per-host state (breakers, budgets) and the server.address metric attribute. Hosts beyond it
	// share one budget, get no breaker, and are reported as server.address="_OTHER".
	maxHosts = 256

	// otherValue replaces an unbounded attribute value (unknown method, host beyond maxHosts), as semconv does.
	otherValue = "_OTHER"
)

// Span event names recorded on the caller's span (the span in the request context).
const (
	eventRetry        = "titen.http.client.retry"
	eventRetrySkipped = "titen.http.client.retry.skipped"
	eventRejected     = "titen.http.client.breaker.rejected"
	eventRateLimit    = "titen.http.client.ratelimit.wait"
	eventCoalesced    = "titen.http.client.coalesced"
)

// Values of the outcome attribute on metrics and span events.
const (
	outcomeRetried         = "retried"
	outcomeBudgetExhausted = "budget_exhausted"
	outcomeDeadline        = "deadline"
	outcomeOK              = "ok"
	outcomeError           = "error"
	outcomeFailOpen        = "fail_open"
	outcomeFailClosed      = "fail_closed"
)

// Retry reasons (span events, logs). A retried status code is reported as its number.
const (
	reasonConnection = "connection_error"
	reasonTimeout    = "timeout"
)

var (
	// ErrCircuitOpen is returned (wrapped) when the host's circuit breaker rejects a request without sending it.
	// It is breaker.ErrOpen, so errors.Is works with either name.
	ErrCircuitOpen = breaker.ErrOpen

	// ErrClientClosed is returned by requests started after Shutdown (or ShutdownTransport) began.
	ErrClientClosed = errors.New("http client: client is shut down")

	// ErrRateLimited is returned (wrapped) when the rate limiter has no slot for the request before its deadline,
	// when the context ends while waiting, or when the limiter fails and WithRateLimitFailClosed is set.
	ErrRateLimited = errors.New("http client: rate limited")

	// ErrResponseTooLarge is returned when reading a response body beyond the limit (WithMaxResponseBytes).
	ErrResponseTooLarge = errors.New("http client: response body exceeds limit")
)

// Option configures New and Transport.
type Option func(*config)

// config is the resolved set of options. Zero values mean "use the default" (see newConfig).
type config struct {
	base          http.RoundTripper
	limiter       ratelimit.Limiter          // shared limiter from WithRateLimiter; nil means none (or rateLimit)
	coalesce      *CoalesceConfig            // nil: coalescing off (the default)
	rateLimitKey  func(*http.Request) string // nil means the request host
	name          string                     // service.peer.name; the host when empty
	retryStatuses []int                      // response codes retried; DefaultRetryStatuses when nil
	retry         retry.Config
	breaker       breaker.Config
	rateLimit     ratelimit.Limit // in-process limit from WithRateLimit; Rate 0 means off

	attemptTimeout   time.Duration
	totalTimeout     time.Duration
	maxResponseBytes int64
	shutdownTimeout  time.Duration

	retryOff            bool
	breakerOff          bool
	rateLimitFailClosed bool
	requestIDOff        bool
}

// result is what a request returned: a response or an error.
type result struct {
	resp *http.Response
	err  error
}

// retryEvent is one resend, as it is counted, traced and logged.
type retryEvent struct {
	err    error
	reason string
	wait   time.Duration
	resend int
}

// call carries one logical request through the layers.
type call struct {
	req      *http.Request
	caller   context.Context // the request's own context, before titen's timeouts
	host     *host           // nil without retry and breaker
	method   string          // bounded http.request.method
	peer     string          // service.peer.name: WithName, else the bounded host
	route    string          // url.template from WithRoute; "" when unknown
	attempts int
}
