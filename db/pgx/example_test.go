package titenpgx_test

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jangkau-solusi-digital/titen"
	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

// A service sets up telemetry first, then builds the pool, and shuts down in reverse order.
func Example() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "orders report failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: the pool binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return errs.Wrap(err, "connect to postgres")
	}
	// Bounded, unlike pool.Close: a leaked connection can't hang the process.
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()

	var total int64

	err = pool.QueryRow(ctx,
		"SELECT coalesce(sum(amount), 0) FROM orders WHERE user_id = $1",
		42,
	).Scan(&total) // span "SELECT orders"
	if err != nil {
		return errs.Wrap(err, "sum orders")
	}

	log.Info(ctx, "orders summed", log.Int64("total", total))

	return nil
}

// Each setting resolves as option, then DSN parameter, then titen default: "?pool_max_conns=10" in the DSN beats
// the default, and WithMaxConns beats both.
func ExampleNewPool() {
	ctx := context.Background()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"),
		titenpgx.WithMaxConns(16),
		titenpgx.WithStatementTimeout(10*time.Second),
		titenpgx.WithSlowQuery(500*time.Millisecond),
		titenpgx.WithPoolName("orders-primary"),
	)
	if err != nil {
		return
	}
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()
}

// WithStatement records the raw SQL text as db.query.text on spans, literals included; by default it is
// sanitized ("WHERE status = ?"). Arguments ($1, $2, ...) are never recorded, and metrics never carry SQL text.
func ExampleWithStatement() {
	ctx := context.Background()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"), titenpgx.WithStatement())
	if err != nil {
		return
	}
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()

	// db.query.text keeps the 'active' literal and the $1 placeholder, never the email.
	var name string
	_ = pool.QueryRow(ctx,
		"SELECT name FROM users WHERE email = $1 AND status = 'active'",
		"a@example.com",
	).Scan(&name)
}

// WithoutQueryText keeps SQL off spans entirely. The span is still named ("SELECT users") and keeps
// db.query.summary, db.operation.name and db.collection.name.
func ExampleWithoutQueryText() {
	ctx := context.Background()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"), titenpgx.WithoutQueryText())
	if err != nil {
		return
	}
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()

	var n int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE status = $1", "active").Scan(&n)
}

// Named queries show up by name on spans, metrics (db.query.summary) and slow-query lines. A sqlc-style comment
// travels with the SQL; WithQueryName names whatever runs with the context. The comment wins.
func ExampleWithQueryName() {
	ctx := context.Background()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()

	// Span "User/FindByEmail", db.query.summary="User/FindByEmail".
	const findUser = `-- name: User/FindByEmail
SELECT id FROM users WHERE email = $1`
	var id int64
	_ = pool.QueryRow(ctx, findUser, "a@example.com").Scan(&id)

	// Span "Order/CountByUser" instead of "SELECT orders".
	var n int
	_ = pool.QueryRow(titenpgx.WithQueryName(ctx, "Order/CountByUser"),
		"SELECT count(*) FROM orders WHERE user_id = $1", id).Scan(&n)
}

// Shutdown is bounded: a leaked connection can't hang the process, unlike pool.Close.
func ExampleShutdown() {
	ctx := context.Background()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"),
		titenpgx.WithShutdownTimeout(3*time.Second),
	)
	if err != nil {
		return
	}

	// ... serve until the process is told to stop ...

	if err := titenpgx.Shutdown(context.WithoutCancel(ctx), pool); err != nil {
		log.Warn(ctx, "postgres pool did not close cleanly", log.Err(err)) // says how many were stuck
	}
}

// Check pings through the pool, bounded by the caller's context. Pass it to the HTTP server's readiness probe:
// server.WithReadinessCheck("postgres", titenpgx.Check(pool)).
func ExampleCheck() {
	ctx := context.Background()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()

	ready := titenpgx.Check(pool)

	checkCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	if err := ready(checkCtx); err != nil {
		log.Warn(ctx, "postgres not ready", log.Err(err))
	}
}

// DefaultMaxConns is the pool size NewPool picks when neither an option nor the DSN sets one.
func ExampleDefaultMaxConns() {
	n := titenpgx.DefaultMaxConns()

	fmt.Println(n >= 1 && n <= titenpgx.DefaultMaxConnsCap)
	// Output: true
}

// Config is the escape hatch for pgxpool settings titen has no option for. The tracer is already on it.
func ExampleConfig() {
	ctx := context.Background()

	cfg, err := titenpgx.Config(os.Getenv("DATABASE_URL"))
	if err != nil {
		return
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET application_name = 'orders'")

		return err
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return
	}
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()
}
