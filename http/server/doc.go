// Package server gives you a production-ready net/http server in one line: hardened timeouts, panic
// recovery, request IDs, OpenTelemetry spans and metrics, one structured log line per request, security headers,
// load shedding, an optional (distributed) rate limit, graceful draining and a separate admin port for probes and
// pprof. Zero options is safe to ship; options only tune it.
//
// # Quick start
//
// Set up telemetry first (the middleware binds to the providers titen.Setup installs), then wrap your handler:
//
//	import (
//		"context"
//		"database/sql"
//		"net/http"
//
//		"github.com/jangkau-solusi-digital/titen"
//		"github.com/jangkau-solusi-digital/titen/http/server"
//		"github.com/jangkau-solusi-digital/titen/log"
//	)
//
//	func run(ctx context.Context, db *sql.DB) error {
//		tel, err := titen.Setup(ctx)
//		if err != nil {
//			return err
//		}
//		defer func() { _ = tel.Shutdown(context.Background()) }()
//
//		mux := http.NewServeMux()
//		mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
//			log.Add(r.Context(), log.Str("order_id", r.PathValue("id"))) // on the request's log line
//			server.WriteResponse(w, http.StatusOK, server.Response{Message: "ok"})
//		})
//
//		srv := server.New(mux, server.WithReadinessCheck("postgres", db.PingContext))
//
//		return srv.Run(ctx) // :8080 + admin :9090 until ctx is cancelled, then drains
//	}
//
// The route template ("GET /orders/{id}") names the span and becomes http.route, so dashboards group by endpoint,
// never by raw path.
//
// The handler can be any http.Handler: a ServeMux, a *gin.Engine from the gin module (huma on gin works too), or
// your own router. Inside handlers you get:
//
//   - log.Add(ctx, fields...) and log.With(ctx, fields...): both land on the request's canonical log line.
//   - [RequestID] (same as titen.RequestID) and [ClientIP]. The request ID is on every log line written with
//     the request context, and titen/http/client forwards it downstream as X-Request-Id.
//   - [WriteErr]: answers with an error built with titen's errs package: its status, client-safe message,
//     data.code and field problems, with the error (code and stack) on the request's log line. Plain errors answer
//     500 "internal error", so internal text never reaches clients.
//   - [WriteError] and [WriteResponse]: the same JSON body the middleware and the admin endpoints use.
//
// For example, errs.Wrap(ErrOrderNotFound, "load order") passed to WriteErr answers
//
//	404 {"message": "order not found", "data": {"code": "NOT_FOUND"}, "errors": []}
//
// # Configuration
//
// Options win over environment variables, which win over the defaults.
//
//   - Addresses: [WithAddr] (env PORT), [WithAdminAddr] (env TITEN_ADMIN_ADDR), [WithoutAdmin].
//   - http.Server limits: [WithReadHeaderTimeout], [WithReadTimeout], [WithWriteTimeout], [WithIdleTimeout],
//     [WithMaxHeaderBytes].
//   - Per request: [WithMaxBodyBytes], [WithRequestTimeout], [WithMaxInFlight] (env TITEN_MAX_IN_FLIGHT),
//     [WithRequestIDGenerator].
//   - Clients behind a proxy: [WithTrustedProxies].
//   - Rate limiting: [WithRateLimit], [WithRateLimiter], [WithRateLimitKey], [WithRateLimitFailClosed].
//   - Middleware error bodies: [WithErrorWriter]. Use the reason constants to map rejections and panics to your API's error codes.
//   - Browsers: [WithCORS], [WithCORSConfig], [WithHSTS], [WithSecurityHeader].
//   - Logging: [WithBodyLogging], [WithoutBodyLogging] (env TITEN_ENV picks the default).
//   - Admin and shutdown: [WithReadinessCheck], [WithMetricsHandler], [WithDrain] (env TITEN_DRAIN_DELAY,
//     TITEN_DRAIN_TIMEOUT).
//
// An invalid WithTrustedProxies CIDR makes Run return an error before it listens.
//
// # Defaults
//
// Every default has a test that fails if it changes.
//
//   - Public address :8080, the usual container port, or :$PORT when the platform sets PORT. Admin address :9090,
//     so probes, pprof and metrics never share the public port.
//   - ReadHeaderTimeout 2s: real clients send headers in milliseconds, and this is what stops slowloris.
//   - ReadTimeout 15s, so a slow upload can't hold a connection forever.
//   - WriteTimeout 30s, above the request deadline, so the deadline answers first and this only cuts clients that
//     read the response too slowly.
//   - IdleTimeout 120s, above the usual load balancer idle timeout (60s), so the balancer closes idle connections
//     first and never reuses one the server just closed.
//   - MaxHeaderBytes 64 KiB: enough for large cookies and JWTs, well below net/http's 1 MiB.
//   - Body limit 1 MiB: plenty for JSON APIs, and it caps the memory one request can take.
//   - Request deadline 10s, below the server timeouts, so handlers see a context deadline before the connection is
//     cut.
//   - In-flight limit 256 × GOMAXPROCS: a healthy service never meets it, and an overloaded one sheds load with a
//     fast 503 before latency and memory collapse.
//   - Request IDs: a valid incoming X-Request-Id, else a UUIDv7, which is time ordered, so IDs sort by arrival and
//     index well.
//   - Drain delay 5s, for load balancers to see /readyz fail and stop routing here, then a 25s budget for in-flight
//     requests: 30s in all, Kubernetes' default terminationGracePeriodSeconds. WithDrain wins over both env vars.
//   - Trusted proxies: none, so X-Forwarded-For is ignored and the client IP is the TCP peer, which can't be
//     spoofed.
//   - Body logging: on in dev mode (TITEN_ENV=local|dev|development), where seeing payloads helps, off otherwise,
//     where it costs allocations and risks logging personal data.
//   - Rate limiting off: only you know the right limit and key. Once on, the key is the trusted client IP and a
//     limiter failure fails open, so a store outage doesn't take the API down.
//   - CORS off, so no origin is trusted until you list it.
//   - HSTS only on TLS requests: on plain HTTP the server can't tell whether TLS ended at a load balancer
//     (WithHSTS when it did).
//
// # Response body
//
// Everything titen answers with itself (the middleware's 413, 429, 500 and 503, /livez and /readyz) uses one
// JSON shape, [Response]:
//
//	{"message": "rate limit exceeded", "data": {}, "errors": []}
//
// data is always an object and errors always an array, never null. Error bodies don't repeat the request ID: every
// response carries X-Request-Id and X-Trace-Id, so a client quotes those in a support ticket. Use WriteResponse (or
// return a Response from gin or huma: it encodes itself in the same shape with any encoder) so your own endpoints
// match, and clients parse one shape everywhere.
//
// # Middleware order
//
// Every request passes through, outermost first:
//
//  1. Request ID: a valid incoming X-Request-Id (1 to 128 of [A-Za-z0-9._:-]) or a fresh UUIDv7, echoed on the
//     response and set on the span as titen.request.id, so a log line and its trace share the same ID.
//  2. OpenTelemetry: a server span named "{method} {route}", http.route and semconv HTTP metrics; unknown
//     methods are recorded as _OTHER so metric series stay bounded. client.address is the trusted client IP. The
//     response carries the trace ID in X-Trace-Id ([TraceIDHeader]), the trace_id of the request's log lines.
//  3. Canonical log line: one "request" line with method, route, path, status, duration_ms, bytes, client_ip,
//     request_id, trace_id and every log.Add / log.With field; info, warn for 4xx, error for 5xx.
//  4. Recovery: a JSON 500 without the panic value, an error line with the stack, span status Error and an
//     exception event; http.ErrAbortHandler is re-panicked. A second recovery outside everything catches panics
//     in the middleware itself.
//  5. Security headers (below).
//  6. CORS: off unless WithCORS or WithCORSConfig; a wildcard origin never allows credentials.
//  7. Body limit: a declared Content-Length over the limit gets 413; other bodies are capped by
//     http.MaxBytesReader.
//  8. Body capture, only with body logging on.
//  9. Request deadline: a context deadline, without an extra goroutine; a handler that gives up without writing
//     gets 503.
//  10. Bulkhead: a semaphore on in-flight requests; when full it waits at most 20ms, then answers 503 with
//     Retry-After: 1.
//  11. Rate limit, only with WithRateLimit or WithRateLimiter: 429 with Retry-After.
//
// # Security headers
//
// Every response gets a JSON API profile:
//
//	X-Content-Type-Options: nosniff
//	Content-Security-Policy: default-src 'none'; frame-ancestors 'none'
//	X-Frame-Options: DENY
//	Referrer-Policy: no-referrer
//	Cross-Origin-Resource-Policy: same-origin
//	Cross-Origin-Opener-Policy: same-origin
//	Cache-Control: no-store
//
// Strict-Transport-Security ([HSTSValue], max-age=63072000; includeSubDomains) is sent on TLS requests, or on every
// response with WithHSTS (use it when TLS ends at the load balancer). One route relaxes a header by setting or
// deleting it on w.Header() (a docs UI needs its own CSP, for example); WithSecurityHeader changes or removes one
// everywhere.
//
// # Rate limiting
//
// The quick version is in memory, per client IP, per replica:
//
//	server.New(h, server.WithRateLimit(100, 20)) // 100 rps, bursts of 20
//
// With 5 replicas a client can then get 5 × 100 rps. When the limit has to hold across the fleet, plug in a
// shared limiter (anything implementing [ratelimit.Limiter]), such as the Redis/Valkey one from the redis module,
// and choose what to count per:
//
//	import (
//		"net/http"
//
//		titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
//		"github.com/jangkau-solusi-digital/titen/http/server"
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	limiter := titenredis.NewLimiter(rdb, ratelimit.PerMinute(600, 50))
//	srv := server.New(h,
//		server.WithRateLimiter(limiter),
//		server.WithRateLimitKey(func(r *http.Request) string { return r.Header.Get("X-Api-Key") }),
//	)
//
// The default key is the trusted client IP; a key func returning "" exempts the request. Rejections get 429 with
// Retry-After from the limiter's answer. When the limiter itself fails (Redis down), the request goes through: the
// error is counted in titen.ratelimit.errors and lands on the canonical line as rate_limit_error. If letting
// traffic through unlimited is worse than refusing it, add WithRateLimitFailClosed to answer 503 instead.
//
// # Request and response logging
//
// With body logging on (the default in dev mode, or WithBodyLogging anywhere) the canonical line also gets:
//
//   - request_headers: an allowlist, by default User-Agent, Content-Type and X-Request-Id, under snake_case keys
//     like every other field (user_agent, content_type, x_request_id). Authorization, Proxy-Authorization, Cookie
//     and Set-Cookie are never logged, even if listed; headers with sensitive names (X-Api-Key, X-Auth-Token) show
//     "[REDACTED]".
//   - request_body and response_body: for JSON, form and text/* content types only (multipart and binary are
//     skipped), cut at 4 KiB (request_body_truncated / response_body_truncated say so). Complete JSON is embedded
//     as JSON.
//   - Redaction: values of JSON and form keys whose name contains password, passwd, secret, token, authorization,
//     api_key, otp, pin, cvv, card_number, nik or npwp become "[REDACTED]" (case-insensitive, ignoring "_" and "-";
//     BodyLogConfig.RedactKeys adds more). The HTTP client redacts the same keys in URLs, plus key, sig, auth and
//     code, which are secrets in query strings but ordinary field names in bodies.
//
// For example:
//
//	server.New(h, server.WithBodyLogging(server.BodyLogConfig{
//		Headers:    []string{"User-Agent", "Content-Type", "X-Tenant-Id"},
//		RedactKeys: []string{"email"},
//		MaxBytes:   8 << 10,
//	}))
//
// gives a line like:
//
//	{"level": "info", "message": "request", "method": "POST", "route": "/login", "status": 200,
//	 "request_headers": {"user_agent": "curl/8.9", "content_type": "application/json"},
//	 "request_body": {"email": "[REDACTED]", "password": "[REDACTED]"},
//	 "response_body": {"access_token": "[REDACTED]", "expires_in": 3600}, "tenant": "acme"}
//
// Bodies are teed, not buffered: the handler reads the request body as usual (http.MaxBytesReader errors
// included) and only what it read is logged; responses stream and flush untouched, only the first bytes are
// copied. Plain-text bodies are logged as is, so keep secrets out of them.
//
// The canonical line is also where request-scoped context goes. Fields you attach anywhere down the call tree,
// with log.With(ctx, ...) for a scoped logger or log.Add(ctx, ...) for the line only, are written once on that
// same line, next to the bodies:
//
//	ctx = log.With(ctx, log.Str("tenant", tenant)) // every log line from ctx, and the request line
//	log.Add(ctx, log.Str("order_id", id))          // just the request line
//
// # Admin server
//
// A separate listener, never the public port, serves /livez (no dependency checks: a database blip must not
// restart every pod), /readyz (each check gets 1s, [ReadinessCheckTimeout], results are cached for 1s, 503 while
// draining), /debug/pprof/* and, with WithMetricsHandler, /metrics. Importing net/http/pprof registers pprof on
// http.DefaultServeMux; New hides it when you serve DefaultServeMux publicly.
//
// /readyz lists each check by name with "up" or "down", and failed checks in errors, but never a check's error:
// those can name internal hosts and addresses, so they only go to the logs.
//
//	{"message": "not ready", "data": {"status": "down", "checks": {"postgres": "down", "redis": "up"}},
//	 "errors": [{"key": "postgres", "message": "check failed"}]}
//
// # Telemetry
//
// Spans: one server span per request from otelhttp, named "{method} {route}", with http.route, client.address (the
// trusted client IP) and titen.request.id ([RequestIDAttr]). A recovered panic sets the span status to Error and
// records an exception event with the stack. Responses with status 500 or above, or whose trace the tail sampler
// already keeps, carry titen.KeepHeader, so a titen client keeps the caller's side of the trace too.
//
// Metrics (scope [ScopeName]), all with bounded attributes (route templates, never raw paths; _OTHER for unknown
// methods):
//
//   - http.server.request.duration and the other semconv HTTP server metrics, from otelhttp.
//   - http.server.active_requests: requests holding a bulkhead slot.
//   - titen.http.server.rejected: requests the server refused, by titen.reason (body_too_large, overloaded,
//     rate_limit, rate_limit_unavailable, timeout).
//   - titen.ratelimit.errors: rate limiter failures, by titen.fail_mode (open, closed).
//
// Logs: the canonical "request" line per request (see Middleware order), "panic recovered" with the stack, "http
// server listening", "http server draining" and "http server stopped" around Run, and net/http's own errors (TLS
// handshakes, bad requests) as warn "http server error" lines.
//
// # Shutdown
//
// When the context passed to Run is cancelled:
//
//  1. /readyz starts answering 503, and the server keeps serving for the drain delay (5s) while load balancers
//     see the failing probe and stop routing here.
//  2. Shutdown gives in-flight requests the budget (25s) to finish, then Close cuts what is left.
//  3. The admin server (at most 1s, never past the budget) and the health checker stop.
//
// Run returns at most delay + budget (default 30s) after cancellation, with context.DeadlineExceeded if requests
// had to be cut.
//
// The server is the first thing to stop. After Run returns, shut down the HTTP clients (client.Shutdown),
// then the databases (titenpgx.Shutdown, titensqlx.Shutdown), then telemetry (titen.Telemetry.Shutdown).
//
// # Testing
//
// Handler returns the fully wrapped handler, so httptest works without a listener, and titentest asserts the
// spans, metrics and log lines it produced:
//
//	import (
//		"net/http"
//		"net/http/httptest"
//		"testing"
//
//		"github.com/jangkau-solusi-digital/titen/http/server"
//		"github.com/jangkau-solusi-digital/titen/titentest"
//	)
//
//	func TestGetOrder(t *testing.T) {
//		tt := titentest.New(t)
//		mux := http.NewServeMux()
//		mux.HandleFunc("GET /orders/{id}", getOrder)
//
//		h := server.New(mux, server.WithoutAdmin()).Handler()
//		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/orders/1", nil))
//
//		tt.Span("GET /orders/{id}").HasAttr("http.route", "/orders/{id}")
//	}
//
// # Escape hatches
//
// [Server.HTTPServer] returns the public *http.Server (for TLSConfig and similar), [Server.AdminHandler] the admin
// handler, and [Middleware] wraps any handler with the same stack for your own server.
//
// # Overhead
//
// The full stack adds about 12µs and 70 allocations per request over a bare ServeMux, with tail sampling on and
// logs discarded; body logging adds a few allocations more.
//
// # Gotchas
//
//   - Create the server after titen.Setup: otelhttp binds its instruments when the middleware is built.
//   - Behind a load balancer, set WithTrustedProxies, or every client IP (and the rate limit key) is the balancer.
//   - With every default, the full shutdown chain (server 30s, clients, databases, telemetry 5s each) can take
//     45s, above Kubernetes' default terminationGracePeriodSeconds of 30s: raise it to at least 45s or lower
//     the budgets.
//   - The request deadline is a context deadline: handlers must pass ctx down (to the database, HTTP clients) for
//     it to cut anything.
//   - WithRateLimit counts per replica. Use WithRateLimiter with a shared store for a fleet-wide limit.
//   - Body logging copies at most 4 KiB per body but still costs a few allocations per request; it is off in
//     production unless you ask for it.
package server
