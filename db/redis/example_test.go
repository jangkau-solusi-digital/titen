package titenredis_test

import (
	"context"
	"crypto/tls"
	"os"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/jangkau-solusi-digital/titen"
	titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// A service sets up telemetry first, then builds the client, and shuts down in reverse order.
func Example() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "otp store failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: the client binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	// REDIS_URL, or redis://127.0.0.1:6379/0
	rdb, err := titenredis.NewClient(ctx, titenredis.WithName("cache"))
	if err != nil {
		return errs.Wrap(err, "connect to redis")
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), rdb) }()

	// The span is named "set"; the OTP never reaches your traces.
	if err := rdb.Set(ctx, "otp:user-42", "493817", 5*time.Minute).Err(); err != nil {
		return errs.Wrap(err, "store otp")
	}

	return nil
}

// NewClient applies titen's defaults, pings the server once and returns a plain *redis.Client.
func ExampleNewClient() {
	ctx := context.Background()

	rdb, err := titenredis.NewClient(ctx) // REDIS_URL, or redis://127.0.0.1:6379/0
	if err != nil {
		return
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), rdb) }()

	// The span is named "set"; the OTP never reaches your traces.
	_ = rdb.Set(ctx, "otp:user-42", "493817", 5*time.Minute).Err()
}

// WithName labels the client's metrics, so dashboards read "[cache] GET" and "[sessions] HSET" instead of two
// server addresses.
func ExampleWithName() {
	ctx := context.Background()

	cache, err := titenredis.NewClient(ctx, titenredis.WithName("cache"))
	if err != nil {
		return
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), cache) }()

	// db.client.operation.duration{db.client.connection.pool.name="cache", db.operation.name="GET"}
	_ = cache.Get(ctx, "product:42").Err()
}

// WithTimeouts, WithMaxRetries and WithPoolSize tune the connection; zero options are already safe.
func ExampleWithTimeouts() {
	ctx := context.Background()

	rdb, err := titenredis.NewClient(ctx,
		titenredis.WithName("sessions"),
		// Dial, read and write.
		titenredis.WithTimeouts(2*time.Second, time.Second, time.Second),
		// No retries at all: go-redis' own 0 means 3.
		titenredis.WithMaxRetries(0),
		titenredis.WithPoolSize(50),
	)
	if err != nil {
		return
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), rdb) }()
}

// WithOptions reaches the *redis.Options titen built, for TLS, a username or anything else without an option.
// It runs last, so change only what you need.
func ExampleWithOptions() {
	ctx := context.Background()

	rdb, err := titenredis.NewClient(ctx,
		titenredis.WithURL("rediss://cache.internal:6380/0"),
		titenredis.WithOptions(func(o *redis.Options) {
			o.Username = "orders"
			o.Password = os.Getenv("REDIS_PASSWORD")
			o.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13}
		}),
	)
	if err != nil {
		return
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), rdb) }()
}

// Check pings Redis, bounded by the caller's context. Pass it to the HTTP server's readiness probe:
// server.WithReadinessCheck("redis", titenredis.Check(rdb)).
func ExampleCheck() {
	ctx := context.Background()

	rdb, err := titenredis.NewClient(ctx)
	if err != nil {
		return
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), rdb) }()

	checkCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	if err := titenredis.Check(rdb)(checkCtx); err != nil {
		log.Warn(ctx, "redis not ready", log.Err(err))
	}
}

// The limiter is a ratelimit.Limiter: pass it to server.WithRateLimiter or client.WithRateLimiter, or ask it
// directly. Every replica using the same Redis shares the quota.
func ExampleNewLimiter() {
	ctx := context.Background()

	rdb, err := titenredis.NewClient(ctx, titenredis.WithURL("redis://valkey:6379/0"))
	if err != nil {
		return
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), rdb) }()

	limiter := titenredis.NewLimiter(rdb, ratelimit.PerSecond(50, 10))

	res, err := limiter.Allow(ctx, "payments-api")
	if err != nil {
		return // Redis unreachable: fail open or closed, your call
	}
	if !res.Allowed {
		time.Sleep(res.RetryAfter)
	}
}
