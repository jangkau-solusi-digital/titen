// Package titensqlx gives you a jmoiron/sqlx database that is traced, measured and safely configured, running on
// one pgx pool you can share with River or raw pgx code. Keep writing Get, Select and NamedExec: every call and
// transaction gets a span named after what it does ("SELECT orders"), pool metrics, slow-query logs and the
// defaults of github.com/jangkau-solusi-digital/titen/db/pgx.
//
// # Quick start
//
// Call titen.Setup first, then open the database:
//
//	import (
//		"context"
//		"os"
//
//		"github.com/jangkau-solusi-digital/titen"
//		titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
//	)
//
//	type Order struct {
//		ID     int64  `db:"id"`
//		Status string `db:"status"`
//	}
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx) // first: the tracer and metrics bind to its providers
//		if err != nil {
//			return err
//		}
//		defer tel.Shutdown(context.WithoutCancel(ctx))
//
//		db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
//		if err != nil {
//			return err
//		}
//		defer titensqlx.Shutdown(context.WithoutCancel(ctx), db) // closes the database, then the pool
//
//		var o Order
//
//		// Span "SELECT orders", with db.query.text and the SQLSTATE on failure.
//		return db.GetContext(ctx, &o, "SELECT id, status FROM orders WHERE id = $1", 42)
//	}
//
// [Open] pings the database once, so a bad DSN fails at startup. [Check] is a readiness check: pass it to
// server.WithReadinessCheck (github.com/jangkau-solusi-digital/titen/http/server) and /readyz reports the server not ready while
// Postgres is unreachable.
//
// # What you get
//
// [Open] builds a titenpgx pool (defaults, options, tracer, pool metrics, one ping so a bad DSN fails at startup)
// and puts database/sql on top of it with stdlib.OpenDBFromPool:
//
//	sqlx.DB → database/sql → pgx stdlib driver → pgxpool.Pool (titenpgx: tracer, metrics, limits)
//
// So there is exactly one pool. database/sql keeps no idle connections of its own: every query borrows a
// connection from pgxpool and gives it back, and MaxConns is enforced by pgxpool for everyone using it. sqlx and
// River's insert-only client go through database/sql; raw pgx code and River's workers use the pool directly; all
// of them share its spans, metrics and slow-query log.
//
//   - [Pool](db) returns that *pgxpool.Pool, for River's riverpgxv5 driver or raw pgx work.
//   - [FromPool](pool) wraps a pool you built yourself (ideally with titenpgx.NewPool).
//   - [PgxConn](ctx, db, fn) hands fn the native *pgx.Conn for COPY, batches and LISTEN, traced like any query.
//   - NUMERIC and shopspring/decimal.Decimal work through database/sql's Scanner and Valuer with no adapter.
//
// # Configuration
//
// The options are titenpgx's ([Option] is an alias), and every one of them applies. Settings resolve as option,
// then DSN parameter, then titen default, so "?pool_max_conns=10" in DATABASE_URL works too.
//
//	db, err := titensqlx.Open(ctx, dsn,
//		titensqlx.WithMaxConns(16),
//		titensqlx.WithSlowQuery(500*time.Millisecond),
//	)
//
// # Defaults
//
// The defaults are titenpgx's, and so are the reasons for them:
//
//   - MaxConns: 4 × GOMAXPROCS, at most 32, shared by sqlx, PgxConn and everything on Pool(db). Enough to keep the
//     CPUs busy, few enough that many replicas don't exhaust max_connections. [WithMaxConns].
//   - MinConns: 0, so an idle replica costs the server nothing. [WithMinConns].
//   - MaxConnLifetime: 30m plus up to 5m jitter, so connections rebalance after a failover without reconnecting all
//     at once. [WithConnMaxLifetime].
//   - MaxConnIdleTime: 5m, closing connections left over from a spike. [WithConnMaxIdleTime].
//   - Health check: every 30s, so a dead idle connection is dropped before a query borrows it.
//     [WithHealthCheckPeriod].
//   - Connect timeout: 5s, so an unreachable server fails fast. [WithConnectTimeout].
//   - statement_timeout: 30s on every connection, so a runaway query can't hold a connection forever.
//     [WithStatementTimeout] (0 turns it off).
//   - Slow-query log: 200ms. [WithSlowQuery] (<= 0 turns it off).
//   - SQL text in spans: sanitized, literals become "?". [WithStatement] for the raw text, [WithoutQueryText] for
//     none.
//   - pool.acquire spans: off, the wait-time histogram already shows saturation. [WithAcquireSpans].
//   - Pool name on metrics: "host:port/database". [WithPoolName].
//   - Shutdown timeout: 5s ([DefaultShutdownTimeout]), so a leaked connection can't hang the process.
//     [WithShutdownTimeout].
//
// # Telemetry
//
// The pgx tracer sits on the pool's connection config, below database/sql, so everything sqlx does is traced:
// a CLIENT span per query named after its db.query.summary ("Order/Get" or "SELECT orders") with the semconv db.*
// attributes and the SQLSTATE on failure, db.client.operation.duration by query summary, operation and table, and
// a warn "slow query" line with the operation, table, query name and trace ID. Spans only start under a recording
// parent span.
//
// db.client.operation.duration (seconds) carries db.query.summary, db.operation.name, db.collection.name,
// db.client.connection.pool.name and, on failure, error.type. Pool metrics come from the pgx pool and carry
// db.client.connection.pool.name:
//
//   - db.client.connection.count{db.client.connection.state=idle|used}, connections in the pool
//   - db.client.connection.max, MaxConns
//   - db.client.connection.wait_time, a histogram (seconds) that sees every sqlx query, because each one acquires
//     from pgxpool
//
// Spans carry db.query.text with every literal replaced by "?". WithStatement records the raw text instead and
// WithoutQueryText none, for plain calls and transactions alike. Query arguments are never recorded. Metrics never
// carry SQL text at all, and their labels stay bounded whatever SQL the application sends.
//
// # Naming queries
//
// Name a query and dashboards show "Order/Get" instead of "SELECT orders". Put a sqlc-style comment first in the
// SQL, or name everything run with a context:
//
//	err := db.GetContext(ctx, &o, "-- name: Order/Get\nSELECT id, status FROM orders WHERE id = $1", id)
//	_, err = db.NamedExecContext(titensqlx.WithQueryName(ctx, "Order/Create"), insertOrder, o)
//
// Use [WithQueryName] for named-parameter queries (NamedExec, NamedQuery, :name): sqlx reads the ":" in a
// "-- name:" comment as a parameter. See titenpgx for the naming rules.
//
// # River
//
// River's worker client needs a *pgxpool.Pool: give it Pool(db), and River shares the pool, the tracer and the
// metrics with sqlx. Wrap the river.Config in Config from github.com/jangkau-solusi-digital/titen/queue/river and jobs carry the
// request ID and trace of the request that enqueued them.
//
//	import (
//		"context"
//
//		"github.com/jmoiron/sqlx"
//		"github.com/riverqueue/river"
//		"github.com/riverqueue/river/riverdriver/riverpgxv5"
//
//		titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
//	)
//
//	func runWorkers(ctx context.Context, db *sqlx.DB) error {
//		workers := river.NewWorkers()
//		river.AddWorker(workers, &SendReceiptWorker{})
//
//		jobs, err := river.NewClient(riverpgxv5.New(titensqlx.Pool(db)), &river.Config{
//			Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 10}},
//			Workers: workers,
//		})
//		if err != nil {
//			return err
//		}
//
//		if err := jobs.Start(ctx); err != nil {
//			return err
//		}
//
//		<-ctx.Done()
//
//		return jobs.Stop(context.WithoutCancel(ctx)) // before titensqlx.Shutdown closes the pool
//	}
//
// To enqueue a job in the same transaction as a sqlx write, use River's database/sql driver on the same *sql.DB
// with an insert-only client (no Queues, never started):
//
//	inserter, err := river.NewClient(riverdatabasesql.New(db.DB), &river.Config{Workers: workers})
//
// sqlx.Tx embeds *sql.Tx, so pass tx.Tx to InsertTx:
//
//	import (
//		"context"
//		"database/sql"
//
//		"github.com/jmoiron/sqlx"
//		"github.com/riverqueue/river"
//	)
//
//	func createOrder(ctx context.Context, db *sqlx.DB, inserter *river.Client[*sql.Tx], o Order) error {
//		tx, err := db.BeginTxx(ctx, nil)
//		if err != nil {
//			return err
//		}
//		defer tx.Rollback() // no-op after Commit
//
//		_, err = tx.NamedExecContext(ctx, "INSERT INTO orders (id, status) VALUES (:id, :status)", o)
//		if err != nil {
//			return err
//		}
//
//		_, err = inserter.InsertTx(ctx, tx.Tx, SendReceiptArgs{OrderID: o.ID}, nil)
//		if err != nil {
//			return err
//		}
//
//		return tx.Commit() // the job exists only if the order does
//	}
//
// These names are checked against River v0.49.0 (river.NewClient, river.Config, Client.InsertTx, river.NewWorkers,
// river.AddWorker, riverpgxv5.New, riverdatabasesql.New). Size the pool for River too: busy workers hold
// connections, and River's LISTEN connection is hijacked out of the pool, so the server sees MaxConns + 1.
//
// # Shutdown
//
// [Shutdown](ctx, db) closes the *sql.DB first, so new queries fail at once ("sql: database is closed") while
// running queries and transactions finish. Then it shuts down the pool with titenpgx.Shutdown, which waits for
// connections to come back for at most the shutdown timeout ([WithShutdownTimeout], default 5s; a sooner ctx
// deadline wins) and reports how many were still acquired on timeout. It is safe to call twice.
//
// For a database from FromPool, Shutdown closes only the *sql.DB; shut the pool down yourself afterwards. Any
// other *sqlx.DB is just closed.
//
// Order: HTTP server, HTTP clients, River (Stop), databases, telemetry. River must stop before the pool closes.
//
// # Gotchas
//
//   - Open after titen.Setup: the tracer and pool metrics bind to the MeterProvider when the pool is built.
//   - Don't close Pool(db) yourself; Shutdown(ctx, db) owns it for databases from Open.
//   - db.SetMaxOpenConns and friends are pointless here: limits live on the pool (WithMaxConns and friends).
//   - PgxConn's fn must not keep the connection or leave a transaction open.
//   - statement_timeout is a startup parameter: behind PgBouncer in transaction mode, see the titenpgx docs.
package titensqlx
