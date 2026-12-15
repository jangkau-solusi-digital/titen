// Package titengin builds a gin engine with titen's protections and telemetry already wired in: one span and
// one log line per request named after the route template, strict JSON, validation that actually runs, a client
// IP that can't be spoofed, and every http/server protection. Serve it with http/server and you're done.
//
// # Quick start
//
//	import (
//		"context"
//		"net/http"
//
//		"github.com/gin-gonic/gin"
//
//		"github.com/jangkau-solusi-digital/titen"
//		titengin "github.com/jangkau-solusi-digital/titen/http/gin"
//		"github.com/jangkau-solusi-digital/titen/http/server"
//		"github.com/jangkau-solusi-digital/titen/log"
//	)
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx)
//		if err != nil {
//			return err
//		}
//		defer func() { _ = tel.Shutdown(context.Background()) }()
//
//		opts := []server.Option{server.WithTrustedProxies("10.0.0.0/8")}
//
//		r := titengin.New(opts...)
//		r.GET("/orders/:id", func(c *gin.Context) {
//			log.Add(c, log.Str("order_id", c.Param("id"))) // on the request's log line
//			c.JSON(http.StatusOK, gin.H{"id": c.Param("id")})
//		})
//
//		return server.New(r, opts...).Run(ctx) // :8080 + admin :9090, drains on cancel
//	}
//
// [Option] is [server.Option]: pass the same options to New and to server.New, so the engine behaves the same
// however it is served.
//
// # Configuration
//
// Everything is configured with http/server options: body logging, rate limiting, CORS, timeouts, trusted
// proxies and the rest (see [server.Option] for the list and their defaults).
//
//	import (
//		titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
//		titengin "github.com/jangkau-solusi-digital/titen/http/gin"
//		"github.com/jangkau-solusi-digital/titen/http/server"
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	opts := []server.Option{
//		server.WithBodyLogging(server.BodyLogConfig{}),
//		server.WithRateLimiter(titenredis.NewLimiter(rdb, ratelimit.PerSecond(50, 20))),
//	}
//	r := titengin.New(opts...)
//	srv := server.New(r, opts...)
//
// Fields you attach with log.With or log.Add inside a gin handler land on the request's canonical log line, next
// to the logged bodies.
//
// [RegisterValidation] adds a custom rule to both struct tags. [Middleware] returns the titen stack as a
// gin.HandlerFunc if you build your own engine instead of calling New.
//
// # Defaults
//
// What New sets on top of gin.New(), and why:
//
//   - Middleware: the titen stack, reporting c.FullPath() as the route, so spans, metrics and log lines say
//     "GET /orders/:id" instead of a raw path.
//   - Client IP: SetTrustedProxies(nil), so gin never trusts X-Forwarded-For itself. c.ClientIP() returns the IP
//     http/server trusted (server.WithTrustedProxies), read from [server.ClientIPHeader], which the server always
//     overwrites, so a client can't spoof it.
//   - Context: ContextWithFallback, so a *gin.Context used as a context.Context carries the request deadline, the
//     trace and the canonical log line (log.Add(c, ...) works).
//   - Validation: both binding:"..." and validate:"..." struct tags are enforced, because gin silently ignores the
//     tag it isn't configured for and the struct then goes unvalidated. Errors use JSON field names ("email", not
//     "Email"), so they can go back to clients as is.
//   - JSON: unknown fields in request bodies are rejected, so a typo in a field name fails instead of being
//     silently dropped.
//   - Mode: gin.ReleaseMode unless GIN_MODE is set, because debug mode prints every route and a warning to stdout.
//
// Validation, strict JSON and the mode are gin package globals, set once by the first New.
//
// # How it fits with http/server
//
// Served by http/server, the server's stack (request ID, OpenTelemetry, canonical log line, recovery, security
// headers, CORS, body limit, body logging, deadline, bulkhead, rate limit) runs once in front of gin, and the
// engine only reports the matched route. There is exactly one server span per request.
//
// Served any other way (engine.Run, httptest, your own http.Server), the engine runs the same stack itself through
// [Middleware], so it is never unprotected.
//
// Either way, errors a handler attaches with c.Error are answered with [server.WriteErr] when the handler wrote
// nothing, and a handler that gives up at the request deadline without writing gets 503, as with net/http.
//
// # huma
//
// huma v2 mounts on the engine with humagin.New(r, huma.DefaultConfig(...)) and gets the same spans, metrics and
// log lines; huma passes the request context to operations, so log.Add works there too.
//
// # Telemetry
//
// The engine adds no signals of its own: spans, metrics and log lines are http/server's (see the server package's
// Telemetry section), named after the gin route template, for example a span "GET /orders/:id" with
// http.route="/orders/:id".
//
// # Shutdown
//
// Serve the engine with server.New(r, opts...).Run(ctx): Run drains on cancellation (/readyz turns 503, a drain
// delay, then a bounded Shutdown). engine.Run has no graceful shutdown, so keep it for local experiments.
//
// # Gotchas
//
//   - Pass the same options to New and server.New. Behind http/server the server's options are the ones in
//     effect; the engine's apply only when it is served on its own.
//   - Call New after titen.Setup, like server.New: the stack binds its instruments when it is built.
//   - Call RegisterValidation after New, which installs the validator.
//   - Don't add gin-contrib/timeout: it races with the handler and swallows panics. The request deadline is
//     already a context deadline.
//   - New changes gin's process-wide validator and JSON decoding, which also affects engines built with gin.New.
package titengin
