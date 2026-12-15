// Package ratelimit is the one small interface titen's HTTP and gRPC servers and clients speak, plus a fast
// in-memory implementation. Hand a [Limiter] to a server and excess requests are rejected (429 with Retry-After
// over HTTP); hand it to a client and it waits for its turn instead of hammering a downstream quota.
//
// # Quick start
//
// Usually you don't call Allow yourself: hand the limiter to a titen server or client and it does. Here with
// github.com/jangkau-solusi-digital/titen/http/server:
//
//	import (
//		"context"
//		"net/http"
//
//		"github.com/jangkau-solusi-digital/titen/http/server"
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	func run(ctx context.Context, h http.Handler) error {
//		limiter := ratelimit.NewMemory(ratelimit.PerSecond(100, 20)) // 100 requests/s per client, bursts of 20
//
//		return server.New(h, server.WithRateLimiter(limiter)).Run(ctx)
//	}
//
// Calling it yourself looks like this:
//
//	import (
//		"context"
//		"net/http"
//		"strconv"
//
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	var limiter = ratelimit.NewMemory(ratelimit.PerSecond(10, 5)) // 10 events per second, bursts of 5
//
//	func allow(ctx context.Context, w http.ResponseWriter, clientIP string) bool {
//		res, err := limiter.Allow(ctx, clientIP)
//		if err != nil {
//			return true // the store failed: here we fail open
//		}
//
//		if !res.Allowed {
//			w.Header().Set("Retry-After", strconv.Itoa(res.RetryAfterSeconds()))
//			w.WriteHeader(http.StatusTooManyRequests)
//		}
//
//		return res.Allowed
//	}
//
// # Pick your store
//
// Every limiter answers the same question: may one more event for this key (a client IP, a host, a tenant) go
// through right now?
//
//   - Memory, from [NewMemory]: use it with one replica, or when "roughly N per pod" is fine. Fast and
//     dependency-free, but every replica counts on its own: with 5 pods and a limit of 100 rps per client, a client
//     can get 500 rps.
//   - Redis or Valkey, from titenredis.NewLimiter in github.com/jangkau-solusi-digital/titen/db/redis: use it when the limit must
//     hold across every replica.
//   - Your own: anything with an Allow method is a [Limiter], so a quota service you already run plugs in too.
//
// The shared store is a one-line swap in the server above (titenredis is github.com/jangkau-solusi-digital/titen/db/redis, rdb a
// go-redis client):
//
//	limiter := titenredis.NewLimiter(rdb, ratelimit.PerSecond(100, 20))
//
// # Configuration
//
// A [Limit] is a token bucket: Rate events per second on average, with bursts of up to Burst. Build it with
// [PerSecond] or [PerMinute]:
//
//	ratelimit.PerSecond(10, 5)  // 10 per second, bursts of 5
//	ratelimit.PerMinute(60, 10) // 1 per second on average, bursts of 10
//
// The memory limiter takes two options: [WithMaxKeys] bounds how many keys it tracks, and [WithIdleTTL] sets when
// an idle bucket is forgotten.
//
//	l := ratelimit.NewMemory(ratelimit.PerSecond(10, 5),
//		ratelimit.WithMaxKeys(10_000),
//		ratelimit.WithIdleTTL(time.Minute),
//	)
//
// # Defaults
//
//   - Keys tracked: 100,000 ([DefaultMaxKeys]), the least recently used evicted beyond it. A flood of distinct keys
//     (spoofed IPs, random user IDs) can't grow memory without limit.
//   - Idle bucket TTL: 10 minutes ([DefaultIdleTTL]). An idle bucket has refilled, so forgetting it changes no
//     decision and frees its memory.
//   - A rejected event doesn't consume a token, so a client hammering a limit isn't pushed further into the
//     future: it gets in as soon as its bucket refills.
//
// # Telemetry
//
// The package records nothing itself, and has no OpenTelemetry dependency. The modules that call the [Limiter]
// do: the HTTP server's 429s show up in its request metrics and logs, the gRPC server counts rejections in
// titen.grpc.server.rejected, and the HTTP and gRPC clients put the time they waited for a slot on their spans.
//
// # Gotchas
//
//   - The memory limiter only limits the process it runs in; see Pick your store.
//   - An error from Allow means no decision could be made (the shared store is down). The memory limiter never
//     returns one. titen's servers and clients fail open by default; their WithRateLimitFailClosed option changes
//     that.
//   - [Result.RetryAfterSeconds] rounds up and is at least 1, as the Retry-After header expects.
//   - A burst of 0 lets nothing through: every Allow is rejected with a one-second retry.
package ratelimit
