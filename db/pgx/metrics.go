package titenpgx

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"weak"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// durationBuckets (seconds) are the semconv-recommended boundaries for db.client.operation.duration.
var durationBuckets = []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10}

// seriesKey identifies one series of operation metrics. Strings are cloned before being stored, so a key never
// keeps a whole SQL statement alive.
type seriesKey struct {
	name  string
	op    string
	table string
}

// opMetrics records db.client.operation.duration with bounded attributes: operation, table and query summary,
// never SQL text. Attribute sets are cached per series; past maxSeries series, new ones are folded into one
// db.query.summary="_OTHER" series.
type opMetrics struct {
	duration metric.Float64Histogram
	sets     *otelx.SetCache[seriesKey]
	base     []attribute.KeyValue
}

// newOpMetrics binds the histogram to the MeterProvider current when the pool is built.
func newOpMetrics(pool, database string) *opMetrics {
	h, err := otel.GetMeterProvider().Meter(ScopeName).Float64Histogram("db.client.operation.duration",
		metric.WithDescription("Duration of database client operations."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err != nil {
		otel.Handle(err)
	}

	base := []attribute.KeyValue{
		semconv.DBSystemNamePostgreSQL,
		semconv.DBClientConnectionPoolName(pool),
		semconv.DBNamespace(database),
	}

	other := attribute.NewSet(append(base, semconv.DBQuerySummary(otherValue))...)

	return &opMetrics{duration: h, base: base, sets: otelx.NewSetCache(maxSeries, other, cloneSeriesKey)}
}

// record adds one operation. A failed operation (sql.ErrNoRows isn't a failure) also carries error.type and
// db.response.status_code.
func (m *opMetrics) record(ctx context.Context, st *queryState, err error, seconds float64) {
	if m == nil || m.duration == nil {
		return
	}

	set := m.setFor(st)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		set = withError(set, err)
	}

	m.duration.Record(ctx, seconds, metric.WithAttributeSet(set))
}

// setFor returns the cached attribute set of st's series, creating it while under the series cap.
func (m *opMetrics) setFor(st *queryState) attribute.Set {
	return m.sets.Get(seriesKey{name: st.name, op: st.op, table: st.table}, m.newSet)
}

// newSet builds the attributes of one series.
func (m *opMetrics) newSet(k seriesKey) (attribute.Set, bool) {
	attrs := append([]attribute.KeyValue{}, m.base...)
	if k.op != "" {
		attrs = append(attrs, semconv.DBOperationName(k.op))
	}
	if k.table != "" {
		attrs = append(attrs, semconv.DBCollectionName(k.table))
	}
	if s := summary(k.name, k.op, k.table); s != "" {
		attrs = append(attrs, semconv.DBQuerySummary(s))
	}

	return attribute.NewSet(attrs...), true
}

// withError adds error.type and db.response.status_code to set.
func withError(set attribute.Set, err error) attribute.Set {
	code := sqlState(err)
	attrs := append(set.ToSlice(), semconv.ErrorTypeKey.String(errorType(err, code)))
	if code != "" {
		attrs = append(attrs, semconv.DBResponseStatusCode(code))
	}

	return attribute.NewSet(attrs...)
}

// cloneSeriesKey copies the strings of k, which may point into a whole SQL statement.
func cloneSeriesKey(k seriesKey) seriesKey {
	return seriesKey{name: strings.Clone(k.name), op: k.op, table: strings.Clone(k.table)}
}

// summary is db.query.summary: the explicit name, else "{operation} {table}", else the operation alone.
func summary(name, op, table string) string {
	switch {
	case name != "":
		return name
	case op != "" && table != "":
		return op + " " + table
	default:
		return op
	}
}

// observePool reports db.client.connection.count{state=idle|used} and db.client.connection.max from pool.Stat()
// on every metric collection.
//
// The callback holds the pool weakly, so a pool closed without Shutdown and dropped doesn't stay reachable from the
// MeterProvider; Shutdown unregisters it, and so does the pool's garbage collection (see track).
func observePool(pool *pgxpool.Pool, name string) (metric.Registration, error) {
	meter := otel.GetMeterProvider().Meter(ScopeName)

	count, err := meter.Int64ObservableUpDownCounter("db.client.connection.count",
		metric.WithDescription("The number of connections that are currently in state described by the state attribute."),
		metric.WithUnit("{connection}"))
	if err != nil {
		return nil, err
	}

	maxConns, err := meter.Int64ObservableUpDownCounter("db.client.connection.max",
		metric.WithDescription("The maximum number of open connections allowed."),
		metric.WithUnit("{connection}"))
	if err != nil {
		return nil, err
	}

	poolAttr := semconv.DBClientConnectionPoolName(name)
	idle := metric.WithAttributeSet(attribute.NewSet(poolAttr, semconv.DBClientConnectionStateIdle))
	used := metric.WithAttributeSet(attribute.NewSet(poolAttr, semconv.DBClientConnectionStateUsed))
	only := metric.WithAttributeSet(attribute.NewSet(poolAttr))

	wp := weak.Make(pool)
	observe := func(_ context.Context, o metric.Observer) error {
		p := wp.Value()
		if p == nil {
			return nil
		}

		s := p.Stat()
		o.ObserveInt64(count, int64(s.IdleConns()), idle)
		o.ObserveInt64(count, int64(s.AcquiredConns()), used)
		o.ObserveInt64(maxConns, int64(s.MaxConns()), only)

		return nil
	}

	return meter.RegisterCallback(observe, count, maxConns)
}
