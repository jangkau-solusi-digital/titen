package grpcclient

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/guard"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// ScopeName is the instrumentation scope of the titen.grpc.client.* metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/grpc/client"

// Client defaults. Every one is covered by a test that fails if it changes.
const (
	// DefaultAttemptTimeout bounds one attempt of a unary call, so a hung attempt is retried while the total
	// timeout still leaves room for another.
	DefaultAttemptTimeout = 5 * time.Second

	// DefaultTotalTimeout bounds a unary call with all its retries and waits, so a caller without a deadline
	// never hangs on a slow downstream.
	DefaultTotalTimeout = 15 * time.Second

	// DefaultMaxRecvMsgSize is the largest response message accepted (4 MiB). It is gRPC's own default, set
	// explicitly so a grpc-go upgrade can't change it.
	DefaultMaxRecvMsgSize = 4 << 20

	// DefaultShutdownTimeout bounds how long Shutdown waits for calls in flight, well inside a Kubernetes
	// termination grace period.
	DefaultShutdownTimeout = 5 * time.Second

	// DefaultServiceConfig balances calls across every address the resolver returns. gRPC's default (pick_first)
	// sends everything over one HTTP/2 connection, so behind a Kubernetes Service one pod would get all the traffic.
	DefaultServiceConfig = `{"loadBalancingConfig":[{"round_robin":{}}]}`
)

// IdempotencyKeyMetadata is the metadata key that marks a call as safe to retry (see WithIdempotencyKey), like
// the Idempotency-Key header of the http/client module.
const IdempotencyKeyMetadata = "idempotency-key"

const (
	// pushbackKey is the trailer a server uses to ask for a retry delay, or to stop retries (gRFC A6).
	pushbackKey = "grpc-retry-pushback-ms"

	// maxPushback caps a parsed pushback before MaxRetryAfter applies, so absurd values can't overflow.
	maxPushback = time.Hour
)

// Span event names recorded on the caller's span (the span in the call context).
const (
	eventRetry        = "titen.grpc.client.retry"
	eventRetrySkipped = "titen.grpc.client.retry.skipped"
	eventRejected     = "titen.grpc.client.breaker.rejected"
	eventRateLimit    = "titen.grpc.client.ratelimit.wait"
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

// attrResendCount is set on the span of every attempt after the first, and on retry events.
const attrResendCount = "titen.grpc.client.resend_count"

// reasonTimeout is the retry reason of an attempt that hit the per-attempt timeout. A retried status code is
// reported by name ("Unavailable").
const reasonTimeout = "timeout"

var (
	// ErrCircuitOpen is returned (wrapped) when the circuit breaker rejects a call without sending it. It is
	// breaker.ErrOpen, so errors.Is works with either name, and status.Code of the error is codes.Unavailable.
	ErrCircuitOpen = breaker.ErrOpen

	// ErrClientClosed is returned (wrapped) by calls started after Shutdown began. status.Code of the error is
	// codes.Canceled, as for a closed *grpc.ClientConn.
	ErrClientClosed = errors.New("grpc client: client is shut down")

	// ErrRateLimited is returned (wrapped) when the rate limiter has no slot for the call before its deadline, when
	// the context ends while waiting, or when the limiter fails and WithRateLimitFailClosed is set. status.Code of
	// the error is codes.ResourceExhausted.
	ErrRateLimited = errors.New("grpc client: rate limited")
)

// Option configures New.
type Option func(*config)

// config is the resolved set of options. Zero values mean "use the default" (see newConfig).
type config struct {
	creds         credentials.TransportCredentials // nil: system TLS roots, TLS 1.2+
	limiter       ratelimit.Limiter                // shared limiter from WithRateLimiter; nil means none (or rateLimit)
	rateLimitKey  func(ctx context.Context, method string) string
	keepalive     *keepalive.ClientParameters // nil: no client pings
	idempotent    map[string]bool             // full method names from WithIdempotentMethods
	name          string                      // service.peer.name; the target host when empty
	serviceConfig string
	dialOpts      []grpc.DialOption
	unary         []grpc.UnaryClientInterceptor
	stream        []grpc.StreamClientInterceptor
	retryCodes    []codes.Code
	retry         retry.Config
	breaker       breaker.Config
	rateLimit     ratelimit.Limit // in-process limit from WithRateLimit; Rate 0 means off

	attemptTimeout  time.Duration
	totalTimeout    time.Duration
	shutdownTimeout time.Duration
	maxRecvMsgSize  int

	retryOff            bool
	breakerOff          bool
	rateLimitFailClosed bool
	requestIDOff        bool
}

// Conn is a gRPC client connection with titen's call chain. It implements grpc.ClientConnInterface, so generated
// clients take it as is: pb.NewOrdersClient(conn). Build one per downstream, after titen.Setup, and reuse it.
type Conn struct {
	cc        *grpc.ClientConn
	breaker   *breaker.Breaker // nil with WithoutBreaker
	budget    *retry.Budget    // nil with WithoutRetry
	limiter   ratelimit.Limiter
	attrs     metric.MeasurementOption // server.address and service.peer.name
	target    string
	host      string // server.address: the target's host, never a resolved IP
	peer      string // service.peer.name: WithName, else host
	life      guard.Lifecycle
	cfg       config
	closeOnce sync.Once
	limitErrs guard.LogThrottle // at most one limiter-error log line per second
}

// attemptResult is what one attempt returned. timedOut reports that the per-attempt timeout fired, not the caller's
// or the total deadline.
type attemptResult struct {
	err      error
	trailer  metadata.MD
	timedOut bool
}

// retryEvent is one resend, as it is counted, traced and logged.
type retryEvent struct {
	err    error
	reason string
	wait   time.Duration
	resend int
}

// call carries one logical call (all its attempts) through the layers.
type call struct {
	caller   context.Context // the call's own context, before titen's timeouts
	method   string          // full method, "/pkg.Service/Method"
	attempts int
}

// callError is an error titen produced without a response from the server (breaker, rate limit, shutdown). It
// unwraps to the sentinel, so errors.Is works, and carries a gRPC status, so status.Code works too.
type callError struct {
	err  error
	code codes.Code
}

// statusError is a failed call's error as the caller gets it (see classify): the original error plus its errs code
// and name.
type statusError struct {
	err  error
	name string
	code errs.Code
}

// attemptKey carries the resend count of an attempt to the stats handler, which labels the attempt's span.
type attemptKey struct{}

// targetAddr is a net.Addr that reports the target's endpoint.
type targetAddr string
