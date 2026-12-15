// TestShutdown_UnregistersMetrics isn't parallel: titentest swaps the global telemetry providers.
package titensqlx_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"

	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestShutdown(t *testing.T) {
	t.Parallel()

	t.Run("given an in-use connection when shutting down then running work finishes, new work is rejected and it waits", func(t *testing.T) {
		t.Parallel()

		db := open(t, titensqlx.WithShutdownTimeout(5*time.Second))
		conn, release := hold(t, db)
		errc := make(chan error, 1)

		go func() { errc <- titensqlx.Shutdown(context.Background(), db) }()

		select {
		case err := <-errc:
			assert.Fail(t, "Shutdown returned while a connection was in use", "err: %v", err)
		case <-time.After(150 * time.Millisecond):
		}
		_, err := conn.ExecContext(context.Background(), "SELECT 1")
		assert.NoError(t, err)
		assert.ErrorContains(t, db.PingContext(context.Background()), "database is closed")

		release()

		select {
		case err := <-errc:
			assert.NoError(t, err)
		case <-time.After(2 * time.Second):
			assert.Fail(t, "Shutdown did not return after the connection was released")
		}
		assert.Error(t, titensqlx.Pool(db).Ping(context.Background()))
	})

	t.Run("given a stuck connection when shutting down then it times out and the database is closed anyway", func(t *testing.T) {
		t.Parallel()

		db := open(t, titensqlx.WithShutdownTimeout(300*time.Millisecond))
		hold(t, db)

		start := time.Now()
		err := titensqlx.Shutdown(context.Background(), db)
		elapsed := time.Since(start)

		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.ErrorContains(t, err, "1 connections still acquired")
		assert.GreaterOrEqual(t, elapsed, 250*time.Millisecond)
		assert.Less(t, elapsed, time.Second)

		start = time.Now()
		_, err = db.ExecContext(context.Background(), "SELECT 1")

		assert.ErrorContains(t, err, "database is closed")
		assert.Less(t, time.Since(start), 100*time.Millisecond)
	})

	t.Run("given a sooner context deadline when shutting down then the context wins over the 5s default", func(t *testing.T) {
		t.Parallel()

		db := open(t)
		hold(t, db)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		start := time.Now()
		err := titensqlx.Shutdown(ctx, db)

		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), time.Second)
	})

	t.Run("given an idle database when shutting down twice then both succeed and new work is rejected", func(t *testing.T) {
		t.Parallel()

		db := open(t)
		assert.NoError(t, db.PingContext(context.Background()))

		assert.NoError(t, titensqlx.Shutdown(context.Background(), db))
		assert.NoError(t, titensqlx.Shutdown(context.Background(), db))

		assert.ErrorContains(t, db.PingContext(context.Background()), "database is closed")
	})

	t.Run("given a nil database when shutting down then it is a no-op", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, titensqlx.Shutdown(context.Background(), nil))
	})

	t.Run("given a database not opened by titensqlx when shutting down then it is closed", func(t *testing.T) {
		t.Parallel()

		raw, err := sql.Open("pgx", testenv.PostgresDSN(t, pgx.Connect))
		assert.NoError(t, err)
		db := sqlx.NewDb(raw, "pgx")
		assert.NoError(t, db.PingContext(context.Background()))

		assert.NoError(t, titensqlx.Shutdown(context.Background(), db))
		assert.Error(t, db.PingContext(context.Background()))
	})
}

func TestShutdown_UnregistersMetrics(t *testing.T) {
	tt := titentest.New(t)
	db := open(t, titensqlx.WithPoolName("shutdown"))
	assert.NoError(t, db.PingContext(context.Background()))
	tt.Metric("db.client.connection.count").Where("db.client.connection.pool.name", "shutdown").Exists()

	err := titensqlx.Shutdown(context.Background(), db)

	assert.NoError(t, err)
	assert.Zero(t, tt.Metric("db.client.connection.count").SeriesCount())
	assert.Zero(t, tt.Metric("db.client.connection.max").SeriesCount())
}
