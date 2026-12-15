// No t.Parallel: titentest swaps the global telemetry providers and logger.
package titenriver_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

const jobSpan = "river.job " + jobKind

// insertFromRequest inserts one job from inside a traced request with a request ID, like an HTTP handler would.
func insertFromRequest(t *testing.T, h *harness, mode string) *rivertype.JobInsertResult {
	t.Helper()

	ctx := titen.WithRequestID(context.Background(), "req-42")
	ctx, span := otel.Tracer("test").Start(ctx, "POST /orders")
	defer span.End()

	res, err := h.client.Insert(ctx, testArgs{Mode: mode}, h.opts(1))
	if !assert.NoError(t, err) {
		t.FailNow()
	}

	return res
}

func TestMiddleware_Work(t *testing.T) {
	t.Run("given a job inserted from a request when it runs then it carries the request ID and links to the insert", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t, titenriver.WithLogFields(func(context.Context) map[string]string {
			return map[string]string{"tenant": "acme"}
		}))

		res := insertFromRequest(t, h, "ok")

		assert.Equal(t, river.EventKindJobCompleted, h.wait(t, res.Job.ID).Kind)
		assert.Equal(t, "req-42", titen.RequestID(<-h.seen))
		insert := tt.Span("river.insert " + jobKind).HasKind(trace.SpanKindProducer).ChildOf(tt.Span("POST /orders"))
		job := tt.Span(jobSpan).HasKind(trace.SpanKindConsumer).IsError(false).
			HasAttr("messaging.system", "river").
			HasAttr("messaging.message.id", strconv.FormatInt(res.Job.ID, 10)).
			HasAttr("messaging.destination.name", h.queue).
			HasAttr("river.job.kind", jobKind).
			HasAttr("river.job.attempt", 1).
			HasAttr("river.job.max_attempts", 1)
		links := job.Raw().Links()
		if assert.Len(t, links, 1) {
			assert.Equal(t, insert.Raw().SpanContext().SpanID(), links[0].SpanContext.SpanID())
		}
		assert.NotEqual(t, insert.Raw().SpanContext().TraceID(), job.Raw().SpanContext().TraceID())
		line := tt.Logs().Line("run finished")
		assert.Equal(t, jobSpan, line["run"])
		assert.Equal(t, "req-42", line["request_id"])
		assert.Equal(t, "acme", line["tenant"])
		assert.InDelta(t, float64(res.Job.ID), line["job_id"], 0)
		assert.Equal(t, jobKind, line["job_kind"])
		assert.Equal(t, h.queue, line["job_queue"])
		assert.InDelta(t, 1, line["job_attempt"], 0)
		assert.InDelta(t, 1, line["job_max_attempts"], 0)
		assert.Equal(t, "info", line["level"])
		worker := tt.Logs().Line("worker ran")
		assert.Equal(t, "req-42", worker["request_id"])
		assert.InDelta(t, float64(res.Job.ID), worker["job_id"], 0)
		tt.Metric("titen.run.duration").Where("titen.run.name", jobSpan).Where("titen.run.outcome", "success").HasCount(1)
	})

	t.Run("given WithParentSpan when the job runs then it joins the inserting trace instead of linking", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t, titenriver.WithParentSpan())

		res := insertFromRequest(t, h, "ok")
		h.wait(t, res.Job.ID)

		job := tt.Span(jobSpan).ChildOf(tt.Span("river.insert " + jobKind))
		assert.Empty(t, job.Raw().Links())
	})

	t.Run("given a job inserted outside a request when it runs then its request ID is derived from the job ID", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)

		res, err := h.client.Insert(context.Background(), testArgs{}, h.opts(1))
		assert.NoError(t, err)
		h.wait(t, res.Job.ID)

		want := "river-job-" + strconv.FormatInt(res.Job.ID, 10)
		assert.Equal(t, want, titen.RequestID(<-h.seen))
		assert.Equal(t, want, tt.Logs().Line("run finished")["request_id"])
		assert.Empty(t, tt.Span(jobSpan).Raw().Links())
		tt.NoSpan("river.insert " + jobKind)
	})

	t.Run("given a worker error when the job runs then the span and run fail and River gets the error unchanged", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)

		res := insertFromRequest(t, h, "fail")
		ev := h.wait(t, res.Job.ID)

		assert.Equal(t, river.EventKindJobFailed, ev.Kind)
		if assert.Len(t, ev.Job.Errors, 1) {
			assert.Equal(t, "smtp: connection refused", ev.Job.Errors[0].Error)
		}
		tt.Span(jobSpan).IsError(true).HasEvent("exception")
		tt.Metric("titen.run.duration").Where("titen.run.name", jobSpan).Where("titen.run.outcome", "error").HasCount(1)
		line := tt.Logs().Line("run finished")
		assert.Equal(t, "error", line["level"])
		assert.Equal(t, "smtp: connection refused", line["error"])
		assert.Equal(t, "req-42", line["request_id"])
	})

	t.Run("given a worker panic when the job runs then it is recorded and River still sees a panic", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)

		res := insertFromRequest(t, h, "panic")
		ev := h.wait(t, res.Job.ID)

		assert.Equal(t, river.EventKindJobFailed, ev.Kind)
		if assert.Len(t, ev.Job.Errors, 1) {
			assert.Equal(t, "boom", ev.Job.Errors[0].Error)
			assert.NotEmpty(t, ev.Job.Errors[0].Trace)
		}
		assert.Equal(t, int64(1), h.panics.Load())
		tt.Span(jobSpan).IsError(true).HasEvent("exception")
		tt.Metric("titen.run.duration").Where("titen.run.name", jobSpan).Where("titen.run.outcome", "error").HasCount(1)
		assert.Contains(t, tt.Logs().Line("run finished")["error"], "panic: boom")
	})

	t.Run("given otelriver's metrics when the job runs then they are recorded without a second job span", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)

		res := insertFromRequest(t, h, "ok")
		h.wait(t, res.Job.ID)

		tt.Metric("river.work_count").Where("kind", jobKind).Exists()
		tt.Metric("river.insert_count").Exists()
		assert.Len(t, tt.SpansNamed(jobSpan), 1)
		tt.NoSpan("river.work")
		tt.NoSpan("river.insert_many")
	})

	t.Run("given WithoutRiverMetrics when the job runs then otelriver records nothing", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t, titenriver.WithoutRiverMetrics())

		res := insertFromRequest(t, h, "ok")
		h.wait(t, res.Job.ID)

		assert.Zero(t, tt.Metric("river.work_count").SeriesCount())
		tt.Span(jobSpan)
	})

	t.Run("given a tagged, prioritised job when it is worked then river metrics drop attempt, priority and tags", func(t *testing.T) {
		tt := titentest.New(t)
		h := startWorker(t)
		opts := h.opts(1)
		opts.Tags = []string{"tenant-a", "urgent"}
		opts.Priority = 2

		res, err := h.client.Insert(context.Background(), testArgs{}, opts)

		assert.NoError(t, err)
		assert.Equal(t, river.EventKindJobCompleted, h.wait(t, res.Job.ID).Kind)
		worked := tt.Metric("river.work_count").Where("kind", jobKind).Where("queue", h.queue).Where("status", "ok").Exists()
		for _, p := range worked.Points() {
			assert.NotContains(t, p.Attrs, "attempt")
			assert.NotContains(t, p.Attrs, "priority")
			assert.NotContains(t, p.Attrs, "tag")
		}
		tt.Metric("river.work_duration_histogram").Where("kind", jobKind).Where("queue", h.queue).HasCount(1)
	})

	type args struct {
		mode string
	}
	tests := []struct {
		name        string
		args        args
		wantEvent   river.EventKind
		wantAttr    string
		wantOutcome string
	}{
		{
			name:        "given a cancelled job when it runs then it is not an error and the span says cancelled",
			args:        args{mode: "cancel"},
			wantEvent:   river.EventKindJobCancelled,
			wantAttr:    "river.job.cancelled",
			wantOutcome: "cancelled",
		},
		{
			name:        "given a snoozed job when it runs then it is not an error and the span says snoozed",
			args:        args{mode: "snooze"},
			wantEvent:   river.EventKindJobSnoozed,
			wantAttr:    "river.job.snoozed",
			wantOutcome: "snoozed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			h := startWorker(t)

			res := insertFromRequest(t, h, tt.args.mode)
			ev := h.wait(t, res.Job.ID)

			assert.Equal(t, tt.wantEvent, ev.Kind)
			tel.Span(jobSpan).IsError(false).HasAttr(tt.wantAttr, true)
			tel.Metric("titen.run.duration").Where("titen.run.name", jobSpan).Where("titen.run.outcome", "success").HasCount(1)
			line := tel.Logs().Line("run finished")
			assert.Equal(t, "info", line["level"])
			assert.Equal(t, tt.wantOutcome, line["job_outcome"])
		})
	}
}
