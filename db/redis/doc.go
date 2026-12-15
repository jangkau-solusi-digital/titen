// Package titenredis gives you a Redis (or Valkey) client that is traced, measured and safe by default, plus a
// distributed rate limiter that every replica of your service shares. You get a plain *redis.Client from
// github.com/redis/go-redis/v9, so everything you know about go-redis still works. Valkey speaks the same protocol,
// so point REDIS_URL at it and nothing else changes.
//
// # Quick start
//
// Call titen.Setup first, then build the client:
//
//	import (
//		"context"
//		"time"
//
//		"github.com/jangkau-solusi-digital/titen"
//		titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
//	)
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx) // first: the instrumentation binds to its providers
//		if err != nil {
//			return err
//		}
//		defer tel.Shutdown(context.WithoutCancel(ctx))
//
//		// REDIS_URL, or redis://127.0.0.1:6379/0
//		rdb, err := titenredis.NewClient(ctx, titenredis.WithName("cache"))
//		if err != nil {
//			return err
//		}
//		defer titenredis.Shutdown(context.WithoutCancel(ctx), rdb)
//
//		// Span "set": the command name, never the OTP.
//		return rdb.Set(ctx, "otp:user-42", "493817", 5*time.Minute).Err()
//	}
//
// [NewClient] pings the server once, so a wrong address or password fails at startup instead of on the first
// request. [Check] is a readiness check: pass it to server.WithReadinessCheck
// (github.com/jangkau-solusi-digital/titen/http/server) and /readyz reports the server not ready while Redis is unreachable.
//
// # What the defaults fix
//
// go-redis is great, but a few of its defaults bite in production:
//
//   - Context deadlines are ignored unless ContextTimeoutEnabled is set: a request with 200ms left can wait 3s on a
//     slow Redis. NewClient turns it on.
//   - MaxRetries 0 means "3 retries", not "none". NewClient sets 2 explicitly, and [WithMaxRetries](0) really means
//     no retries.
//   - redisotel records full commands by default, values included, so an OTP or a session token ends up in your
//     traces. NewClient records the command name only ([WithStatement] opts back in) and skips the caller frame,
//     which halves the tracing cost.
//
// # Configuration
//
// Options override the defaults; the address comes from [WithURL], else REDIS_URL, else the local default.
//
//	rdb, err := titenredis.NewClient(ctx,
//		titenredis.WithName("sessions"),
//		titenredis.WithTimeouts(2*time.Second, time.Second, time.Second),
//		titenredis.WithPoolSize(50),
//	)
//
// [WithOptions] hands you the *redis.Options after titen applied its defaults, right before the client is built,
// for TLS, a username or anything else titen has no option for.
//
// # Defaults
//
//   - Address: REDIS_URL, else redis://127.0.0.1:6379/0, so local development needs no setup. [WithURL].
//   - Dial timeout 5s: an unreachable server fails fast at startup and on reconnect. Read and write timeouts 3s:
//     a stuck server can't hold a request much longer than a slow command takes. [WithTimeouts].
//   - MaxRetries 2 with go-redis' backoff: a dropped connection or failover is retried, a dead server isn't
//     hammered. [WithMaxRetries].
//   - Pool size: go-redis' default, 10 per GOMAXPROCS, which fits most services. [WithPoolSize].
//   - Command arguments in spans: off, because arguments are often values you don't want in traces (OTPs, tokens,
//     personal data). [WithStatement].
//   - Client name on metrics: the server address. [WithName] gives it a readable name.
//   - Limiter key prefix: "titen:rl:", so limiter keys don't collide with your own data. [WithKeyPrefix].
//   - Shutdown timeout 5s, so a blocked command can't hang the process. [WithShutdownTimeout].
//
// The values are exported as constants ([DefaultURL], [DefaultDialTimeout], ...).
//
// # Telemetry
//
// Spans come from redisotel: one per command, named after it ("get", "set"), without arguments unless
// [WithStatement].
//
// titen records the semconv db.client.operation.duration (seconds) for every command, labelled so a dashboard can
// show "[cache] GET":
//
//   - db.system.name="redis", db.namespace (the database number) and db.client.connection.pool.name ([WithName], or
//     the server address),
//   - db.operation.name, the upper-case command ("GET", "HSET"), or "PIPELINE" for a pipeline or MULTI/EXEC,
//   - error.type when the command failed: "timeout", "canceled" or the Redis error prefix ("WRONGTYPE",
//     "MOVED"). A missing key (redis.Nil) is not a failure, and neither is the NOSCRIPT reply go-redis' Script.Run
//     gets before it falls back to EVAL.
//
// Connection setup go-redis sends on its own (HELLO, AUTH, SELECT, CLIENT ...) isn't measured. Keys and values never
// reach metrics, and each client keeps at most 256 distinct command names (then "_OTHER").
//
// redisotel adds the pool metrics (db.client.connections.usage, .max, .timeouts, .use_time, ...) with pool.name set
// to the same client name.
//
// # Distributed rate limiting
//
// [NewLimiter] returns a ratelimit.Limiter backed by Redis: a GCRA token bucket in one Lua script, so each decision
// is atomic and costs one round trip. Every replica asks the same Redis, which keeps one bucket per key and answers
// "allowed" or "retry after", so the limit holds across the fleet. Hand it to the HTTP server, the HTTP client, or
// both:
//
//	import (
//		"net/http"
//
//		"github.com/redis/go-redis/v9"
//
//		titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
//		"github.com/jangkau-solusi-digital/titen/http/client"
//		"github.com/jangkau-solusi-digital/titen/http/server"
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	func limited(rdb *redis.Client, h http.Handler) (*server.Server, *http.Client) {
//		inbound := titenredis.NewLimiter(rdb, ratelimit.PerSecond(100, 20)) // per client IP
//		outbound := titenredis.NewLimiter(rdb, ratelimit.PerSecond(50, 10)) // per downstream host
//
//		return server.New(h, server.WithRateLimiter(inbound)),
//			client.New(client.WithRateLimiter(outbound))
//	}
//
// Keys are stored as "titen:rl:<key>" ([WithKeyPrefix]). The script tolerates server clock steps (NTP, VM time
// sync): a clock jumping backwards never locks clients out.
//
// When Redis is unreachable, [Limiter.Allow] returns an error. The server and client fail open by default (the
// request goes through and a metric counts it). Pass server.WithRateLimitFailClosed or
// client.WithRateLimitFailClosed when over-limit traffic is worse than an outage.
//
// # Shutdown
//
// [Shutdown](ctx, rdb) waits until no command is in flight, then closes the client. It waits at most the shutdown
// timeout ([WithShutdownTimeout], default 5s) or ctx's deadline, whichever is sooner, and closes the client either
// way; on timeout the error wraps context.DeadlineExceeded and names how many connections were still busy. Calling
// it twice is harmless.
//
// Shut things down in this order: HTTP server, HTTP clients, background workers (River), databases and Redis,
// telemetry.
//
// # Gotchas
//
//   - Create the client after titen.Setup: the instrumentation binds to the providers at NewClient time.
//   - WithStatement records full commands, values included: never turn it on where keys or values hold secrets.
//   - WithOptions runs last, so it can undo titen's defaults (ContextTimeoutEnabled, MaxRetries); change only what
//     you need there.
package titenredis
