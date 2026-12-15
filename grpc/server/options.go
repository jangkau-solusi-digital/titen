package grpcserver

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"runtime"
	"time"

	"google.golang.org/grpc"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/admin"
	"github.com/jangkau-solusi-digital/titen/internal/clientip"
	"github.com/jangkau-solusi-digital/titen/internal/envx"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// Defaults. Each one is covered by a test that fails if it changes.
const (
	// DefaultAddr is the gRPC listen address, gRPC's conventional port.
	DefaultAddr = ":50051"

	// DefaultAdminAddr serves probes, pprof and metrics on their own port, so they are never exposed with the API.
	// It is the same port as titen's http/server.
	DefaultAdminAddr = ":9090"

	// DefaultRequestTimeout bounds a unary call, so a stuck dependency can't hold a handler forever. It is below
	// DefaultMaxConnectionAgeGrace, so an aged connection never cuts a unary call.
	DefaultRequestTimeout = 10 * time.Second

	// DefaultDrainDelay keeps serving after shutdown starts while health reports NOT_SERVING, long enough for
	// Kubernetes and client-side health checks to stop sending new calls.
	DefaultDrainDelay = 5 * time.Second

	// DefaultShutdownTimeout is the graceful-stop budget for calls in flight. With DefaultDrainDelay it fits
	// Kubernetes' default 30s termination grace period.
	DefaultShutdownTimeout = 25 * time.Second

	// DefaultMaxRecvMsgSize is the largest request message accepted (4 MiB). It is gRPC's own default, set
	// explicitly so a grpc-go upgrade can't change it.
	DefaultMaxRecvMsgSize = 4 << 20

	// DefaultConnectionTimeout bounds the connection handshake (TLS and HTTP/2 preface), like ReadHeaderTimeout on
	// an HTTP server: a peer that connects and stalls is dropped instead of holding a goroutine.
	DefaultConnectionTimeout = 5 * time.Second

	// DefaultInFlightPerCPU times GOMAXPROCS is the default in-flight call limit: high enough for I/O-bound
	// handlers, low enough that an overloaded pod sheds calls instead of queueing until it runs out of memory.
	DefaultInFlightPerCPU = 256

	// ReadinessCheckTimeout bounds each readiness check, below a typical probe timeoutSeconds.
	ReadinessCheckTimeout = admin.CheckTimeout
)

// Keepalive defaults (keepalive.ServerParameters and keepalive.EnforcementPolicy).
const (
	// DefaultMaxConnectionIdle closes connections without calls for this long, so idle clients don't pin
	// file descriptors forever.
	DefaultMaxConnectionIdle = 5 * time.Minute

	// DefaultMaxConnectionAge closes every connection after about this long (gRPC adds ±10% jitter). gRPC clients
	// keep one connection per backend, so without it new replicas behind a Kubernetes Service never get traffic from
	// existing clients.
	DefaultMaxConnectionAge = 30 * time.Minute

	// DefaultMaxConnectionAgeGrace lets calls in flight finish after a connection reached its age. It is above the
	// 10s unary deadline, so an aged connection never cuts a unary call.
	DefaultMaxConnectionAgeGrace = 15 * time.Second

	// DefaultKeepaliveTime pings a connection after a minute without activity, and DefaultKeepaliveTimeout closes it
	// when the ping isn't answered: dead peers (a node that vanished) are found in under 90s.
	DefaultKeepaliveTime    = time.Minute
	DefaultKeepaliveTimeout = 20 * time.Second

	// DefaultKeepaliveMinTime is the most often a client may ping. Clients pinging faster get GOAWAY
	// ("too_many_pings"); gRPC's own default is 5 minutes, which breaks clients that ping every 10–30s.
	DefaultKeepaliveMinTime = 10 * time.Second
)

// WithAddr sets the gRPC listen address. Default ":50051", or TITEN_GRPC_ADDR (a bare port like "50052" works too).
func WithAddr(addr string) Option { return func(c *config) { c.addr = addr } }

// WithAdminAddr sets the admin listen address (/livez, /readyz, /debug/pprof, /metrics).
// Default ":9090", or TITEN_ADMIN_ADDR.
func WithAdminAddr(addr string) Option { return func(c *config) { c.adminAddr = addr } }

// WithDrain sets the shutdown sequence: after ctx is cancelled the health service and /readyz report not serving
// for delay (default 5s, env TITEN_DRAIN_DELAY) so load balancers and clients stop sending calls, then calls in
// flight get up to budget (default 25s, env TITEN_DRAIN_TIMEOUT) to finish. Run returns at most delay + budget after
// ctx is cancelled. A value <= 0 keeps the default (or the env value).
func WithDrain(delay, budget time.Duration) Option {
	return func(c *config) {
		c.drainDelay = delay
		c.shutdownTimeout = budget
	}
}

// WithMaxInFlight sets the in-flight call limit (default 256 × GOMAXPROCS, or TITEN_MAX_IN_FLIGHT). Calls beyond it
// wait at most 20ms for a slot, then fail with codes.Unavailable, which clients may retry.
func WithMaxInFlight(n int) Option { return func(c *config) { c.maxInFlight = n } }

// WithMaxRecvMsgSize sets the largest message the server accepts (default 4 MiB); larger ones fail with
// codes.ResourceExhausted before the handler runs.
func WithMaxRecvMsgSize(n int) Option { return func(c *config) { c.maxRecvMsgSize = n } }

// WithMetricsHandler serves h at /metrics on the admin port (e.g. a Prometheus exporter handler).
func WithMetricsHandler(h http.Handler) Option { return func(c *config) { c.metrics = h } }

// WithPayloadLogging adds request metadata and the request and response messages of unary calls to the canonical
// log line, redacted and truncated (see PayloadLogConfig). It is on by default in dev mode
// (TITEN_ENV=local|dev|development) and off otherwise; this option turns it on everywhere. Pass PayloadLogConfig{}
// for the defaults.
func WithPayloadLogging(cfg PayloadLogConfig) Option {
	return func(c *config) {
		c.payloadLog = &cfg
		c.payloadLogSet = true
	}
}

// WithRateLimit limits each client to rps calls per second with bursts of up to burst (burst <= 0 means
// max(1, rps)), using an in-memory limiter (ratelimit.NewMemory). Each replica counts on its own; use
// WithRateLimiter with a shared store when the limit must hold across replicas. Excess calls fail with
// codes.ResourceExhausted and a RetryInfo detail. Off by default; rps <= 0 keeps it off.
func WithRateLimit(rps float64, burst int) Option {
	return func(c *config) {
		if rps <= 0 {
			return
		}

		if burst <= 0 {
			burst = max(1, int(rps))
		}

		c.limiter = ratelimit.NewMemory(ratelimit.PerSecond(rps, burst))
	}
}

// WithRateLimitFailClosed fails calls with codes.Unavailable when the limiter fails (for example Redis is down). By
// default the server fails open: the call goes through and the error lands on the canonical log line and in the
// titen.ratelimit.errors counter.
func WithRateLimitFailClosed() Option { return func(c *config) { c.rateFailClosed = true } }

// WithRateLimitKey chooses what a rate limit counts per (default: the client IP, see ClientIP). Return an API key,
// user or tenant ID from the metadata to limit per account, or include fullMethod ("/pkg.Service/Method") to limit
// per method. Returning "" exempts the call from the limit.
func WithRateLimitKey(key func(ctx context.Context, fullMethod string) string) Option {
	return func(c *config) { c.rateKey = key }
}

// WithRateLimiter limits calls with l, for example a Redis/Valkey limiter shared by every replica. Excess calls fail
// with codes.ResourceExhausted and the limiter's retry delay as a RetryInfo detail. It replaces WithRateLimit.
func WithRateLimiter(l ratelimit.Limiter) Option { return func(c *config) { c.limiter = l } }

// WithReadinessCheck adds a dependency check to readiness: the gRPC health service and /readyz. Each check is bounded
// by 1s and results are cached for 1s, so probes never stampede the dependency. Failure details are never exposed.
func WithReadinessCheck(name string, check func(ctx context.Context) error) Option {
	return func(c *config) { c.checks = append(c.checks, admin.Check{Name: name, Fn: check}) }
}

// WithReflection registers the gRPC reflection service, so grpcurl and Postman can list and call your services
// without the .proto files. It is on by default in dev mode (TITEN_ENV=local|dev|development) and off otherwise:
// reflection hands your whole API surface to anyone who can reach the port.
func WithReflection() Option {
	return func(c *config) {
		c.reflection = true
		c.reflectionSet = true
	}
}

// WithRequestIDGenerator replaces the UUIDv7 generator for calls that arrive without a valid x-request-id. IDs must
// be 1 to 128 characters of [A-Za-z0-9._:-]; anything else falls back to a UUIDv7, so a bad generator can't inject
// into metadata or logs.
func WithRequestIDGenerator(gen func() string) Option {
	return func(c *config) { c.newRequestID = gen }
}

// WithRequestTimeout sets the deadline of unary calls (default 10s). A caller's sooner deadline wins; a later one,
// or none, is cut to this. Streams get no deadline from the server: they are often meant to stay open.
func WithRequestTimeout(d time.Duration) Option { return func(c *config) { c.requestTimeout = d } }

// WithServerOption passes options to grpc.NewServer, after titen's own, so they win: credentials (grpc.Creds),
// other keepalive settings (grpc.KeepaliveParams), a send size limit, and so on. Don't pass interceptors or stats
// handlers here; use WithUnaryInterceptor and WithStreamInterceptor, which run inside titen's chain.
func WithServerOption(opts ...grpc.ServerOption) Option {
	return func(c *config) { c.serverOpts = append(c.serverOpts, opts...) }
}

// WithStreamInterceptor adds stream interceptors. They run inside titen's chain, after the rate limit, in the order
// given, so they see the request ID, the deadline and the logger, and a panic in them is recovered.
func WithStreamInterceptor(i ...grpc.StreamServerInterceptor) Option {
	return func(c *config) { c.stream = append(c.stream, i...) }
}

// WithTrustedProxies lists the CIDRs (or single IPs) of proxies (Envoy, a gRPC-aware ingress) allowed to set
// x-forwarded-for. Without it the metadata is ignored and the client IP is the TCP peer, which can't be spoofed.
// An invalid CIDR is a startup configuration error: Run returns it before listening. Until then (Handler, tests)
// the whole list is ignored, so x-forwarded-for stays untrusted rather than half-trusted.
func WithTrustedProxies(cidrs ...string) Option {
	return func(c *config) {
		p, err := clientip.ParsePrefixes(cidrs)
		if err != nil {
			c.err = errors.Join(c.err, errs.Wrap(err, "grpc server"))
			return
		}

		c.trusted = append(c.trusted, p...)
	}
}

// WithUnaryInterceptor adds unary interceptors. They run inside titen's chain, after the rate limit, in the order
// given, so they see the request ID, the deadline and the logger, and a panic in them is recovered.
func WithUnaryInterceptor(i ...grpc.UnaryServerInterceptor) Option {
	return func(c *config) { c.unary = append(c.unary, i...) }
}

// WithoutAdmin disables the admin HTTP server (e.g. when a sidecar serves probes, or an http/server in the same
// process already serves them). The gRPC health service keeps working.
func WithoutAdmin() Option { return func(c *config) { c.noAdmin = true } }

// WithoutHealthService skips registering the grpc.health.v1 Health service, for when you register your own.
func WithoutHealthService() Option { return func(c *config) { c.noHealth = true } }

// WithoutPayloadLogging turns payload and metadata logging off, even in dev mode.
func WithoutPayloadLogging() Option {
	return func(c *config) {
		c.payloadLog = nil
		c.payloadLogSet = true
	}
}

// WithoutReflection keeps the reflection service off, even in dev mode.
func WithoutReflection() Option {
	return func(c *config) {
		c.reflection = false
		c.reflectionSet = true
	}
}

// newConfig applies opts, then fills everything left unset from the environment and the defaults.
func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}

	c.resolveAddrs()
	c.resolveLimits()
	c.resolveDevMode()

	return c
}

func (c *config) resolveAddrs() {
	if c.addr == "" {
		c.addr = cmp.Or(envx.Addr("TITEN_GRPC_ADDR"), DefaultAddr)
	}

	if c.adminAddr == "" {
		c.adminAddr = cmp.Or(envx.Str("TITEN_ADMIN_ADDR"), DefaultAdminAddr)
	}
}

func (c *config) resolveLimits() {
	envx.Default(&c.requestTimeout, DefaultRequestTimeout)
	envx.Default(&c.maxRecvMsgSize, DefaultMaxRecvMsgSize)

	envx.FillDuration(&c.drainDelay, "TITEN_DRAIN_DELAY")
	envx.FillDuration(&c.shutdownTimeout, "TITEN_DRAIN_TIMEOUT")
	envx.Default(&c.drainDelay, DefaultDrainDelay)
	envx.Default(&c.shutdownTimeout, DefaultShutdownTimeout)

	envx.FillInt(&c.maxInFlight, "TITEN_MAX_IN_FLIGHT")
	envx.Default(&c.maxInFlight, DefaultInFlightPerCPU*runtime.GOMAXPROCS(0))

	if c.rateKey == nil {
		c.rateKey = clientIPKey
	}

	if c.newRequestID == nil {
		c.newRequestID = titen.NewRequestID
	}
}

// resolveDevMode turns payload logging and reflection on in dev mode unless an option decided explicitly.
func (c *config) resolveDevMode() {
	dev := titen.IsDev(envx.Str("TITEN_ENV"))

	if !c.payloadLogSet && dev {
		c.payloadLog = &PayloadLogConfig{}
	}

	if !c.reflectionSet {
		c.reflection = dev
	}
}

// clientIPKey is the default rate-limit key: the client IP the server trusts.
func clientIPKey(ctx context.Context, _ string) string { return ClientIP(ctx) }
