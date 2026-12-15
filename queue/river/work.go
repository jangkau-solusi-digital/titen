package titenriver

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/riverqueue/river/rivertype"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/log"
)

// attempt is what the worker did in one attempt, as seen from inside titen.Run.
type attempt struct {
	// err is what the worker returned, handed back to River unchanged.
	err error

	// returned is false while the worker hasn't returned, so it stays false when the worker panicked.
	returned bool
}

// Work implements rivertype.WorkerMiddleware: it runs one attempt of a job as a titen.Run named
// "river.job <kind>", with the request ID, trace context and log fields restored from the job's metadata.
//
// River keeps owning retries: the worker's error goes back to River unchanged, and a panic is recorded by titen
// and then re-raised, so River still treats it as a panic (HandlePanic, the attempt's stack trace).
func (m *middleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	carrier, meta := readMetadata(job.Metadata)
	ctx, links := m.restoreTrace(ctx, carrier)
	ctx = restoreLogging(ctx, job, meta)

	var a attempt

	runErr := titen.Run(ctx, jobSpanPrefix+job.Kind, func(ctx context.Context) error {
		return a.run(ctx, job, doInner)
	}, titen.RunKind(trace.SpanKindConsumer), titen.RunLinks(links...), titen.RunAttrs(jobAttrs(job)...))

	pe, ok := runErr.(*titen.PanicError) //nolint:errorlint // Run returns its own panic error unwrapped
	if ok && !a.returned {
		panic(pe.Value) // River records it as a panic too
	}

	return a.err
}

// restoreTrace gives ctx the inserting span as a link (default) or as the remote parent (WithParentSpan), plus
// the inserting request's baggage. Without WithParentSpan every attempt starts a new trace, whatever span the
// context River's client was started with carries.
func (m *middleware) restoreTrace(ctx context.Context, carrier propagation.MapCarrier) (context.Context, []trace.Link) {
	remote := otel.GetTextMapPropagator().Extract(context.Background(), carrier)
	sc := trace.SpanContextFromContext(remote)

	if b := baggage.FromContext(remote); b.Len() > 0 {
		ctx = baggage.ContextWithBaggage(ctx, b)
	}

	if m.cfg.parentSpan && sc.IsValid() {
		return trace.ContextWithRemoteSpanContext(ctx, sc), nil
	}

	ctx = trace.ContextWithSpanContext(ctx, trace.SpanContext{})
	if !sc.IsValid() {
		return ctx, nil
	}

	return ctx, []trace.Link{{SpanContext: sc}}
}

// run calls the worker and translates its result for titen.Run: River's cancel and snooze are flow control, not
// failures. A failing final attempt keeps its trace, whatever the sampler's ratio.
func (a *attempt) run(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	ctx = log.With(ctx, jobFields(job)...)

	defer func() {
		if a.failed() && job.Attempt >= job.MaxAttempts {
			titen.KeepTrace(ctx)
		}
	}()

	a.err = doInner(ctx)
	a.returned = true

	return outcome(ctx, a.err)
}

// failed reports whether the attempt failed: it panicked or returned an error other than cancel or snooze.
func (a *attempt) failed() bool {
	return !a.returned || (a.err != nil && !isCancel(a.err) && !isSnooze(a.err))
}

// outcome returns the error titen.Run should see, recording cancel and snooze on the span and canonical line.
func outcome(ctx context.Context, err error) error {
	span := trace.SpanFromContext(ctx)

	switch {
	case err == nil:
		return nil
	case isSnooze(err):
		span.SetAttributes(attribute.Bool("river.job.snoozed", true))
		log.Add(ctx, log.Str("job_outcome", "snoozed"))

		return nil
	case isCancel(err):
		span.SetAttributes(attribute.Bool("river.job.cancelled", true))
		log.Add(ctx, log.Str("job_outcome", "cancelled"), log.Str("job_cancel_reason", err.Error()))

		return nil
	default:
		return err
	}
}

// restoreLogging puts the inserting request's ID (or "river-job-<id>" for jobs inserted outside a request) on
// ctx and on its logger, together with the WithLogFields fields.
func restoreLogging(ctx context.Context, job *rivertype.JobRow, meta titenMeta) context.Context {
	id := meta.RequestID
	if id == "" {
		id = "river-job-" + strconv.FormatInt(job.ID, 10)
	}

	fields := make([]log.Field, 0, 1+len(meta.Log))
	fields = append(fields, log.Str("request_id", id))

	for _, k := range slices.Sorted(maps.Keys(meta.Log)) {
		fields = append(fields, log.Str(k, meta.Log[k]))
	}

	return log.With(titen.WithRequestID(ctx, id), fields...)
}

// jobAttrs are the job span's attributes.
func jobAttrs(job *rivertype.JobRow) []attribute.KeyValue {
	return []attribute.KeyValue{
		semconv.MessagingSystemKey.String(messagingSystem),
		semconv.MessagingOperationTypeProcess,
		semconv.MessagingOperationName("work"),
		semconv.MessagingDestinationName(job.Queue),
		semconv.MessagingMessageID(strconv.FormatInt(job.ID, 10)),
		attribute.String("river.job.kind", job.Kind),
		attribute.Int("river.job.attempt", job.Attempt),
		attribute.Int("river.job.max_attempts", job.MaxAttempts),
	}
}

// jobFields are the job's log fields, on every line the worker logs and on the canonical line.
func jobFields(job *rivertype.JobRow) []log.Field {
	return []log.Field{
		log.Int64("job_id", job.ID),
		log.Str("job_kind", job.Kind),
		log.Str("job_queue", job.Queue),
		log.Int("job_attempt", job.Attempt),
		log.Int("job_max_attempts", job.MaxAttempts),
	}
}

// isCancel reports whether err is river.JobCancel's error.
func isCancel(err error) bool {
	var target *rivertype.JobCancelError

	return errors.As(err, &target)
}

// isSnooze reports whether err is river.JobSnooze's error.
func isSnooze(err error) bool {
	var target *rivertype.JobSnoozeError

	return errors.As(err, &target)
}
