package titenpgx

import "time"

// WithAcquireSpans adds a "pool.acquire" span before every query. Off by default: it doubles the span count, and
// the db.client.connection.wait_time histogram already shows pool saturation.
func WithAcquireSpans() Option {
	return func(c *config) { c.acquireSpans = true }
}

// WithConnMaxIdleTime closes connections idle for longer than d (default 5m).
func WithConnMaxIdleTime(d time.Duration) Option {
	return func(c *config) { c.maxConnIdleTime = &d }
}

// WithConnMaxLifetime closes connections after d plus a random jitter in [0, jitter) (default 30m + 5m), so
// connections rebalance after a failover and don't all reconnect at once.
func WithConnMaxLifetime(d, jitter time.Duration) Option {
	return func(c *config) {
		c.maxConnLifetime = &d
		c.maxConnLifetimeJitter = &jitter
	}
}

// WithConnectTimeout bounds establishing a connection, TLS and authentication included (default 5s).
func WithConnectTimeout(d time.Duration) Option {
	return func(c *config) { c.connectTimeout = &d }
}

// WithHealthCheckPeriod sets how often idle connections are checked (default 30s).
func WithHealthCheckPeriod(d time.Duration) Option {
	return func(c *config) { c.healthCheckPeriod = &d }
}

// WithMaxConns sets the maximum pool size (default 4 × GOMAXPROCS, at most 32).
func WithMaxConns(n int32) Option {
	return func(c *config) { c.maxConns = &n }
}

// WithMinConns keeps at least n connections open (default 0).
func WithMinConns(n int32) Option {
	return func(c *config) { c.minConns = &n }
}

// WithPoolName sets db.client.connection.pool.name on connection metrics and db_pool on slow-query lines
// (default "host:port/database").
func WithPoolName(name string) Option {
	return func(c *config) { c.poolName = name }
}

// WithShutdownTimeout bounds how long Shutdown waits for acquired connections to be released (default 5s). NewPool
// remembers it for the pool; a sooner ctx deadline passed to Shutdown wins. A value <= 0 keeps the default.
func WithShutdownTimeout(d time.Duration) Option {
	return func(c *config) { c.shutdownTimeout = d }
}

// WithSlowQuery sets the duration above which a query is logged at warn level (default 200ms). d <= 0 turns the
// log off.
func WithSlowQuery(d time.Duration) Option {
	return func(c *config) { c.slowQuery = d }
}

// WithStatement records the raw SQL text on spans (db.query.text), literals included. By default titen records
// a sanitized copy instead: string and number literals become "?" and comments are dropped, so an email in a WHERE
// clause or a token in an UPDATE never reaches your traces. Query arguments are never recorded, and metrics never
// carry SQL text either way.
func WithStatement() Option {
	return func(c *config) { c.statement = true }
}

// WithStatementTimeout sets the statement_timeout session parameter (default 30s; 0 turns it off). It overrides a
// statement_timeout in the DSN.
func WithStatementTimeout(d time.Duration) Option {
	return func(c *config) { c.statementTimeout = &d }
}

// WithoutQueryText records no db.query.text on spans, not even the sanitized one. Spans keep their name,
// db.query.summary, db.operation.name and db.collection.name.
func WithoutQueryText() Option {
	return func(c *config) { c.noQueryText = true }
}

// newConfig applies opts over titen's defaults.
func newConfig(opts []Option) config {
	c := config{slowQuery: DefaultSlowQuery}
	for _, o := range opts {
		o(&c)
	}

	if c.shutdownTimeout <= 0 {
		c.shutdownTimeout = DefaultShutdownTimeout
	}

	return c
}
