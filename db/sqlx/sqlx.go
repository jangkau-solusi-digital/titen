package titensqlx

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/weakmap"
)

// dbs remembers the pool behind each database without keeping the database alive.
var dbs weakmap.Map[sql.DB, *dbState]

// Open builds a titenpgx pool (defaults, options, tracer, pool metrics, one ping) and returns a *sqlx.DB on top of
// it. The database and the pool share connections: Pool(db) hands the same pool to River or raw pgx code.
func Open(ctx context.Context, dsn string, opts ...Option) (*sqlx.DB, error) {
	pool, err := titenpgx.NewPool(ctx, dsn, opts...)
	if err != nil {
		return nil, errs.Wrap(err, "titensqlx: open")
	}

	return wrap(pool, true), nil
}

// FromPool returns a *sqlx.DB on an existing pool, ideally one from titenpgx.NewPool, so it is traced and
// measured. The caller keeps owning the pool: Shutdown closes the database but leaves the pool to
// titenpgx.Shutdown. pool must not be nil.
func FromPool(pool *pgxpool.Pool) *sqlx.DB {
	return wrap(pool, false)
}

// Pool returns the pgx pool behind db, for River's riverpgxv5 driver or raw pgx work, or nil when db was not
// built by Open or FromPool. Don't close it yourself: Shutdown(ctx, db) does, for databases from Open.
func Pool(db *sqlx.DB) *pgxpool.Pool {
	if db == nil || db.DB == nil {
		return nil
	}

	if st, ok := dbs.Load(db.DB); ok {
		return st.pool
	}

	return nil
}

// Check returns a health check for /readyz: it pings the server on a pooled connection.
func Check(db *sqlx.DB) func(context.Context) error {
	return func(ctx context.Context) error { return db.PingContext(ctx) }
}

// PgxConn runs fn on the native pgx connection behind one pooled connection, for what database/sql can't do:
// COPY (CopyFrom), batches (SendBatch), LISTEN/NOTIFY. Calls are traced like any other query. fn must not keep
// the connection after it returns, and must leave it idle (no open transaction).
func PgxConn(ctx context.Context, db *sqlx.DB, fn func(*pgx.Conn) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return errs.Wrap(err, "titensqlx: pgx conn")
	}
	defer conn.Close()

	return conn.Raw(func(dc any) error {
		sc, ok := dc.(*stdlib.Conn)
		if !ok {
			return errs.New(errs.Internal, fmt.Sprintf("titensqlx: driver connection is %T, not a pgx stdlib connection", dc))
		}

		return fn(sc.Conn())
	})
}

// wrap opens database/sql on pool and remembers the pool for Pool and Shutdown. OpenDBFromPool keeps no idle
// connections in database/sql, so every connection is borrowed from the pool and returned after each use, and
// MaxOpenConns stays unlimited so callers wait in pgxpool, where the wait time is measured.
func wrap(pool *pgxpool.Pool, owned bool) *sqlx.DB {
	db := stdlib.OpenDBFromPool(pool)
	dbs.LoadOrStore(db, &dbState{pool: pool, owned: owned}, nil)

	return sqlx.NewDb(db, "pgx")
}
