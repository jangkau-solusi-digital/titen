package titensqlx_test

import (
	"context"
	"database/sql"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jmoiron/sqlx"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

var tableSeq atomic.Int64

type order struct {
	ID     int64           `db:"id"`
	Name   string          `db:"name"`
	Amount decimal.Decimal `db:"amount"`
}

// open opens the test database with titensqlx, shut down on cleanup.
func open(t *testing.T, opts ...titensqlx.Option) *sqlx.DB {
	t.Helper()

	return openDSN(t, testenv.PostgresDSN(t, pgx.Connect), opts...)
}

func openDSN(t *testing.T, dsn string, opts ...titensqlx.Option) *sqlx.DB {
	t.Helper()

	db, err := titensqlx.Open(context.Background(), dsn, opts...)
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(func() { _ = titensqlx.Shutdown(context.Background(), db) })

	return db
}

// newTable creates a uniquely named orders-like table and drops it on cleanup.
func newTable(t *testing.T, db *sqlx.DB) string {
	t.Helper()

	name := fmt.Sprintf("titen_sqlx_%d_%d", time.Now().UnixNano(), tableSeq.Add(1))
	_, err := db.ExecContext(context.Background(), "CREATE TABLE "+name+" (id bigint PRIMARY KEY, name text NOT NULL, amount numeric(20,4))")
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+name) })

	return name
}

// parent starts the span the queries hang under; the caller ends it before asserting.
func parent(tt *titentest.T) (context.Context, trace.Span) {
	return tt.TracerProvider.Tracer("test").Start(context.Background(), "parent") //nolint:spancheck // the caller ends it
}

// hold takes a pooled connection (in use until released) and releases it on cleanup at the latest.
func hold(t *testing.T, db *sqlx.DB) (conn *sql.Conn, release func()) {
	t.Helper()

	conn, err := db.Conn(context.Background())
	if !assert.NoError(t, err) {
		t.FailNow()
	}

	done := make(chan struct{})
	release = func() {
		select {
		case <-done:
		default:
			close(done)
			_ = conn.Close()
		}
	}
	t.Cleanup(release)

	return conn, release
}

// attr returns the string value of a span attribute.
func attr(s sdktrace.ReadOnlySpan, key string) (string, bool) {
	for _, kv := range s.Attributes() {
		if string(kv.Key) == key {
			return kv.Value.String(), true
		}
	}

	return "", false
}

// assertNoAttrContains fails if any recorded span attribute contains secret.
func assertNoAttrContains(t *testing.T, tt *titentest.T, secret string) {
	t.Helper()

	for _, s := range tt.Spans() {
		for _, kv := range s.Attributes() {
			assert.NotContains(t, kv.Value.String(), secret, "span %q attribute %s", s.Name(), kv.Key)
		}
	}
}
