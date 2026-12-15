// No t.Parallel: titentest swaps the global telemetry providers.
package titenriver_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"

	"github.com/jangkau-solusi-digital/titen"
	titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestMiddleware_InsertMany(t *testing.T) {
	t.Run("given an insert-only database/sql client when inserting in a transaction then the worker gets the request ID and a link", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)
		db := stdlib.OpenDBFromPool(h.pool)
		t.Cleanup(func() { _ = db.Close() })
		inserter, err := river.NewClient(riverdatabasesql.New(db), titenriver.Config(&river.Config{Schema: testSchema}))
		assert.NoError(t, err)
		ctx := titen.WithRequestID(context.Background(), "req-tx")
		ctx, span := otel.Tracer("test").Start(ctx, "POST /orders")

		tx, err := db.BeginTx(ctx, nil)
		assert.NoError(t, err)
		res, err := inserter.InsertTx(ctx, tx, testArgs{}, h.opts(1))
		assert.NoError(t, err)
		assert.NoError(t, tx.Commit())
		span.End()

		assert.Equal(t, river.EventKindJobCompleted, h.wait(t, res.Job.ID).Kind)
		assert.Equal(t, "req-tx", titen.RequestID(<-h.seen))
		insert := tt.Span("river.insert " + jobKind).Raw().SpanContext()
		links := tt.Span(jobSpan).Raw().Links()
		if assert.Len(t, links, 1) {
			assert.Equal(t, insert.SpanID(), links[0].SpanContext.SpanID())
			assert.Equal(t, insert.TraceID(), links[0].SpanContext.TraceID())
		}
	})

	t.Run("given a rolled-back transaction when inserting then no job exists", func(t *testing.T) {
		titentest.New(t)
		h := startWorker(t)

		tx, err := h.pool.Begin(context.Background())
		assert.NoError(t, err)
		res, err := h.client.InsertTx(context.Background(), tx, testArgs{}, h.opts(1))
		assert.NoError(t, err)
		assert.NoError(t, tx.Rollback(context.Background()))

		_, err = h.client.JobGet(context.Background(), res.Job.ID)

		assert.ErrorIs(t, err, river.ErrNotFound)
	})

	t.Run("given a batch inserted in a request when the jobs run then each carries the request ID", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)
		ctx := titen.WithRequestID(context.Background(), "req-batch")
		ctx, span := otel.Tracer("test").Start(ctx, "POST /orders/bulk")

		results, err := h.client.InsertMany(ctx, []river.InsertManyParams{
			{Args: testArgs{}, InsertOpts: h.opts(1)},
			{Args: testArgs{}, InsertOpts: h.opts(1)},
		})
		span.End()

		assert.NoError(t, err)
		for _, r := range results {
			h.wait(t, r.Job.ID)
			assert.Equal(t, "req-batch", titen.RequestID(<-h.seen))
		}
		tt.Span("river.insert "+jobKind).HasAttr("messaging.batch.message_count", 2).HasAttr("messaging.destination.name", h.queue)
		assert.Len(t, tt.SpansNamed(jobSpan), 2)
	})

	t.Run("given user metadata when inserting then titen's object is added beside it", func(t *testing.T) {
		titentest.New(t)
		h := startWorker(t)
		ctx := titen.WithRequestID(context.Background(), "req-meta")
		opts := h.opts(1)
		opts.Metadata = []byte(`{"source":"import"}`)

		res, err := h.client.Insert(ctx, testArgs{}, opts)

		assert.NoError(t, err)
		ev := h.wait(t, res.Job.ID)
		assert.JSONEq(t, `"import"`, string(rawField(t, ev.Job.Metadata, "source")))
		assert.JSONEq(t, `{"request_id":"req-meta"}`, string(rawField(t, ev.Job.Metadata, "titen")))
	})

	t.Run("given two jobs inserted at once when counting inserts then they are counted by kind and queue", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)

		_, err := h.client.InsertMany(context.Background(), []river.InsertManyParams{
			{Args: testArgs{}, InsertOpts: h.opts(1)},
			{Args: testArgs{}, InsertOpts: h.opts(1)},
		})

		assert.NoError(t, err)
		tt.Metric("titen.river.insert.jobs").
			Where("river.job.kind", jobKind).
			Where("messaging.destination.name", h.queue).
			Where("outcome", "success").
			HasCount(2)
	})
}
