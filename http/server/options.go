package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"runtime"
	"time"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/admin"
	"github.com/jangkau-solusi-digital/titen/internal/clientip"
	"github.com/jangkau-solusi-digital/titen/internal/envx"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// Defaults. Each one is covered by a test that fails if it changes.
const (
	// DefaultAddr is the usual container port; PORT overrides it, as platforms like Cloud Run set it.
	DefaultAddr = ":8080"

	// DefaultAdminAddr keeps probes, pprof and metrics on their own port, never reachable on the public one.
	DefaultAdminAddr = ":9090"

	// DefaultReadHeaderTimeout stops slowloris: real clients send their headers in milliseconds.
	DefaultReadHeaderTimeout = 2 * time.Second

	// DefaultReadTimeout bounds how long a slow client can take to upload the body.
	DefaultReadTimeout = 15 * time.Second

	// DefaultWriteTimeout sits above DefaultRequestTimeout, so the request deadline answers first and this only
	// cuts clients that read the response too slowly.
	DefaultWriteTimeout = 30 * time.Second

	// DefaultIdleTimeout outlasts the usual load balancer idle timeout (60s), so the balancer closes idle
	// connections first and never reuses one the server just closed.
	DefaultIdleTimeout = 120 * time.Second

	// DefaultMaxHeaderBytes fits large cookies and JWTs, well below net/http's 1 MiB.
	DefaultMaxHeaderBytes = 64 << 10

	// DefaultMaxBodyBytes is plenty for JSON APIs and caps the memory one request can take.
	DefaultMaxBodyBytes = 1 << 20

	// DefaultRequestTimeout is the request context deadline, below the server timeouts so handlers see it first.
	DefaultRequestTimeout = 10 * time.Second

	// DefaultDrainDelay gives load balancers time to see /readyz fail and stop routing here before shutdown.
	DefaultDrainDelay = 5 * time.Second

	// DefaultShutdownTimeout is the drain budget: with DefaultDrainDelay it adds up to 30s, Kubernetes' default
	// terminationGracePeriodSeconds.
	DefaultShutdownTimeout = 25 * time.Second

	// DefaultInFlightPerCPU times GOMAXPROCS is the default in-flight request limit: high enough that a healthy
	// service never meets it, low enough to shed load before latency and memory collapse.
	DefaultInFlightPerCPU = 256

	// ReadinessCheckTimeout bounds each readiness check, below a typical probe timeoutSeconds.
	ReadinessCheckTimeout = admin.CheckTimeout
)

// WithAddr sets the public listen address. Default ":8080", or ":$PORT" when PORT is set.
func WithAddr(addr string) Option { return func(c *config) { c.addr = addr } }

// WithAdminAddr sets the admin listen address (/livez, /readyz, /debug/pprof, /metrics).
// Default ":9090", or TITEN_ADMIN_ADDR.
func WithAdminAddr(addr string) Option { return func(c *config) { c.adminAddr = addr } }

// WithBodyLogging adds request headers and the request and response bodies to the canonical log line, redacted
// and truncated (see BodyLogConfig). It is on by default in dev mode (TITEN_ENV=local|dev|development) and off
// otherwise; this option turns it on everywhere. Pass BodyLogConfig{} for the defaults.
func WithBodyLogging(cfg BodyLogConfig) Option {
	return func(c *config) {
		c.bodyLog = &cfg
		c.bodyLogSet = true
	}
}

// WithCORS enables CORS for the given origins ("*" allows any origin, without credentials).
func WithCORS(origins ...string) Option {
	return func(c *config) { c.cors = &CORS{AllowedOrigins: origins} }
}

// WithCORSConfig enables CORS with full control over methods, headers, credentials and max age.
func WithCORSConfig(cors CORS) Option { return func(c *config) { c.cors = &cors } }

// WithDrain sets the shutdown sequence: after ctx is cancelled /readyz reports 503 for delay (default 5s, env
// TITEN_DRAIN_DELAY) so load balancers stop sending traffic, then in-flight requests get up to budget (default 25s,
// env TITEN_DRAIN_TIMEOUT) to finish. The admin server and health checker stop within the same budget, so Run returns
// at most delay + budget after ctx is cancelled. A value <= 0 keeps the default (or the env value).
func WithDrain(delay, budget time.Duration) Option {
	return func(c *config) {
		c.drainDelay = delay
		c.shutdownTimeout = budget
	}
}

// WithErrorWriter customizes middleware error responses. A nil writer uses the standard JSON body.
// If the writer panics or returns before committing a response, titen writes the standard body.
func WithErrorWriter(fn ErrorWriter) Option { return func(c *config) { c.errorWriter = fn } }

// WithHSTS sends Strict-Transport-Security on every response (by default only on requests that arrived over TLS).
// Use it when TLS terminates at a load balancer.
func WithHSTS() Option { return func(c *config) { c.hsts = true } }

// WithIdleTimeout overrides http.Server.IdleTimeout (default 120s).
func WithIdleTimeout(d time.Duration) Option { return func(c *config) { c.idleTimeout = d } }

// WithMaxBodyBytes sets the request body limit (default 1 MiB); larger bodies get 413.
func WithMaxBodyBytes(n int64) Option { return func(c *config) { c.maxBodyBytes = n } }

// WithMaxHeaderBytes overrides http.Server.MaxHeaderBytes (default 64 KiB).
func WithMaxHeaderBytes(n int) Option { return func(c *config) { c.maxHeaderBytes = n } }

// WithMaxInFlight sets the in-flight request limit (default 256 × GOMAXPROCS, or TITEN_MAX_IN_FLIGHT).
// Requests beyond it wait at most 20ms for a slot, then get 503 with Retry-After.
func WithMaxInFlight(n int) Option { return func(c *config) { c.maxInFlight = n } }

// WithMetricsHandler serves h at /metrics on the admin port (e.g. a Prometheus exporter handler).
func WithMetricsHandler(h http.Handler) Option { return func(c *config) { c.metrics = h } }

// WithRateLimit limits each client to rps requests per second with bursts of up to burst (burst <= 0 means
// max(1, rps)), using an in-memory limiter (ratelimit.NewMemory, bounded to 100,000 clients). Each replica counts
// on its own; use WithRateLimiter with a shared store when the limit must hold across replicas. Excess requests
// get 429 with Retry-After. Off by default; rps <= 0 keeps it off.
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

// WithRateLimitFailClosed rejects requests with 503 when the limiter fails (for example Redis is down). By default
// the server fails open: the request goes through and the error lands on the canonical log line and in the
// titen.ratelimit.errors counter.
func WithRateLimitFailClosed() Option { return func(c *config) { c.rateFailClosed = true } }

// WithRateLimitKey chooses what a rate limit counts per (default: the trusted client IP, see ClientIP). Return an
// API key, user or tenant ID to limit per account. Returning "" exempts the request from the limit. key runs before
// the handler, inside the deadline, so it can read headers and ClientIP(r.Context()) but not handler state.
func WithRateLimitKey(key func(r *http.Request) string) Option {
	return func(c *config) { c.rateKey = key }
}

// WithRateLimiter limits requests with l, for example a Redis/Valkey limiter shared by every replica. Excess
// requests get 429 with Retry-After from the limiter's result. It replaces WithRateLimit.
func WithRateLimiter(l ratelimit.Limiter) Option { return func(c *config) { c.limiter = l } }

// WithReadHeaderTimeout overrides http.Server.ReadHeaderTimeout (default 2s; it is what stops slowloris).
func WithReadHeaderTimeout(d time.Duration) Option {
	return func(c *config) { c.readHeaderTimeout = d }
}

// WithReadTimeout overrides http.Server.ReadTimeout (default 15s).
func WithReadTimeout(d time.Duration) Option { return func(c *config) { c.readTimeout = d } }

// WithReadinessCheck adds a dependency check to /readyz. Each check is bounded by 1s and results are cached for 1s,
// so probes never stampede the dependency. Failure details are never exposed in the response.
func WithReadinessCheck(name string, check func(ctx context.Context) error) Option {
	return func(c *config) { c.checks = append(c.checks, admin.Check{Name: name, Fn: check}) }
}

// WithRequestIDGenerator replaces the UUIDv7 generator for requests that arrive without a valid X-Request-Id.
// IDs must be 1 to 128 characters of [A-Za-z0-9._:-]; anything else falls back to a UUIDv7, so a bad generator
// can't inject into headers or logs.
func WithRequestIDGenerator(gen func() string) Option {
	return func(c *config) { c.newRequestID = gen }
}

// WithRequestTimeout sets the per-request context deadline (default 10s). A handler that returns after the deadline
// without writing a response gets 503.
func WithRequestTimeout(d time.Duration) Option { return func(c *config) { c.requestTimeout = d } }

// WithSecurityHeader overrides one default security header for every route; an empty value removes it.
// A single route can override a header by setting or deleting it on w.Header() before writing.
func WithSecurityHeader(key, value string) Option {
	return func(c *config) {
		if c.headerOverrides == nil {
			c.headerOverrides = map[string]string{}
		}

		c.headerOverrides[http.CanonicalHeaderKey(key)] = value
	}
}

// WithTrustedProxies lists the CIDRs (or single IPs) of load balancers allowed to set X-Forwarded-For.
// Without it X-Forwarded-For is ignored and the client IP is the TCP peer, which can't be spoofed.
// An invalid CIDR is a startup configuration error: Run returns it before listening. Until then (Handler, tests)
// the whole list is ignored, so X-Forwarded-For stays untrusted rather than half-trusted.
func WithTrustedProxies(cidrs ...string) Option {
	return func(c *config) {
		p, err := clientip.ParsePrefixes(cidrs)
		if err != nil {
			c.err = errors.Join(c.err, errs.Wrap(err, "http server"))
			return
		}

		c.trusted = append(c.trusted, p...)
	}
}

// WithWriteTimeout overrides http.Server.WriteTimeout (default 30s, above the request deadline).
func WithWriteTimeout(d time.Duration) Option { return func(c *config) { c.writeTimeout = d } }

// WithoutAdmin disables the admin server (e.g. when a sidecar serves probes).
func WithoutAdmin() Option { return func(c *config) { c.noAdmin = true } }

// WithoutBodyLogging turns body and header logging off, even in dev mode.
func WithoutBodyLogging() Option {
	return func(c *config) {
		c.bodyLog = nil
		c.bodyLogSet = true
	}
}

// newConfig applies opts, then fills everything left unset from the environment and the defaults.
func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}

	c.resolveAddrs()
	c.resolveTimeouts()
	c.resolveLimits()
	c.resolveLogging()

	return c
}

func (c *config) resolveAddrs() {
	if c.addr == "" {
		c.addr = cmp.Or(envx.Addr("PORT"), DefaultAddr)
	}

	if c.adminAddr == "" {
		c.adminAddr = cmp.Or(envx.Str("TITEN_ADMIN_ADDR"), DefaultAdminAddr)
	}
}

func (c *config) resolveTimeouts() {
	envx.Default(&c.readHeaderTimeout, DefaultReadHeaderTimeout)
	envx.Default(&c.readTimeout, DefaultReadTimeout)
	envx.Default(&c.writeTimeout, DefaultWriteTimeout)
	envx.Default(&c.idleTimeout, DefaultIdleTimeout)
	envx.Default(&c.requestTimeout, DefaultRequestTimeout)

	envx.FillDuration(&c.drainDelay, "TITEN_DRAIN_DELAY")
	envx.FillDuration(&c.shutdownTimeout, "TITEN_DRAIN_TIMEOUT")
	envx.Default(&c.drainDelay, DefaultDrainDelay)
	envx.Default(&c.shutdownTimeout, DefaultShutdownTimeout)
}

func (c *config) resolveLimits() {
	envx.Default(&c.maxHeaderBytes, DefaultMaxHeaderBytes)
	envx.Default(&c.maxBodyBytes, DefaultMaxBodyBytes)

	envx.FillInt(&c.maxInFlight, "TITEN_MAX_IN_FLIGHT")
	envx.Default(&c.maxInFlight, DefaultInFlightPerCPU*runtime.GOMAXPROCS(0))

	if c.rateKey == nil {
		c.rateKey = clientIPKey
	}
}

// resolveLogging turns body logging on in dev mode unless an option decided explicitly.
func (c *config) resolveLogging() {
	if !c.bodyLogSet && titen.IsDev(envx.Str("TITEN_ENV")) {
		c.bodyLog = &BodyLogConfig{}
	}

	if c.newRequestID == nil {
		c.newRequestID = titen.NewRequestID
	}
}
