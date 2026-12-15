package titenpgx

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// NewPool parses dsn, applies titen's defaults and options, opens the pool, registers its connection metrics and
// pings the database once, so a wrong DSN or password fails at startup rather than on the first request.
func NewPool(ctx context.Context, dsn string, opts ...Option) (*pgxpool.Pool, error) {
	cfg := newConfig(opts)

	pc, name, err := build(dsn, cfg)
	if err != nil {
		return nil, err
	}

	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, errs.Wrap(err, "titenpgx: open pool")
	}

	reg, err := observePool(pool, name)
	if err != nil {
		pool.Close()

		return nil, errs.Wrap(err, "titenpgx: pool metrics")
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		_ = reg.Unregister()

		return nil, errs.Wrap(err, "titenpgx: ping")
	}

	track(pool, &poolState{timeout: cfg.shutdownTimeout, reg: reg})

	return pool, nil
}

// Config returns the pool configuration NewPool would use: defaults, options and the tracer (spans, operation
// metrics, slow-query log) are applied. It is the escape hatch for settings titen has no option for; pools built
// from it with pgxpool.NewWithConfig don't get the db.client.connection.* metrics.
func Config(dsn string, opts ...Option) (*pgxpool.Config, error) {
	pc, _, err := build(dsn, newConfig(opts))

	return pc, err
}

// PoolName returns the db.client.connection.pool.name used for a connection config: WithPoolName if given,
// otherwise "host:port/database".
func PoolName(cc *pgx.ConnConfig, opts ...Option) string {
	return poolName(cc, newConfig(opts))
}

// Check returns a health check for /readyz: it acquires a connection and pings the server.
func Check(pool *pgxpool.Pool) func(context.Context) error {
	return func(ctx context.Context) error { return pool.Ping(ctx) }
}

// DefaultMaxConns is 4 × GOMAXPROCS, at most 32: enough to keep the CPUs busy while queries wait on the network,
// small enough that many replicas don't exhaust max_connections on the server.
func DefaultMaxConns() int32 {
	n := min(DefaultMaxConnsPerCPU*runtime.GOMAXPROCS(0), DefaultMaxConnsCap)

	return int32(n) //nolint:gosec // bounded by DefaultMaxConnsCap
}

// build parses dsn and applies cfg on top of it. It returns the pool config and the pool name for metrics.
func build(dsn string, cfg config) (*pgxpool.Config, string, error) {
	// pgxpool.ParseConfig fills in its own defaults and deletes the pool_* parameters, so parse once more to learn
	// which settings the DSN set explicitly: those win over titen's defaults.
	raw, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, "", errs.Wrap(err, "titenpgx: parse DSN")
	}

	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, "", errs.Wrap(err, "titenpgx: parse DSN")
	}

	inDSN := func(key string) bool {
		_, ok := raw.RuntimeParams[key]

		return ok
	}
	applyPoolSettings(pc, cfg, inDSN)
	applyConnSettings(pc.ConnConfig, cfg, inDSN)

	name := poolName(pc.ConnConfig, cfg)
	pc.ConnConfig.Tracer = newTracer(cfg, name, pc.ConnConfig.Database)

	return pc, name, nil
}

// applyPoolSettings resolves the pgxpool limits: option, then DSN pool_* parameter, then titen's default.
func applyPoolSettings(pc *pgxpool.Config, cfg config, inDSN func(string) bool) {
	pc.MaxConns = pick(cfg.maxConns, inDSN("pool_max_conns"), pc.MaxConns, DefaultMaxConns())
	pc.MinConns = pick(cfg.minConns, inDSN("pool_min_conns"), pc.MinConns, DefaultMinConns)
	pc.MaxConnLifetime = pick(cfg.maxConnLifetime, inDSN("pool_max_conn_lifetime"),
		pc.MaxConnLifetime, DefaultMaxConnLifetime)
	pc.MaxConnLifetimeJitter = pick(cfg.maxConnLifetimeJitter, inDSN("pool_max_conn_lifetime_jitter"),
		pc.MaxConnLifetimeJitter, DefaultMaxConnLifetimeJitter)
	pc.MaxConnIdleTime = pick(cfg.maxConnIdleTime, inDSN("pool_max_conn_idle_time"),
		pc.MaxConnIdleTime, DefaultMaxConnIdleTime)
	pc.HealthCheckPeriod = pick(cfg.healthCheckPeriod, inDSN("pool_health_check_period"),
		pc.HealthCheckPeriod, DefaultHealthCheckPeriod)
}

// applyConnSettings sets the connect timeout and the statement_timeout session parameter.
func applyConnSettings(cc *pgx.ConnConfig, cfg config, inDSN func(string) bool) {
	cc.ConnectTimeout = pick(cfg.connectTimeout, cc.ConnectTimeout != 0, cc.ConnectTimeout, DefaultConnectTimeout)

	// statement_timeout is sent as a startup parameter, so it applies to every statement on every connection,
	// including those run through database/sql. A value in the DSN (statement_timeout=... or options=-c ...) wins.
	inOptions := strings.Contains(cc.RuntimeParams["options"], "statement_timeout")
	switch {
	case cfg.statementTimeout != nil:
		cc.RuntimeParams["statement_timeout"] = millis(*cfg.statementTimeout)
	case inDSN("statement_timeout") || inOptions:
	default:
		cc.RuntimeParams["statement_timeout"] = millis(DefaultStatementTimeout)
	}
}

func poolName(cc *pgx.ConnConfig, cfg config) string {
	if cfg.poolName != "" {
		return cfg.poolName
	}

	return cc.Host + ":" + strconv.Itoa(int(cc.Port)) + "/" + cc.Database
}

// pick resolves a setting: option, then the DSN's value, then titen's default.
func pick[T any](opt *T, inDSN bool, dsnValue, def T) T {
	switch {
	case opt != nil:
		return *opt
	case inDSN:
		return dsnValue
	default:
		return def
	}
}

func millis(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10)
}
