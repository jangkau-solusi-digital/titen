package titenpgx_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/trace"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

var tableSeq atomic.Int64

// pgxPool is a test pool with its own table.
type pgxPool struct {
	*pgxpool.Pool
	table string
}

// newTable creates a uniquely named table (id bigint, name text) and drops it on cleanup.
func newTable(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()

	name := fmt.Sprintf("titen_pgx_%d_%d", time.Now().UnixNano(), tableSeq.Add(1))
	_, err := pool.Exec(context.Background(), "CREATE TABLE "+name+" (id bigint PRIMARY KEY, name text NOT NULL)")
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP TABLE IF EXISTS "+name) })

	return name
}

// newPool builds a titen pool on the test database, closed on cleanup.
func newPool(t *testing.T, opts ...titenpgx.Option) *pgxpool.Pool {
	t.Helper()

	pool, err := titenpgx.NewPool(context.Background(), testenv.PostgresDSN(t, pgx.Connect), opts...)
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(pool.Close)

	return pool
}

// parent starts the span the pool's spans hang under; the caller ends it before asserting.
func parent(tt *titentest.T) (context.Context, trace.Span) {
	return tt.TracerProvider.Tracer("test").Start(context.Background(), "parent") //nolint:spancheck // the caller ends it
}

// acquire takes a connection and releases it on cleanup at the latest, so a stuck Shutdown still finishes.
func acquire(t *testing.T, pool *pgxpool.Pool) (release func()) {
	t.Helper()

	conn, err := pool.Acquire(context.Background())
	if !assert.NoError(t, err) {
		t.FailNow()
	}

	done := make(chan struct{})
	release = func() {
		select {
		case <-done:
		default:
			close(done)
			conn.Release()
		}
	}
	t.Cleanup(release)

	return release
}

// countLines counts the captured log lines with the given message.
func countLines(tt *titentest.T, msg string) int {
	n := 0
	for _, l := range tt.Logs().Lines() {
		if l["message"] == msg {
			n++
		}
	}

	return n
}
