// Not parallel: titentest swaps the global telemetry providers and logger.
package titenpgx_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/trace"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func setupTracerTest(t *testing.T, opts ...titenpgx.Option) (*titentest.T, *pgxPool) {
	t.Helper()

	tt := titentest.New(t)
	pool := newPool(t, opts...)

	return tt, &pgxPool{Pool: pool, table: newTable(t, pool)}
}

func TestQueryTracer(t *testing.T) {
	t.Run("given a parent span when running queries then each gets a named client span without arguments", func(t *testing.T) {
		tt, p := setupTracerTest(t)

		ctx, span := parent(tt)
		_, err := p.Exec(ctx, "INSERT INTO "+p.table+" (id, name) VALUES ($1, $2)", 1, "s3cr3t-arg")
		assert.NoError(t, err)
		var name string
		assert.NoError(t, p.QueryRow(ctx, "SELECT name FROM "+p.table+" WHERE id = $1", 1).Scan(&name))
		span.End()

		tt.Span("SELECT "+p.table).
			HasKind(trace.SpanKindClient).
			ChildOf(tt.Span("parent")).
			HasAttr("db.system.name", "postgresql").
			HasAttr("db.operation.name", "SELECT").
			HasAttr("db.collection.name", p.table).
			HasAttr("db.namespace", "titen").
			HasAttr("db.query.summary", "SELECT "+p.table).
			HasAttr("db.query.text", "SELECT name FROM "+p.table+" WHERE id = $1").
			IsError(false).
			LacksAttr("pgx.query.parameters")
		tt.Span("INSERT "+p.table).HasAttr("db.operation.name", "INSERT")
		tt.NoSpan("pool.acquire")
		assertNoSpanContains(t, tt, "s3cr3t-arg")
	})

	t.Run("given literals and comments when running a query then the span's text is sanitized", func(t *testing.T) {
		tt, p := setupTracerTest(t)

		ctx, span := parent(tt)
		_, err := p.Exec(ctx, "/* user s3cr3t-comment */ UPDATE "+p.table+" SET name = 's3cr3t-literal' WHERE id = 7 AND name <> $1", "s3cr3t-arg")
		span.End()

		assert.NoError(t, err)
		tt.Span("UPDATE "+p.table).HasAttr("db.query.text", "UPDATE "+p.table+" SET name = ? WHERE id = ? AND name <> $1")
		assertNoSpanContains(t, tt, "s3cr3t")
	})

	t.Run("given WithoutQueryText when running a query then the span has a summary but no text", func(t *testing.T) {
		tt, p := setupTracerTest(t, titenpgx.WithoutQueryText())

		ctx, span := parent(tt)
		_, err := p.Exec(ctx, "SELECT 1")
		span.End()

		assert.NoError(t, err)
		tt.Span("SELECT").LacksAttr("db.query.text").HasAttr("db.query.summary", "SELECT")
	})

	t.Run("given query names when running queries then spans, metrics and slow-query lines use them", func(t *testing.T) {
		tt, p := setupTracerTest(t, titenpgx.WithSlowQuery(time.Nanosecond))

		ctx, span := parent(tt)
		_, err := p.Exec(ctx, "-- name: Item/Create :exec\nINSERT INTO "+p.table+" (id, name) VALUES ($1, $2)", 1, "a")
		assert.NoError(t, err)
		var name string
		assert.NoError(t, p.QueryRow(titenpgx.WithQueryName(ctx, "Item/Get"), "SELECT name FROM "+p.table+" WHERE id = $1", 1).Scan(&name))
		span.End()

		tt.Span("Item/Create").
			HasAttr("db.query.summary", "Item/Create").
			HasAttr("db.operation.name", "INSERT").
			HasAttr("db.collection.name", p.table).
			HasAttr("db.query.text", "INSERT INTO "+p.table+" (id, name) VALUES ($1, $2)")
		tt.Span("Item/Get").HasAttr("db.query.summary", "Item/Get").HasAttr("db.operation.name", "SELECT")
		dur := tt.Metric("db.client.operation.duration")
		assert.InDelta(t, 1, dur.Where("db.query.summary", "Item/Create").Where("db.collection.name", p.table).Total(), 0)
		assert.InDelta(t, 1, dur.Where("db.query.summary", "Item/Get").Total(), 0)
		var named []any
		for _, l := range tt.Logs().Lines() {
			if l["message"] == "slow query" {
				named = append(named, l["db_query"])
			}
		}
		assert.Contains(t, named, "Item/Create")
		assert.Contains(t, named, "Item/Get")
	})

	t.Run("given no parent span when running a query then no span is created", func(t *testing.T) {
		tt, p := setupTracerTest(t)

		_, err := p.Exec(context.Background(), "SELECT 1")

		assert.NoError(t, err)
		tt.NoSpan("SELECT")
	})

	t.Run("given WithStatement and WithAcquireSpans when running a query then the raw text and an acquire span are recorded", func(t *testing.T) {
		tt, p := setupTracerTest(t, titenpgx.WithStatement(), titenpgx.WithAcquireSpans())
		q := "SELECT count(*) FROM " + p.table + " WHERE name = $1"

		ctx, span := parent(tt)
		var n int
		err := p.QueryRow(ctx, q, "s3cr3t-arg").Scan(&n)
		span.End()

		assert.NoError(t, err)
		tt.Span("SELECT "+p.table).HasAttr("db.query.text", q).HasAttr("db.operation.name", "SELECT").LacksAttr("pgx.query.parameters")
		tt.Span("pool.acquire")
	})

	t.Run("given a missing table when running a query then the span is an error with the SQLSTATE", func(t *testing.T) {
		tt, p := setupTracerTest(t)

		ctx, span := parent(tt)
		_, err := p.Exec(ctx, "SELECT * FROM titen_does_not_exist")
		span.End()

		var pgErr *pgconn.PgError
		assert.ErrorAs(t, err, &pgErr)
		tt.Span("SELECT titen_does_not_exist").
			IsError(true).
			HasEvent("exception").
			HasAttr("db.response.status_code", "42P01").
			HasAttr("error.type", "42P01")
	})

	t.Run("given a context deadline when a query runs longer then it is cut and the pool stays usable", func(t *testing.T) {
		tt, p := setupTracerTest(t)

		ctx, span := parent(tt)
		ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := p.Exec(ctx, "SELECT pg_sleep(5)")
		span.End()

		assert.Error(t, err)
		assert.True(t, errors.Is(err, context.DeadlineExceeded) || pgconn.Timeout(err), "err = %v", err)
		assert.Less(t, time.Since(start), 2*time.Second)
		tt.Span("SELECT").IsError(true)
		assert.NoError(t, p.Ping(context.Background()))
	})

	t.Run("given COPY and a batch when running them then both are traced and measured", func(t *testing.T) {
		tt, p := setupTracerTest(t)

		ctx, span := parent(tt)
		n, err := p.CopyFrom(ctx, pgx.Identifier{p.table}, []string{"id", "name"}, pgx.CopyFromRows([][]any{{1, "a"}, {2, "b"}}))
		assert.NoError(t, err)
		b := &pgx.Batch{}
		b.Queue("SELECT name FROM "+p.table+" WHERE id = $1", 1)
		b.Queue("UPDATE "+p.table+" SET name = $1 WHERE id = $2", "c", 2)
		assert.NoError(t, p.SendBatch(ctx, b).Close())
		span.End()

		assert.Equal(t, int64(2), n)
		tt.Span("COPY "+p.table).HasAttr("db.operation.name", "COPY").HasAttr("db.collection.name", p.table)
		tt.Span("SELECT").LacksAttr("db.query.text")
		tt.Span("UPDATE")
		dur := tt.Metric("db.client.operation.duration")
		assert.InDelta(t, 1, dur.Where("db.operation.name", "COPY").Where("db.collection.name", p.table).Total(), 0)
		assert.InDelta(t, 1, dur.Where("db.operation.name", "BATCH").Where("db.query.summary", "BATCH").Total(), 0)
	})
}

func TestWithSlowQuery(t *testing.T) {
	t.Run("given a 10ms threshold when a query takes 30ms then one warn line names it without its SQL", func(t *testing.T) {
		tt, p := setupTracerTest(t, titenpgx.WithSlowQuery(10*time.Millisecond))
		_, err := p.Exec(context.Background(), "INSERT INTO "+p.table+" VALUES (1, 'a')")
		assert.NoError(t, err)
		tt.Reset()

		ctx, span := parent(tt)
		_, err = p.Exec(ctx, "SELECT pg_sleep(0.03), $1::text FROM "+p.table, "s3cr3t-arg")
		assert.NoError(t, err)
		_, err = p.Exec(ctx, "SELECT 1")
		span.End()

		assert.NoError(t, err)
		line := tt.Logs().Line("slow query")
		assert.Equal(t, "warn", line["level"])
		assert.Equal(t, "SELECT", line["db_operation"])
		assert.Equal(t, p.table, line["db_table"])
		assert.Equal(t, titenpgx.PoolName(p.Config().ConnConfig), line["db_pool"])
		assert.Equal(t, span.SpanContext().TraceID().String(), line["trace_id"])
		assert.GreaterOrEqual(t, line["duration_ms"], 30.0)
		tt.Logs().Lacks("s3cr3t-arg").Lacks("pg_sleep")
		assert.Equal(t, 1, countLines(tt, "slow query"))
	})

	t.Run("given a zero threshold when a query is slow then nothing is logged", func(t *testing.T) {
		tt, p := setupTracerTest(t, titenpgx.WithSlowQuery(0))

		_, err := p.Exec(context.Background(), "SELECT pg_sleep(0.01)")

		assert.NoError(t, err)
		tt.Logs().Lacks("slow query")
	})
}

func assertNoSpanContains(t *testing.T, tt *titentest.T, secret string) {
	t.Helper()

	for _, s := range tt.Spans() {
		for _, kv := range s.Attributes() {
			assert.NotContains(t, kv.Value.String(), secret, "span %q attribute %s", s.Name(), kv.Key)
		}
	}
}
