// Package titenpgx gives you a pgx v5 connection pool that is traced, measured and safely configured the moment you
// create it. Every query gets a span named after what it does ("SELECT orders", or the name you give it), per-query
// latency and pool saturation show up as metrics, slow queries get a log line, the pool limits are sane for a
// service running many replicas, and nothing sensitive (SQL literals, arguments) leaves the process unless you ask.
//
// Using sqlx? Package github.com/jangkau-solusi-digital/titen/db/sqlx runs on this same pool.
//
// # Quick start
//
// Call titen.Setup first, then build the pool:
//
//	import (
//		"context"
//		"os"
//
//		"github.com/jangkau-solusi-digital/titen"
//		titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
//	)
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx) // first: the tracer and metrics bind to its providers
//		if err != nil {
//			return err
//		}
//		defer tel.Shutdown(context.WithoutCancel(ctx))
//
//		pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
//		if err != nil {
//			return err
//		}
//		defer titenpgx.Shutdown(context.WithoutCancel(ctx), pool) // bounded, unlike pool.Close
//
//		var total int64
//		err = pool.QueryRow(ctx,
//			"SELECT coalesce(sum(amount), 0) FROM orders WHERE user_id = $1",
//			42,
//		).Scan(&total) // span "SELECT orders"
//
//		return err
//	}
//
// [NewPool] pings the database once, so a wrong host or password fails at startup instead of on the first request.
// [Check] is a readiness check: pass it to server.WithReadinessCheck (github.com/jangkau-solusi-digital/titen/http/server) and
// /readyz reports the server not ready while Postgres is unreachable.
//
// # What you get
//
// The pool's connection config carries titen's tracer. Every query, prepare, COPY and batch goes through it, and it
// feeds three outputs: a span named after the query, the db.client.operation.duration metric and the slow-query log
// line. The pool itself reports its connections and acquire wait times.
//
//   - A CLIENT span per query, named after its db.query.summary ("User/FindByEmail" or "SELECT users"), with the
//     semconv db.* attributes, the SQLSTATE on failure, and the SQL text with every literal replaced by "?".
//     Query arguments are never recorded. Spans only start under a recording parent.
//   - db.client.operation.duration per query name, operation and table, never with SQL text and with at most 1000
//     combinations per pool; and the pool metrics (connection count by state, max, wait time histogram).
//   - A warn line "slow query" for anything slower than 200ms, with operation, table, pool and trace ID, but
//     without SQL text or arguments.
//   - statement_timeout 30s on every connection, so a runaway query can't hold a connection forever.
//   - A pool sized for many replicas, and connection lifetimes with jitter.
//   - [Shutdown] that never hangs, even when a connection leaked.
//
// # Configuration
//
// Every setting resolves in this order: option, then the DSN parameter, then titen's default. So
// "?pool_max_conns=10" in DATABASE_URL works, and [WithMaxConns](16) in code beats it.
//
//	pool, err := titenpgx.NewPool(ctx, dsn,
//		titenpgx.WithMaxConns(16),
//		titenpgx.WithSlowQuery(500*time.Millisecond),
//		titenpgx.WithPoolName("orders-primary"),
//	)
//
// Need a pgxpool setting titen has no option for? [Config](dsn, opts...) returns the *pgxpool.Config with
// everything applied (tracer included); tweak it and build the pool with pgxpool.NewWithConfig. That pool misses
// only the db.client.connection.* metrics.
//
// # Naming queries
//
// Give a query a name and it shows up under that name on spans, metrics and slow-query lines, so a dashboard
// reads "User/FindByEmail" instead of "SELECT users". Use a sqlc-style comment at the top of the statement:
//
//	const findUserByEmail = `-- name: User/FindByEmail :one
//	SELECT id, email FROM users WHERE email = $1`
//
// or name everything run with a context, with [WithQueryName]:
//
//	ctx = titenpgx.WithQueryName(ctx, "User/FindByEmail")
//	err := pool.QueryRow(ctx, "SELECT id, email FROM users WHERE email = $1", email).Scan(&id, &email)
//
// The comment wins over the context. sqlc already writes "-- name: X :one" comments, so sqlc queries are named for
// free. Names are at most 128 characters of letters, digits and "_ . / : -"; others are ignored. Unnamed queries are
// summarized as "{operation} {table}".
//
// # Defaults
//
// Each line gives the default, why it is the default, then the option and the DSN parameter that change it.
//
//   - MaxConns: 4 × GOMAXPROCS, at most 32. Enough to keep the CPUs busy while queries wait on the network, few
//     enough that many replicas don't exhaust the server's max_connections. [WithMaxConns], pool_max_conns.
//   - MinConns: 0, so an idle replica costs the server nothing. [WithMinConns], pool_min_conns.
//   - MaxConnLifetime: 30m plus up to 5m jitter. Connections rebalance after a failover, and the jitter keeps them
//     from all reconnecting at once. [WithConnMaxLifetime], pool_max_conn_lifetime and
//     pool_max_conn_lifetime_jitter.
//   - MaxConnIdleTime: 5m, closing connections left over from a traffic spike. [WithConnMaxIdleTime],
//     pool_max_conn_idle_time.
//   - HealthCheckPeriod: 30s, so a dead idle connection is dropped before a query borrows it.
//     [WithHealthCheckPeriod], pool_health_check_period.
//   - Connect timeout: 5s, so an unreachable server fails fast, TLS and authentication included.
//     [WithConnectTimeout], connect_timeout.
//   - statement_timeout: 30s as a session parameter, so a runaway query can't hold a connection and its locks
//     forever. [WithStatementTimeout] (0 turns it off), statement_timeout or options=-c statement_timeout=....
//   - Slow-query log: 200ms, far above a healthy indexed query and well below the timeout. [WithSlowQuery] (<= 0
//     turns it off).
//   - SQL text in spans: sanitized, every literal becomes "?", so an email in a WHERE clause never reaches your
//     traces. [WithStatement] records the raw text, [WithoutQueryText] none.
//   - pool.acquire spans: off. They double the span count, and the wait-time histogram already shows saturation.
//     [WithAcquireSpans].
//   - Pool name on metrics: "host:port/database". [WithPoolName].
//   - Shutdown timeout: 5s, so a leaked connection can't hang the process. [WithShutdownTimeout].
//
// The numbers are exported as constants ([DefaultMaxConnsCap], [DefaultStatementTimeout], ...), and
// [DefaultMaxConns] computes the pool size for the current GOMAXPROCS.
//
// # Telemetry
//
// Tracing is otelpgx composed with titen's own tracer on ConnConfig.Tracer. titen parses each statement once with
// a small allocation-free lexer (it handles comments, string literals, dollar quoting, CTEs and subqueries) to find
// the operation and the first table, names the span after db.query.summary and adds db.operation.name,
// db.collection.name, db.query.summary, db.response.status_code and error.type; otelpgx adds db.system.name,
// db.namespace and server.*. A failed query also sets the span status to Error. Spans are only created under a
// recording parent, so background pings don't start orphan traces. COPY is "COPY {table}"; a prepare is
// "prepare {summary}"; a batch is one "BATCH" operation. The tracer costs about 1µs per query, invisible next to a
// network round trip.
//
// db.query.text holds the statement with string, number and dollar-quoted literals replaced by "?" and comments
// removed, so "WHERE email = 'a@b.c' AND id = $1" becomes "WHERE email = ? AND id = $1". [WithStatement] records
// the raw text instead; [WithoutQueryText] records none. Query arguments are never recorded.
//
// Metrics never carry SQL text, whatever you set. db.client.operation.duration (seconds) is recorded by titen
// (otelpgx's own metrics are switched off) with:
//
//   - db.system.name, db.namespace and db.client.connection.pool.name,
//   - db.operation.name, from a fixed keyword list (unknown statements get none),
//   - db.collection.name, the first table,
//   - db.query.summary, the query name or "{operation} {table}",
//   - error.type and db.response.status_code (the SQLSTATE) when the query failed; sql.ErrNoRows isn't a failure.
//
// Each pool keeps at most 1000 distinct operation/table/name combinations; past that, new ones are folded into
// db.query.summary="_OTHER", so dynamically generated table names can't explode your series count.
//
// Pool metrics, labelled with db.client.connection.pool.name ("host:port/database" or [WithPoolName]):
//
//   - db.client.connection.count{db.client.connection.state=idle|used}
//   - db.client.connection.max
//   - db.client.connection.wait_time, a histogram (seconds) of how long each acquire waited for a connection
//
// In Prometheus, operation latency is db_client_operation_duration_seconds with the labels db_query_summary,
// db_operation_name, db_collection_name, db_client_connection_pool_name, db_namespace and error_type, so a panel
// legend like {{db_query_summary}} reads "User/FindByEmail".
//
// The slow-query line carries db_operation, db_table, db_query (the name, when there is one), db_status_code,
// db_pool, duration_ms, threshold_ms and the trace ID from ctx.
//
// # Shutdown
//
// pgxpool.Pool.Close blocks until every acquired connection comes back, possibly forever. [Shutdown](ctx, pool) runs
// Close in the background and returns when it finished or after the shutdown timeout ([WithShutdownTimeout] at
// NewPool, default 5s; a sooner ctx deadline wins). On timeout the error wraps context.DeadlineExceeded and says
// how many connections were still acquired. New Acquire calls fail at once from the moment it starts. Shutdown
// unregisters the pool's metric callbacks and is safe to call twice. Pools not built by NewPool get the default.
//
// Shut things down in this order: HTTP server, HTTP clients, background workers (River), databases, telemetry.
//
// # Gotchas
//
//   - Build the pool after titen.Setup: otelpgx and the pool metrics bind to the MeterProvider at NewPool time.
//   - statement_timeout is a startup parameter. PgBouncer in transaction mode rejects it unless it is listed in
//     ignore_startup_parameters; there, use WithStatementTimeout(0) and set the timeout on the role instead
//     (ALTER ROLE app SET statement_timeout = '30s').
//   - Exec with no arguments uses the simple protocol, which runs stacked statements ("SELECT 1; DROP TABLE x").
//     Never build SQL by string concatenation; pass values as $1, $2, ... arguments.
//   - Batch statements keep otelpgx's span name (the operation only) and no SQL text; titen can't see which batch
//     item ended. The batch as a whole is measured as one "BATCH" operation.
package titenpgx
