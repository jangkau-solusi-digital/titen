package titenriver

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/riverqueue/river/rivertype"
)

// InsertMany implements rivertype.JobInsertMiddleware. River routes Insert, InsertTx, InsertMany, InsertManyTx
// and the InsertManyFast variants through it, on worker and insert-only clients alike.
//
// Inside a traced request it starts a producer span ("river.insert email.send") and stores that span's trace
// context in each job's metadata, together with the request ID and WithLogFields fields. Every batch is counted on
// titen.river.insert.jobs by kind and queue.
func (m *middleware) InsertMany(ctx context.Context, params []*rivertype.JobInsertParams,
	doInner func(context.Context) ([]*rivertype.JobInsertResult, error),
) ([]*rivertype.JobInsertResult, error) {
	ctx, span := startInsertSpan(ctx, params)
	defer span.End()

	if fields := m.metadataFields(ctx); fields != nil {
		for _, p := range params {
			p.Metadata = mergeMetadata(p.Metadata, fields)
		}
	}

	res, err := doInner(ctx)
	countInserted(ctx, params, err)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}

	return res, err
}

// startInsertSpan starts the producer span of a batch, but only below an existing span: an insert outside any
// trace (a script, a periodic job) would otherwise start a one-span trace of its own.
func startInsertSpan(ctx context.Context, params []*rivertype.JobInsertParams) (context.Context, trace.Span) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx, trace.SpanFromContext(ctx)
	}

	kind, queue := commonKindAndQueue(params)

	name := insertSpanPrefix
	if kind != "" {
		name += " " + kind
	}

	attrs := []attribute.KeyValue{
		semconv.MessagingSystemKey.String(messagingSystem),
		semconv.MessagingOperationTypeSend,
		semconv.MessagingOperationName("insert"),
	}
	if len(params) > 1 {
		attrs = append(attrs, semconv.MessagingBatchMessageCount(len(params)))
	}

	if queue != "" {
		attrs = append(attrs, semconv.MessagingDestinationName(queue))
	}

	return otel.GetTracerProvider().Tracer(ScopeName).Start(ctx, name, //nolint:spancheck // ended by InsertMany
		trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attrs...))
}

// commonKindAndQueue returns the job kind and queue shared by every job of a batch ("" when they differ).
func commonKindAndQueue(params []*rivertype.JobInsertParams) (kind, queue string) {
	for i, p := range params {
		if i == 0 {
			kind, queue = p.Kind, p.Queue

			continue
		}

		if p.Kind != kind {
			kind = ""
		}

		if p.Queue != queue {
			queue = ""
		}
	}

	return kind, queue
}
