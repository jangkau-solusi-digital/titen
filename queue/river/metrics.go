package titenriver

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/riverqueue/river/rivertype"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// insertedJobs counts inserted jobs by kind and queue: otelriver's river.insert_count only has a status.
var insertedJobs = otelx.Int64Counter(ScopeName, "titen.river.insert.jobs",
	metric.WithDescription("Jobs inserted, by kind, queue and outcome (success or error)."),
	metric.WithUnit("{job}"))

// riverMetricAttrs are the otelriver metric attributes titen keeps. otelriver also labels its work metrics with the
// attempt, the priority and the job's tags, which multiply series for every retry and every tag combination;
// those stay on titen's job spans instead.
var riverMetricAttrs = map[attribute.Key]bool{
	"kind":                        true,
	"queue":                       true,
	"status":                      true,
	"cancel":                      true,
	"snooze":                      true,
	"unique_skipped_as_duplicate": true,
	semconv.MessagingSystemKey:    true,
	"messaging.operation.name":    true,
}

var (
	_ metric.MeterProvider    = boundedMeterProvider{}
	_ metric.Meter            = boundedMeter{}
	_ metric.Int64Counter     = boundedInt64Counter{}
	_ metric.Int64Histogram   = boundedInt64Histogram{}
	_ metric.Float64Histogram = boundedFloat64Histogram{}
	_ metric.Float64Gauge     = boundedFloat64Gauge{}
)

// boundedMeterProvider hands otelriver meters whose instruments drop every attribute not in riverMetricAttrs.
type boundedMeterProvider struct {
	metric.MeterProvider
}

// boundedMeter wraps the instrument constructors otelriver uses.
type boundedMeter struct {
	metric.Meter
}

// boundedInt64Counter filters attributes before Add.
type boundedInt64Counter struct {
	metric.Int64Counter
}

// boundedInt64Histogram filters attributes before Record.
type boundedInt64Histogram struct {
	metric.Int64Histogram
}

// boundedFloat64Histogram filters attributes before Record.
type boundedFloat64Histogram struct {
	metric.Float64Histogram
}

// boundedFloat64Gauge filters attributes before Record.
type boundedFloat64Gauge struct {
	metric.Float64Gauge
}

// Meter implements metric.MeterProvider.
func (p boundedMeterProvider) Meter(name string, opts ...metric.MeterOption) metric.Meter {
	return boundedMeter{Meter: p.MeterProvider.Meter(name, opts...)}
}

// Int64Counter implements metric.Meter.
func (m boundedMeter) Int64Counter(name string, opts ...metric.Int64CounterOption) (metric.Int64Counter, error) {
	c, err := m.Meter.Int64Counter(name, opts...)

	return boundedInt64Counter{Int64Counter: c}, err
}

// Int64Histogram implements metric.Meter.
func (m boundedMeter) Int64Histogram(name string, opts ...metric.Int64HistogramOption) (metric.Int64Histogram, error) {
	h, err := m.Meter.Int64Histogram(name, opts...)

	return boundedInt64Histogram{Int64Histogram: h}, err
}

// Float64Histogram implements metric.Meter.
func (m boundedMeter) Float64Histogram(name string, opts ...metric.Float64HistogramOption) (metric.Float64Histogram, error) {
	h, err := m.Meter.Float64Histogram(name, opts...)

	return boundedFloat64Histogram{Float64Histogram: h}, err
}

// Float64Gauge implements metric.Meter.
func (m boundedMeter) Float64Gauge(name string, opts ...metric.Float64GaugeOption) (metric.Float64Gauge, error) {
	g, err := m.Meter.Float64Gauge(name, opts...)

	return boundedFloat64Gauge{Float64Gauge: g}, err
}

// Add implements metric.Int64Counter.
func (c boundedInt64Counter) Add(ctx context.Context, v int64, opts ...metric.AddOption) {
	c.Int64Counter.Add(ctx, v, metric.WithAttributeSet(keepRiverAttrs(metric.NewAddConfig(opts).Attributes())))
}

// Record implements metric.Int64Histogram.
func (h boundedInt64Histogram) Record(ctx context.Context, v int64, opts ...metric.RecordOption) {
	h.Int64Histogram.Record(ctx, v, boundedRecordOption(opts))
}

// Record implements metric.Float64Histogram.
func (h boundedFloat64Histogram) Record(ctx context.Context, v float64, opts ...metric.RecordOption) {
	h.Float64Histogram.Record(ctx, v, boundedRecordOption(opts))
}

// Record implements metric.Float64Gauge.
func (g boundedFloat64Gauge) Record(ctx context.Context, v float64, opts ...metric.RecordOption) {
	g.Float64Gauge.Record(ctx, v, boundedRecordOption(opts))
}

// countInserted adds a batch to titen.river.insert.jobs, one point per kind and queue.
func countInserted(ctx context.Context, params []*rivertype.JobInsertParams, err error) {
	outcome := outcomeSuccess
	if err != nil {
		outcome = outcomeError
	}

	type key struct{ kind, queue string }

	counts := make(map[key]int64, 1)
	for _, p := range params {
		counts[key{p.Kind, p.Queue}]++
	}

	for k, n := range counts {
		insertedJobs.Get().Add(ctx, n, metric.WithAttributes(
			attribute.String("river.job.kind", k.kind),
			semconv.MessagingDestinationName(k.queue),
			attribute.String("outcome", outcome)))
	}
}

// boundedRecordOption is opts' attributes, filtered.
func boundedRecordOption(opts []metric.RecordOption) metric.MeasurementOption {
	return metric.WithAttributeSet(keepRiverAttrs(metric.NewRecordConfig(opts).Attributes()))
}

// keepRiverAttrs drops the attributes not in riverMetricAttrs.
func keepRiverAttrs(set attribute.Set) attribute.Set {
	kept, _ := set.Filter(func(kv attribute.KeyValue) bool { return riverMetricAttrs[kv.Key] })

	return kept
}

// globalBoundedMeterProvider is the global MeterProvider with otelriver's attributes bounded.
func globalBoundedMeterProvider() metric.MeterProvider {
	return boundedMeterProvider{MeterProvider: otel.GetMeterProvider()}
}
