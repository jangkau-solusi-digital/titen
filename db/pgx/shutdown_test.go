// TestShutdown_UnregistersMetrics isn't parallel: titentest swaps the global telemetry providers.
package titenpgx_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestShutdown(t *testing.T) {
	t.Parallel()

	t.Run("given an acquired connection when shutting down then it waits until the connection is released", func(t *testing.T) {
		t.Parallel()

		pool := newPool(t, titenpgx.WithShutdownTimeout(5*time.Second))
		release := acquire(t, pool)
		errc := make(chan error, 1)

		go func() { errc <- titenpgx.Shutdown(context.Background(), pool) }()

		select {
		case err := <-errc:
			assert.Fail(t, "Shutdown returned while a connection was acquired", "err: %v", err)
		case <-time.After(150 * time.Millisecond):
		}

		release()

		select {
		case err := <-errc:
			assert.NoError(t, err)
		case <-time.After(2 * time.Second):
			assert.Fail(t, "Shutdown did not return after the connection was released")
		}
	})

	t.Run("given a stuck connection when shutting down then it times out and new work fails fast", func(t *testing.T) {
		t.Parallel()

		pool := newPool(t, titenpgx.WithShutdownTimeout(300*time.Millisecond))
		acquire(t, pool)

		start := time.Now()
		err := titenpgx.Shutdown(context.Background(), pool)
		elapsed := time.Since(start)

		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.ErrorContains(t, err, "1 connections still acquired")
		assert.GreaterOrEqual(t, elapsed, 250*time.Millisecond)
		assert.Less(t, elapsed, time.Second)

		start = time.Now()
		_, err = pool.Acquire(context.Background())

		assert.Error(t, err)
		assert.Less(t, time.Since(start), 100*time.Millisecond)
		assert.ErrorIs(t, titenpgx.Shutdown(context.Background(), pool), context.DeadlineExceeded)
	})

	t.Run("given a sooner context deadline when shutting down then the context wins over the 5s default", func(t *testing.T) {
		t.Parallel()

		pool := newPool(t)
		acquire(t, pool)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		start := time.Now()
		err := titenpgx.Shutdown(ctx, pool)

		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), time.Second)
	})

	t.Run("given an idle pool when shutting down twice then both succeed and new work fails fast", func(t *testing.T) {
		t.Parallel()

		pool := newPool(t)
		assert.NoError(t, pool.Ping(context.Background()))

		assert.NoError(t, titenpgx.Shutdown(context.Background(), pool))
		assert.NoError(t, titenpgx.Shutdown(context.Background(), pool))

		start := time.Now()
		_, err := pool.Exec(context.Background(), "SELECT 1")

		assert.Error(t, err)
		assert.Less(t, time.Since(start), 100*time.Millisecond)
	})

	t.Run("given a nil pool when shutting down then it is a no-op", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, titenpgx.Shutdown(context.Background(), nil))
	})

	t.Run("given a pool not built by NewPool when shutting down then it is closed", func(t *testing.T) {
		t.Parallel()

		pool, err := pgxpool.New(context.Background(), testenv.PostgresDSN(t, pgx.Connect))
		assert.NoError(t, err)
		assert.NoError(t, pool.Ping(context.Background()))

		assert.NoError(t, titenpgx.Shutdown(context.Background(), pool))
		assert.Error(t, pool.Ping(context.Background()))
	})
}

func TestShutdown_UnregistersMetrics(t *testing.T) {
	tt := titentest.New(t)
	pool := newPool(t, titenpgx.WithPoolName("shutdown"))
	assert.NoError(t, pool.Ping(context.Background()))
	tt.Metric("db.client.connection.count").Where("db.client.connection.pool.name", "shutdown").Exists()

	err := titenpgx.Shutdown(context.Background(), pool)

	assert.NoError(t, err)
	assert.Zero(t, tt.Metric("db.client.connection.count").SeriesCount())
	assert.Zero(t, tt.Metric("db.client.connection.max").SeriesCount())
}
