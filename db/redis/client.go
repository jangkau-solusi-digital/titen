package titenredis

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/weakmap"
)

// pollInterval is how often Shutdown checks for commands still in flight.
const pollInterval = 25 * time.Millisecond

// shutdownTimeouts remembers each client's shutdown timeout without keeping the client alive.
var shutdownTimeouts weakmap.Map[redis.Client, time.Duration]

// NewClient builds a traced, measured go-redis client with production defaults and pings the server once, so a
// wrong address or password fails at startup instead of on the first request. Call it after titen.Setup.
func NewClient(ctx context.Context, opts ...Option) (*redis.Client, error) {
	cfg := newConfig(opts)

	ro, err := redisOptions(cfg)
	if err != nil {
		return nil, err
	}

	rdb := redis.NewClient(ro)
	if err := instrument(rdb, cfg); err != nil {
		_ = rdb.Close()
		return nil, err
	}

	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, errs.Wrap(err, "titenredis: ping %s", ro.Addr)
	}

	shutdownTimeouts.LoadOrStore(rdb, cfg.shutdownTimeout, nil)

	return rdb, nil
}

// Check returns a readiness check (for server.WithReadinessCheck) that pings the server.
func Check(rdb redis.UniversalClient) func(context.Context) error {
	return func(ctx context.Context) error { return rdb.Ping(ctx).Err() }
}

// Shutdown waits until no command is in flight (connections all idle), then closes the client. It waits at most the
// shutdown timeout (WithShutdownTimeout, default 5s) or ctx's deadline, whichever is sooner, and closes the client
// either way; on timeout the error names how many connections were still busy. Calling it again is harmless.
func Shutdown(ctx context.Context, rdb *redis.Client) error {
	if rdb == nil {
		return nil
	}

	timeout, ok := shutdownTimeouts.Load(rdb)
	if !ok {
		timeout = DefaultShutdownTimeout
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	waitErr := waitIdle(ctx, rdb)
	closeErr := rdb.Close()

	if waitErr != nil {
		return waitErr
	}

	if closeErr != nil && !errors.Is(closeErr, redis.ErrClosed) {
		return errs.Wrap(closeErr, "titenredis: close")
	}

	return nil
}

// redisOptions turns the config into go-redis options, applying titen's defaults and then WithOptions.
func redisOptions(cfg config) (*redis.Options, error) {
	ro, err := redis.ParseURL(cfg.url)
	if err != nil {
		return nil, errs.Wrap(err, "titenredis: parse URL")
	}

	ro.ContextTimeoutEnabled = true // without it go-redis ignores ctx deadlines
	ro.MaxRetries = *cfg.maxRetries
	if ro.MaxRetries == 0 {
		ro.MaxRetries = -1 // go-redis: -1 disables retries, 0 would mean 3
	}

	ro.DialTimeout = cfg.dialTimeout
	ro.ReadTimeout = cfg.readTimeout
	ro.WriteTimeout = cfg.writeTimeout

	if cfg.poolSize > 0 {
		ro.PoolSize = cfg.poolSize
	}

	if cfg.customize != nil {
		cfg.customize(ro)
	}

	return ro, nil
}

// instrument adds tracing (command names only, unless WithStatement), redisotel's pool metrics and titen's
// per-command duration.
func instrument(rdb *redis.Client, cfg config) error {
	err := redisotel.InstrumentTracing(rdb,
		redisotel.WithDBStatement(cfg.statement),
		redisotel.WithCallerEnabled(false),
	)
	if err != nil {
		return errs.Wrap(err, "titenredis: tracing")
	}

	name := cfg.name
	if name == "" {
		name = rdb.Options().Addr
	}

	if err := redisotel.InstrumentMetrics(rdb, redisotel.WithPoolName(name)); err != nil {
		return errs.Wrap(err, "titenredis: metrics")
	}

	rdb.AddHook(newCommandHook(name, rdb.Options().DB))

	return nil
}

// waitIdle polls the pool until every connection is idle or ctx ends.
func waitIdle(ctx context.Context, rdb *redis.Client) error {
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()

	for {
		busy := busyConns(rdb)
		if busy == 0 {
			return nil
		}

		select {
		case <-ctx.Done():
			return errs.Wrap(ctx.Err(), "titenredis: shutdown: %d connections still busy", busy)
		case <-tick.C:
		}
	}
}

// busyConns is the number of pool connections in use.
func busyConns(rdb *redis.Client) uint32 {
	st := rdb.PoolStats()
	if st.TotalConns <= st.IdleConns {
		return 0
	}

	return st.TotalConns - st.IdleConns
}
