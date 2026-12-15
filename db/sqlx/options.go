package titensqlx

import (
	"time"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
)

// WithAcquireSpans adds a "pool.acquire" span before every query (off by default). See titenpgx.WithAcquireSpans.
func WithAcquireSpans() Option {
	return titenpgx.WithAcquireSpans()
}

// WithConnMaxIdleTime closes connections idle for longer than d (default 5m).
func WithConnMaxIdleTime(d time.Duration) Option {
	return titenpgx.WithConnMaxIdleTime(d)
}

// WithConnMaxLifetime closes connections after d plus a random jitter in [0, jitter) (default 30m + 5m).
func WithConnMaxLifetime(d, jitter time.Duration) Option {
	return titenpgx.WithConnMaxLifetime(d, jitter)
}

// WithConnectTimeout bounds establishing a connection, TLS and authentication included (default 5s).
func WithConnectTimeout(d time.Duration) Option {
	return titenpgx.WithConnectTimeout(d)
}

// WithHealthCheckPeriod sets how often the pool checks idle connections (default 30s).
func WithHealthCheckPeriod(d time.Duration) Option {
	return titenpgx.WithHealthCheckPeriod(d)
}

// WithMaxConns sets the maximum pool size (default 4 × GOMAXPROCS, at most 32). It bounds sqlx, PgxConn and
// anything else on Pool(db), River included.
func WithMaxConns(n int32) Option {
	return titenpgx.WithMaxConns(n)
}

// WithMinConns keeps at least n connections open (default 0).
func WithMinConns(n int32) Option {
	return titenpgx.WithMinConns(n)
}

// WithPoolName sets db.client.connection.pool.name on connection metrics (default "host:port/database").
func WithPoolName(name string) Option {
	return titenpgx.WithPoolName(name)
}

// WithShutdownTimeout bounds how long Shutdown waits for connections to come back (default 5s). A sooner ctx
// deadline passed to Shutdown wins. A value <= 0 keeps the default.
func WithShutdownTimeout(d time.Duration) Option {
	return titenpgx.WithShutdownTimeout(d)
}

// WithSlowQuery sets the duration above which a query is logged at warn level (default 200ms). d <= 0 turns the
// log off.
func WithSlowQuery(d time.Duration) Option {
	return titenpgx.WithSlowQuery(d)
}

// WithStatement records the raw SQL text (db.query.text) on spans, literals included, instead of the sanitized
// copy recorded by default. Query arguments are never recorded, and metrics never carry SQL text.
func WithStatement() Option {
	return titenpgx.WithStatement()
}

// WithStatementTimeout sets the statement_timeout session parameter (default 30s; 0 turns it off).
func WithStatementTimeout(d time.Duration) Option {
	return titenpgx.WithStatementTimeout(d)
}

// WithoutQueryText records no db.query.text on spans, not even the sanitized one.
func WithoutQueryText() Option {
	return titenpgx.WithoutQueryText()
}
