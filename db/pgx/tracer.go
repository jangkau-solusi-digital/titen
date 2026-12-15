package titenpgx

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/multitracer"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/log"
)

// waitBuckets (seconds) cover a free idle connection (~µs) up to a saturated pool waiting on new connections.
var waitBuckets = []float64{0.0001, 0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10}

// queryTracer must keep implementing every pgx tracer hook titen relies on.
var (
	_ pgx.QueryTracer       = (*queryTracer)(nil)
	_ pgx.PrepareTracer     = (*queryTracer)(nil)
	_ pgx.CopyFromTracer    = (*queryTracer)(nil)
	_ pgx.BatchTracer       = (*queryTracer)(nil)
	_ pgxpool.AcquireTracer = (*queryTracer)(nil)
)

// queryTracer is titen's half of the pgx tracer; otelpgx is the other half (see newTracer). It
//   - names spans after db.query.summary (the query name, or "{operation} {table}") and sets
//     db.operation.name / db.collection.name / db.query.summary / db.response.status_code and the sanitized
//     db.query.text,
//   - records db.client.operation.duration with the same bounded attributes (never SQL text),
//   - logs slow queries without their SQL text or arguments,
//   - records db.client.connection.wait_time for pool acquires.
type queryTracer struct {
	waitTime  metric.Float64Histogram
	poolAttr  metric.RecordOption
	ops       *opMetrics
	pool      string
	slow      time.Duration // <= 0: no slow-query log
	sanitized bool          // record the sanitized db.query.text on spans
}

// queryState travels in the context from a Trace*Start hook to the matching end hook. The statement is parsed at
// most once, and only when something needs it (a recording span, a metric, or a slow-query line).
type queryState struct {
	start  time.Time
	sql    string
	name   string // explicit query name: WithQueryName or a "-- name:" comment
	op     string
	table  string
	parsed bool
}

type (
	stateKey   struct{}
	acquireKey struct{}
)

// newTracer composes titen's tracer with otelpgx. otelpgx creates the spans; its metrics are switched off because
// titen records db.client.operation.duration itself, with the table and query summary otelpgx can't add.
func newTracer(cfg config, pool, database string) *multitracer.Tracer {
	oo := []otelpgx.Option{
		otelpgx.WithSpanNameCtxFunc(spanOperation),
		otelpgx.WithMeterProvider(noop.NewMeterProvider()),
	}
	if !cfg.statement {
		oo = append(oo, otelpgx.WithDisableSQLStatementInAttributes())
	}
	if !cfg.acquireSpans {
		oo = append(oo, otelpgx.WithDisableAcquireTracer())
	}

	// Order matters: titen's tracer runs first on start (it stores the parsed statement for otelpgx's naming hooks)
	// and first on end, while otelpgx's span is still open, so it can rename it and add attributes.
	qt := newQueryTracer(cfg.slowQuery, pool, database)
	qt.sanitized = !cfg.statement && !cfg.noQueryText

	return multitracer.New(qt, otelpgx.NewTracer(oo...))
}

func newQueryTracer(slow time.Duration, pool, database string) *queryTracer {
	// Bound to the MeterProvider current when the pool is built, like otelpgx's own instruments.
	h, err := otel.GetMeterProvider().Meter(ScopeName).Float64Histogram("db.client.connection.wait_time",
		metric.WithDescription("The time it took to obtain an open connection from the pool."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(waitBuckets...))
	if err != nil {
		otel.Handle(err)
	}

	return &queryTracer{
		waitTime: h,
		poolAttr: metric.WithAttributeSet(attribute.NewSet(semconv.DBClientConnectionPoolName(pool))),
		ops:      newOpMetrics(pool, database),
		pool:     pool,
		slow:     slow,
	}
}

// TraceQueryStart implements pgx.QueryTracer.
func (t *queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return withState(ctx, data.SQL)
}

// TraceQueryEnd implements pgx.QueryTracer.
func (t *queryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if st, ok := ctx.Value(stateKey{}).(*queryState); ok {
		t.finish(ctx, st, data.Err)
	}
}

// TracePrepareStart implements pgx.PrepareTracer.
func (t *queryTracer) TracePrepareStart(ctx context.Context, _ *pgx.Conn, data pgx.TracePrepareStartData) context.Context {
	return withState(ctx, data.SQL)
}

// TracePrepareEnd implements pgx.PrepareTracer. Preparing is not a query, so it is never logged as slow.
func (t *queryTracer) TracePrepareEnd(ctx context.Context, _ *pgx.Conn, data pgx.TracePrepareEndData) {
	st, ok := ctx.Value(stateKey{}).(*queryState)
	span := trace.SpanFromContext(ctx)
	if !ok || !span.IsRecording() {
		return
	}

	st.parse()
	t.annotate(span, st, data.Err)

	// Distinct from the query span it usually sits under (pgx prepares on a statement-cache miss).
	if s := summary(st.name, st.op, st.table); s != "" {
		span.SetName("prepare " + s)
	}
}

// TraceCopyFromStart implements pgx.CopyFromTracer.
func (t *queryTracer) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceCopyFromStartData) context.Context {
	st := &queryState{
		start:  time.Now(),
		name:   queryName(ctx, ""),
		op:     "COPY",
		table:  strings.Join(data.TableName, "."),
		parsed: true,
	}

	return context.WithValue(ctx, stateKey{}, st)
}

// TraceCopyFromEnd implements pgx.CopyFromTracer.
func (t *queryTracer) TraceCopyFromEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceCopyFromEndData) {
	if st, ok := ctx.Value(stateKey{}).(*queryState); ok {
		t.finish(ctx, st, data.Err)
	}
}

// TraceBatchStart implements pgx.BatchTracer. A batch is measured as one operation, db.operation.name "BATCH";
// otelpgx still adds a span per queued query.
func (t *queryTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	st := &queryState{start: time.Now(), name: queryName(ctx, ""), op: "BATCH", parsed: true}

	return context.WithValue(ctx, stateKey{}, st)
}

// TraceBatchQuery implements pgx.BatchTracer. Queued queries are counted in the batch's operation.
func (t *queryTracer) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}

// TraceBatchEnd implements pgx.BatchTracer.
func (t *queryTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchEndData) {
	if st, ok := ctx.Value(stateKey{}).(*queryState); ok {
		t.finish(ctx, st, data.Err)
	}
}

// TraceAcquireStart implements pgxpool.AcquireTracer.
func (t *queryTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return context.WithValue(ctx, acquireKey{}, time.Now())
}

// TraceAcquireEnd implements pgxpool.AcquireTracer.
func (t *queryTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	start, ok := ctx.Value(acquireKey{}).(time.Time)
	if !ok || data.Err != nil || t.waitTime == nil {
		return
	}

	t.waitTime.Record(ctx, time.Since(start).Seconds(), t.poolAttr)
}

// finish records the operation metric, annotates the span and logs the query when it was slow.
func (t *queryTracer) finish(ctx context.Context, st *queryState, err error) {
	elapsed := time.Since(st.start)
	st.parse()

	t.ops.record(ctx, st, err, elapsed.Seconds())

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		t.annotate(span, st, err)
	}

	if t.slow > 0 && elapsed >= t.slow {
		t.logSlow(ctx, st, err, elapsed)
	}
}

// logSlow writes the slow-query line: operation and table only, never SQL text or arguments.
func (t *queryTracer) logSlow(ctx context.Context, st *queryState, err error, elapsed time.Duration) {
	fields := make([]log.Field, 0, 7)
	fields = append(fields, log.Str("db_operation", orOther(st.op)))
	if st.table != "" {
		fields = append(fields, log.Str("db_table", st.table))
	}
	if st.name != "" {
		fields = append(fields, log.Str("db_query", st.name))
	}
	if code := sqlState(err); code != "" {
		fields = append(fields, log.Str("db_status_code", code))
	}

	log.Warn(ctx, "slow query", append(fields, log.Str("db_pool", t.pool), log.Dur("duration_ms", elapsed),
		log.Dur("threshold_ms", t.slow))...)
}

// annotate runs before otelpgx ends the span: it applies the semconv name and attributes otelpgx doesn't set.
func (t *queryTracer) annotate(span trace.Span, st *queryState, err error) {
	if st.op != "" {
		span.SetAttributes(semconv.DBOperationName(st.op))
	}
	if st.table != "" {
		span.SetAttributes(semconv.DBCollectionName(st.table))
	}
	if s := summary(st.name, st.op, st.table); s != "" {
		span.SetName(s)
		span.SetAttributes(semconv.DBQuerySummary(s))
	}
	if t.sanitized && st.sql != "" {
		span.SetAttributes(semconv.DBQueryText(sanitizeSQL(st.sql)))
	}

	if err == nil || errors.Is(err, sql.ErrNoRows) {
		return
	}

	code := sqlState(err)
	if code != "" {
		span.SetAttributes(semconv.DBResponseStatusCode(code))
	}
	span.SetAttributes(semconv.ErrorTypeKey.String(errorType(err, code)))
}

func (q *queryState) parse() {
	if !q.parsed {
		q.op, q.table = parseSQL(q.sql)
		q.parsed = true
	}
}

// spanOperation is otelpgx's span-name hook. It returns only the operation: otelpgx also uses it for
// db.operation.name (and for batch statements, which titen can't rename). The table is added on end.
func spanOperation(ctx context.Context, sql string) string {
	if op := operationOf(ctx, sql); op != "" {
		return op
	}

	return otelpgx.SQLOperationName(ctx, sql)
}

// operationOf reuses the statement parsed by titen's start hook when there is one.
func operationOf(ctx context.Context, sql string) string {
	if st, ok := ctx.Value(stateKey{}).(*queryState); ok && st.sql == sql {
		st.parse()

		return st.op
	}

	op, _ := parseSQL(sql)

	return op
}

// withState starts tracking a statement for the end hooks.
func withState(ctx context.Context, sql string) context.Context {
	return context.WithValue(ctx, stateKey{}, &queryState{start: time.Now(), sql: sql, name: queryName(ctx, sql)})
}

func orOther(op string) string {
	if op == "" {
		return otherValue
	}

	return op
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}

	return ""
}

// errorType is error.type: the SQLSTATE code, "timeout", "canceled" or "_OTHER".
func errorType(err error, code string) string {
	if code != "" {
		return code
	}

	if typ, ok := otelx.ContextErrorType(err); ok {
		return typ
	}

	return otherValue
}
