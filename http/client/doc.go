// Package client gives you an outbound HTTP client that's ready for production the moment you create it.
// It's a plain *http.Client (or just an http.RoundTripper, for third-party SDKs), and it comes with timeouts,
// retries with backoff, a per-host circuit breaker, optional rate limiting (in-process or shared across replicas),
// optional request coalescing, a response size limit, OpenTelemetry spans and metrics, and logs with secrets
// redacted. You don't have to pass a single option.
//
// # Quick start
//
// Call titen.Setup first, then build one client per downstream, name it, and keep it around:
//
//	import (
//		"context"
//		"io"
//		"net/http"
//
//		"github.com/jangkau-solusi-digital/titen/http/client"
//	)
//
//	type PSP struct{ hc *http.Client }
//
//	// NewPSP is called from main, after titen.Setup.
//	func NewPSP() *PSP {
//		return &PSP{hc: client.New(client.WithName("psp"))}
//	}
//
//	func (p *PSP) Charge(ctx context.Context, id string) ([]byte, error) {
//		ctx = client.WithRoute(ctx, "/v1/charges/{id}") // optional: per-endpoint telemetry
//		req, err := http.NewRequestWithContext(ctx,
//			http.MethodGet,
//			"https://psp.example.com/v1/charges/"+id,
//			nil,
//		)
//		if err != nil {
//			return nil, err
//		}
//
//		resp, err := p.hc.Do(req) // like net/http, a non-2xx is a normal *http.Response
//		if err != nil {
//			return nil, client.RedactError(err) // transport errors embed the raw URL
//		}
//		defer resp.Body.Close()
//
//		if err := client.CheckStatus(resp); err != nil { // *StatusError for a non-2xx
//			return nil, err
//		}
//
//		return io.ReadAll(resp.Body)
//	}
//
// Build the client after titen.Setup, never in a package-level var: otelhttp binds its metric instruments when
// the client is built. Reuse it: breakers, retry budgets and connection pools live inside the client, so a new
// client per request forgets them. Shut it down on exit (see Shutdown).
//
// # Configuration
//
// Every option is optional; zero options is the production setup described under Defaults.
//
//   - [WithName]: the downstream's name, recorded as service.peer.name.
//   - [WithTimeout]: the per-attempt and total timeouts.
//   - [WithRetry], [WithRetryStatuses], [WithoutRetry]: the retry policy and which status codes are retried.
//   - [WithBreaker], [WithoutBreaker]: the per-host circuit breaker.
//   - [WithRateLimit], [WithRateLimiter], [WithRateLimitKey], [WithRateLimitFailClosed]: client-side rate limiting.
//   - [WithCoalescing]: share one upstream request between identical in-flight GETs.
//   - [WithMaxResponseBytes]: the response body size limit.
//   - [WithShutdownTimeout]: how long [Shutdown] waits for in-flight requests.
//   - [WithTransport]: your own base transport ([BaseTransport] returns titen's, to tweak a field).
//   - [WithoutRequestIDForwarding]: stop sending the request ID downstream.
//
// The retry and breaker settings are the shared [retry.Config] and [breaker.Config] from
// github.com/jangkau-solusi-digital/titen/resilience, the same types the Kafka module takes. Fields left at zero keep their
// defaults, so you only set what you change:
//
//	import (
//		"time"
//
//		"github.com/jangkau-solusi-digital/titen/http/client"
//		"github.com/jangkau-solusi-digital/titen/resilience/breaker"
//		"github.com/jangkau-solusi-digital/titen/resilience/retry"
//	)
//
//	hc := client.New(
//		client.WithRetry(retry.Config{MaxAttempts: 4}),
//		client.WithRetryStatuses(500, 502, 503, 504), // also retry 500
//		client.WithBreaker(breaker.Config{OpenTimeout: 10 * time.Second}),
//		client.WithRateLimit(50, 10),
//		client.WithTimeout(2*time.Second, 6*time.Second),
//	)
//
// # Naming the downstream and its routes
//
// Most services build one client per downstream, so give each one a name with [WithName]. It's recorded as
// service.peer.name on every span and metric, which is what dashboards and alerts group by. Without a name,
// service.peer.name is the request host.
//
// A client can't know which of your downstream's routes a URL belongs to, so tell it with [WithRoute] on the
// request context. The template becomes url.template on spans and metrics and names the span "GET /users/{id}", so
// latency, errors and retries break down per endpoint:
//
//	users := client.New(client.WithName("users"))
//
//	ctx = client.WithRoute(ctx, "/users/{id}")
//	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usersURL+"/users/"+id, nil)
//
// Always pass the template, never the real path: it's a metric attribute. Without WithRoute, url.template is left
// out; titen never falls back to the raw path.
//
// # Third-party SDKs
//
// Most SDKs take an *http.Client or an http.RoundTripper. Hand them [Transport] and they get the same chain:
//
//	rt := client.Transport(
//		client.WithName("payments"),
//		client.WithoutRetry(), // the SDK retries on its own
//	)
//	httpClient := &http.Client{Transport: rt} // pass to the SDK's "custom HTTP client" option
//
// If the SDK already retries, turn titen's retries off so the two don't multiply. Shut the transport down with
// [ShutdownTransport].
//
// # How a request flows
//
// Once per call, outermost first:
//
//  1. Request ID: copies titen.RequestID(ctx) into X-Request-Id (see Request IDs).
//  2. Total timeout: 15s, or the caller's deadline if that's sooner.
//  3. Coalescing: off unless you turn it on; identical in-flight GETs share one request.
//  4. Rate limit: off unless you set one; waits for a slot, or fails with [ErrRateLimited] when no slot comes
//     before the deadline.
//  5. Circuit breaker: per host; an open breaker fails with [ErrCircuitOpen] without sending. It sees each logical
//     request once, after retries.
//  6. Retry: sends an attempt and, while the request is retryable and attempts, budget and time are left, backs off
//     and sends another.
//
// Then for each attempt:
//
//  1. otelhttp: one CLIENT span per attempt and http.client.request.duration, under the 5s attempt timeout.
//  2. Attempt layer: service.peer.name, url.template, http.request.resend_count, a redacted url.full, and
//     titen.KeepHeader handling.
//  3. Base *http.Transport: [BaseTransport], or your own with [WithTransport].
//
// The response body is wrapped too: reading past the size limit returns [ErrResponseTooLarge], and closing it
// releases the request's timers.
//
// # Retries
//
// Retries are on, with 3 attempts. Only requests that are safe to send twice are retried: GET, HEAD, OPTIONS,
// TRACE, PUT and DELETE, or anything with an Idempotency-Key header ([IdempotencyKeyHeader]), and only when the
// body can be replayed (Request.GetBody, which http.NewRequest sets for bytes and strings readers). The client
// retries 429, 502, 503, 504, connection errors and attempt timeouts ([DefaultRetryStatuses]). It doesn't retry
// 500, because the server may already have done the work, and never retries TLS verification errors.
//
// Backoff grows from 100ms to 2s with full jitter (retry.Config.BaseDelay, MaxDelay); a Retry-After header (seconds
// or HTTP-date) replaces it, capped at 10s (retry.Config.MaxRetryAfter). A retry that would land past the deadline
// isn't made: you get the last response instead. A per-host budget (10 retries plus 20% of requests per 10s;
// retry.Config.BudgetRatio, BudgetMin, BudgetWindow, a negative ratio turns it off) keeps a struggling host from
// getting 3× the traffic.
//
// Mark a POST as retryable with an idempotency key the server understands:
//
//	req.Header.Set(client.IdempotencyKeyHeader, orderID)
//
// # Circuit breaker
//
// Each host gets a breaker. It opens when at least 50% of at least 20 requests in a rolling 10s window failed,
// then rejects requests right away with [ErrCircuitOpen]. After 30s it lets 3 probe requests through: if they all
// succeed it closes, if one fails it opens again. Only 5xx responses, connection errors and timeouts count as
// failures; a 4xx is the caller's problem, and a request its caller cancelled says nothing about the host.
// ErrCircuitOpen is breaker.ErrOpen, so errors.Is works with either name:
//
//	hc := client.New(client.WithBreaker(breaker.Config{OpenTimeout: 10 * time.Second}))
//
// # Rate limiting
//
// Off by default. [WithRateLimit] is the simple in-process version:
//
//	hc := client.New(client.WithRateLimit(50, 10)) // 50 req/s per host, bursts of 10
//
// The client waits for a slot instead of failing: when the limiter says no, it sleeps for the limiter's
// Result.RetryAfter and asks again. If the next slot would land past the request's deadline, it gives up at once
// with [ErrRateLimited].
//
// An in-process limit only holds inside one process: five replicas at 50 req/s send 250 req/s downstream. When a
// partner gives you one quota for the whole service, use a shared limiter with [WithRateLimiter], for example the
// Redis/Valkey one from github.com/jangkau-solusi-digital/titen/db/redis. Anything that implements [ratelimit.Limiter] works:
//
//	import (
//		titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
//		"github.com/jangkau-solusi-digital/titen/http/client"
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	limiter := titenredis.NewLimiter(rdb, ratelimit.PerSecond(50, 10))
//	hc := client.New(client.WithRateLimiter(limiter))
//
// Requests are limited per key, and the default key is the request host (host:port), so every replica shares one
// quota per downstream. For per-tenant quotas, change the key with [WithRateLimitKey], and keep the key space
// bounded:
//
//	client.WithRateLimitKey(func(r *http.Request) string {
//		return r.URL.Host + "|" + r.Header.Get("X-Tenant-Id")
//	})
//
// If the limiter itself fails (say Redis is down), the request goes out anyway: the error is logged (at most once
// a second) and counted in titen.http.client.ratelimit.errors{outcome="fail_open"}. That's on purpose, since a
// broken limiter store shouldn't take every integration down with it. Use [WithRateLimitFailClosed] to fail those
// requests instead.
//
// # Coalescing identical requests
//
// When a hot key expires, fifty goroutines may ask the same downstream for the same thing at the same moment.
// [WithCoalescing] (off by default) collapses them: identical GET and HEAD requests without a body that are in
// flight together share one upstream request, and every caller gets its own copy of the response.
//
//	hc := client.New(client.WithCoalescing(client.CoalesceConfig{
//		Headers: []string{"X-Tenant"}, // anything else that changes the response
//	}))
//
// It's built to be safe by default:
//
//   - Only GET and HEAD without a body share a response: everything else may have side effects.
//   - Different credentials never share a response: Authorization, Cookie, Accept, Accept-Encoding, Range,
//     If-None-Match and If-Modified-Since are always part of the key, next to the method and full URL.
//   - Each caller keeps its own context: one caller giving up doesn't cancel the others, and the upstream request
//     is only cancelled when the last waiting caller leaves.
//   - The shared body is buffered up to 1 MiB ([CoalesceConfig].MaxBodyBytes), so memory stays bounded. Bigger
//     bodies stream to the first caller only, and the others send their own request.
//   - A coalesced request uses one rate-limit slot and counts once for the circuit breaker.
//
// For caching results beyond the lifetime of one request, use a cache with a loader (otter's GetOrLoad does the
// same deduplication) instead.
//
// # Request IDs
//
// One ID should follow a request across services. When the context carries one (titen.RequestID, which the
// http/server module sets for every incoming request), the client sends it as X-Request-Id, unless the request
// already has that header. The caller's request is never modified: the client sends a copy. Turn it off with
// [WithoutRequestIDForwarding], for example when calling a third party that shouldn't see your IDs.
//
// # Errors
//
// Like net/http, a non-2xx response isn't an error: call [CheckStatus] to turn it into a [*StatusError], which holds
// the status and the first 4 KiB of the body (the body is not in Error(), since it may hold personal data).
// The other errors, all matched with errors.Is through net/http's *url.Error:
//
//   - [ErrCircuitOpen]: the host's breaker is open or out of half-open probes; the request wasn't sent.
//   - [ErrRateLimited]: no rate-limit slot before the deadline, the context ended while waiting, or the limiter
//     failed and you chose fail closed.
//   - [ErrResponseTooLarge]: the body is bigger than WithMaxResponseBytes.
//   - [ErrClientClosed]: the request started after Shutdown; it wasn't sent.
//   - context.DeadlineExceeded, context.Canceled: the total timeout, the caller's deadline, or the caller gave up.
//
// net/http puts the full URL, query string included, into transport errors. Pass them through [RedactError] before
// you log or return them.
//
// # Defaults
//
// Every default has a test that fails if it changes.
//
//   - Per-attempt timeout 5s, which also bounds reading the final body: a hung connection is retried well before
//     the total runs out. Total timeout 15s, room for three attempts with backoff; a sooner context deadline wins.
//     WithTimeout changes them, and a negative value turns one off (for large downloads).
//   - Retries on, 3 attempts, for idempotent requests and 429, 502, 503, 504, connection errors and timeouts: these
//     are the failures a second try usually fixes, without the risk of doing the work twice.
//   - Backoff 100ms to 2s with full jitter, Retry-After capped at 10s, and a per-host retry budget of 10 + 20% of
//     requests per 10s: retries spread out and never multiply the load on a host that is already failing.
//   - Circuit breaker on, per host: opens at 50% failures over at least 20 requests in 10s, half-open after 30s with
//     3 probes, so a dead host fails fast instead of eating every caller's timeout.
//   - Rate limit off (WithRateLimit, WithRateLimiter): only you know the downstream's quota. Its key is the request
//     host, so replicas sharing a limiter share one quota per downstream. Limiter errors fail open, so a broken
//     limiter store doesn't take the integration down (WithRateLimitFailClosed).
//   - Coalescing off (WithCoalescing): sharing responses is only safe where you know they don't depend on the
//     caller.
//   - Response size limit 10 MiB (WithMaxResponseBytes; negative turns it off), so a misbehaving downstream can't
//     fill your memory.
//   - Request ID forwarding on, so one ID follows a request across services (WithoutRequestIDForwarding).
//   - Shutdown waits up to 5s for in-flight requests (WithShutdownTimeout), well inside Kubernetes' grace period
//     after the server's drain.
//   - Base transport ([BaseTransport]): dial 5s and TLS handshake 5s, to fail fast on an unreachable host instead of
//     the OS's minutes-long TCP timeout; response header 10s, for a server that accepts and never answers; 32 idle
//     connections per host (net/http's 2 makes a busy client reopen connections constantly) and 512 in total; idle
//     timeout 90s, as net/http's DefaultTransport; HTTP/2; TLS 1.2 or newer; proxy from the environment.
//   - Downstream name: none, so service.peer.name is the request host (WithName).
//   - Route template: none, so url.template is left out and spans are named after the method (WithRoute): titen
//     never falls back to the raw path, which would blow up metric cardinality.
//   - At most 256 hosts are tracked per client, so per-host state and metric series stay bounded. Beyond that,
//     hosts share one retry budget, get no breaker and show up as server.address="_OTHER" on metrics.
//
// # Telemetry
//
// Spans: one CLIENT span per attempt from otelhttp, named after the method ("GET", or "GET /users/{id}" with
// WithRoute), with service.peer.name, url.template (when set), http.request.resend_count on resends and a redacted
// url.full. Decisions are span events on the caller's span: titen.http.client.retry,
// titen.http.client.retry.skipped, titen.http.client.breaker.rejected, titen.http.client.ratelimit.wait and, for
// coalesced followers, titen.http.client.coalesced.
//
// Tail sampling: when a response carries titen.KeepHeader (Titen-Trace-Keep: 1, a titen server kept its trace), the
// client calls titen.KeepTrace so the caller's trace survives tail sampling too.
//
// Metrics:
//
//   - http.client.request.duration: histogram in seconds, from otelhttp, one point per attempt; semconv attributes
//     plus service.peer.name and url.template.
//   - titen.http.client.retry.attempts: counter; call attributes and outcome (retried, budget_exhausted, deadline).
//   - titen.http.client.breaker.state: gauge, 0 closed, 1 half-open, 2 open; server.address and service.peer.name.
//   - titen.http.client.breaker.rejections: counter; call attributes.
//   - titen.http.client.ratelimit.wait: histogram in seconds; call attributes and outcome (ok, error).
//   - titen.http.client.ratelimit.errors: counter; server.address, service.peer.name and outcome (fail_open,
//     fail_closed).
//   - titen.http.client.coalesced: counter; call attributes and outcome (shared, fallback).
//
// Call attributes are server.address, service.peer.name (WithName, else the host), http.request.method (_OTHER for
// unknown methods) and url.template (only when set with WithRoute). They are bounded, never paths or full URLs. In
// Prometheus they become server_address, service_peer_name, http_request_method and url_template, so a legend like
// "[{{service_peer_name}}][{{http_request_method}}] {{url_template}}" reads "[payments][POST] /v1/charges".
//
// Logs (titen/log): a debug "http request" line per call, a warn "http request retry" line per retry, an error
// "http request failed" line when a call finally fails (transport error, rejection, 5xx or 429), each with
// service_peer_name, method and url_template (when set). A warn line marks each breaker state change, and another
// (at most once a second) a rate limiter failure. URLs drop user info and fragments, and query values whose key
// contains token, secret, key, password, sig, auth, code, otp, pin, cvv, nik or npwp (ignoring case, "_" and "-")
// become REDACTED: the keys titen's servers redact in logged bodies, plus key, sig, auth and code. Headers are
// never logged. [RedactURL] applies the same rule for your own logs.
//
// # Shutdown
//
// Shut the client down after your server has drained and before you close databases and telemetry:
//
//	defer client.Shutdown(context.WithoutCancel(ctx), hc)
//
// New requests then fail fast with [ErrClientClosed], in-flight requests get up to 5s to finish (a request is in
// flight until its body is closed; a sooner ctx deadline wins), and idle connections are closed. Requests still
// running at the end are reported in the returned error but not cancelled. For a Transport you handed to an SDK,
// use [ShutdownTransport].
//
// The order across titen is: server (drains in Run), HTTP clients, databases, telemetry.
//
// # Overhead
//
// A GET of a 50-byte JSON body from a local httptest server, read and closed, on one CPU: 14.3µs and 72 allocations
// with a raw BaseTransport, 20.7µs and 108 allocations through the full chain with no-op OpenTelemetry, and 39µs and
// 122 allocations after titen.Setup (tail sampler, SDK metrics, no exporter). Against a real network hop (0.5ms or
// more in-cluster) the chain costs about 1% (no-op) to 5% (full telemetry) of a call.
//
// # Gotchas
//
//   - Always close the response body, even when you don't read it. Until you do, the request's timers keep
//     running and Shutdown counts it as in flight.
//   - The per-attempt timeout also covers reading the body. Streaming a big download? Raise or disable it with
//     WithTimeout.
//   - A request body without GetBody (a plain io.Reader you wrapped yourself) can't be replayed, so it's sent once.
//   - Retries happen inside the breaker, so three failed attempts count as one failure.
//   - An SDK that retries on its own plus titen's retries means up to 9 attempts. Pick one.
//   - The client doesn't set http.Client.Timeout; timeouts are context deadlines, so they compose with yours.
//   - Transport errors embed the raw URL: log them through RedactError or RedactURL.
package client
