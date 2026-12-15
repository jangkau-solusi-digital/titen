package titensqlx_test

import (
	"context"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jangkau-solusi-digital/titen"
	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

type Order struct {
	ID     int64  `db:"id"`
	Status string `db:"status"`
}

// A service sets up telemetry first, opens the database, and shuts down in reverse order.
func Example() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "order lookup failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: the pool binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return errs.Wrap(err, "connect to postgres")
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }() // database, then pool

	var o Order

	// Span "SELECT orders", with db.query.text and the SQLSTATE on failure.
	err = db.GetContext(ctx, &o, "SELECT id, status FROM orders WHERE id = $1", 42)
	if err != nil {
		return errs.Wrap(err, "load order")
	}

	log.Info(ctx, "order loaded", log.Str("status", o.Status))

	return nil
}

// Open takes the same options as titenpgx.NewPool: the pool behind the database is a titenpgx pool.
func ExampleOpen() {
	ctx := context.Background()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"),
		titensqlx.WithMaxConns(16),
		titensqlx.WithSlowQuery(500*time.Millisecond),
		titensqlx.WithPoolName("orders-primary"),
	)
	if err != nil {
		return
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }()

	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit

	_, err = tx.NamedExecContext(ctx,
		"UPDATE orders SET status = :status WHERE id = :id",
		Order{ID: 42, Status: "paid"},
	)
	if err != nil {
		return
	}
	_ = tx.Commit()
}

// Pool returns the one pgx pool behind the database: hand it to River's riverpgxv5 driver
// (riverpgxv5.New(titensqlx.Pool(db))) or use it for raw pgx work. sqlx, pgx and River then share connections,
// limits, tracing and pool metrics.
func ExamplePool() {
	ctx := context.Background()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }()

	pool := titensqlx.Pool(db)

	rows, err := pool.Query(ctx, "SELECT id, status FROM orders WHERE status = $1", "pending")
	if err != nil {
		return
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByName[Order])
	if err != nil {
		return
	}
	log.Info(ctx, "orders to process", log.Int("pending", len(pending)))
}

// FromPool wraps a pool you already own, so the pool can be built first (with titenpgx options) and shared.
// Shutdown(ctx, db) then closes only the *sql.DB; the pool stays yours to shut down.
func ExampleFromPool() {
	ctx := context.Background()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }() // runs second

	db := titensqlx.FromPool(pool)
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }() // runs first

	var n int
	_ = db.GetContext(ctx, &n, "SELECT count(*) FROM orders")
}

// PgxConn gives you the native connection for COPY, batches and LISTEN, traced like any other query.
func ExamplePgxConn() {
	ctx := context.Background()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }()

	rows := [][]any{{int64(1), "pending"}, {int64(2), "paid"}}
	err = titensqlx.PgxConn(ctx, db, func(c *pgx.Conn) error {
		_, err := c.CopyFrom(ctx,
			pgx.Identifier{"orders"},
			[]string{"id", "status"},
			pgx.CopyFromRows(rows),
		)

		return err // span "COPY orders"
	})
	if err != nil {
		log.Error(ctx, "import orders", log.Err(err))
	}
}

// WithStatement records the raw SQL text as db.query.text on spans, literals included, from sqlx calls and
// transactions alike; by default it is sanitized ("status = ?"). Arguments are never recorded, and metrics never
// carry SQL text.
func ExampleWithStatement() {
	ctx := context.Background()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"), titensqlx.WithStatement())
	if err != nil {
		return
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }()

	// The span carries db.query.text = "SELECT id, status FROM orders WHERE id = $1", not the 42.
	var o Order
	_ = db.GetContext(ctx, &o, "SELECT id, status FROM orders WHERE id = $1", 42)
}

// Named queries show up by name on spans and metrics (db.query.summary): "Order/Get" instead of "SELECT orders".
// Named-parameter queries (NamedExec, :name) use the context, because sqlx reads the ":" of a "-- name:" comment as
// a parameter.
func ExampleWithQueryName() {
	ctx := context.Background()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }()

	var o Order
	_ = db.GetContext(ctx, &o, "-- name: Order/Get\nSELECT id, status FROM orders WHERE id = $1", 42)

	_, _ = db.NamedExecContext(titensqlx.WithQueryName(ctx, "Order/Create"),
		"INSERT INTO orders (id, status) VALUES (:id, :status)", o)
}

// Check pings through the pool behind the database. Pass it to the HTTP server's readiness probe:
// server.WithReadinessCheck("postgres", titensqlx.Check(db)).
func ExampleCheck() {
	ctx := context.Background()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }()

	ready := titensqlx.Check(db)

	checkCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	if err := ready(checkCtx); err != nil {
		log.Warn(ctx, "postgres not ready", log.Err(err))
	}
}

// Shutdown rejects new queries at once, lets running ones finish, then closes the pool, all bounded.
func ExampleShutdown() {
	ctx := context.Background()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"),
		titensqlx.WithShutdownTimeout(3*time.Second),
	)
	if err != nil {
		return
	}

	// ... serve until told to stop, then stop River workers: they use the same pool ...

	if err := titensqlx.Shutdown(context.WithoutCancel(ctx), db); err != nil {
		log.Warn(ctx, "postgres did not close cleanly", log.Err(err)) // says how many were stuck
	}
}
