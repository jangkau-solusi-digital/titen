package runtimemetrics

import (
	"context"
	"math"
	"runtime/metrics"
	"sort"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// runtime/metrics names read by titen, on top of what the contrib runtime instrumentation reports.
const (
	rmGCCycles    = "/gc/cycles/total:gc-cycles"
	rmGCCPU       = "/cpu/classes/gc/total:cpu-seconds"
	rmHeapLive    = "/gc/heap/live:bytes"
	rmHeapObjects = "/gc/heap/objects:objects"
	rmSchedLat    = "/sched/latencies:seconds"
	rmGCPauses    = "/sched/pauses/total/gc:seconds"
)

// runtimeLatencyBounds are the histogram buckets (seconds) for scheduler latency and GC pauses. The runtime's own
// histograms have well over a hundred buckets; these 15 keep p50 to p99 readable at a fraction of the series.
var runtimeLatencyBounds = []float64{
	0.00001, 0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1,
}

var _ sdkmetric.Producer = (*runtimeHistograms)(nil)

// goInstruments are the titen.go.* instruments.
type goInstruments struct {
	gcCycles    metric.Int64ObservableCounter
	gcCPU       metric.Float64ObservableCounter
	heapLive    metric.Int64ObservableUpDownCounter
	heapObjects metric.Int64ObservableUpDownCounter
}

// runtimeHistograms is a metric producer for the runtime's latency histograms.
type runtimeHistograms struct {
	samples []metrics.Sample
	mu      sync.Mutex
}

// Histograms returns a metric producer for two Go runtime latency histograms: go.schedule.duration (how long
// runnable goroutines waited for a CPU) and titen.go.gc.pause.duration (stop-the-world GC pauses). The runtime
// keeps these histograms itself, so they're exported through a producer rather than an instrument.
func Histograms() sdkmetric.Producer {
	return &runtimeHistograms{samples: []metrics.Sample{{Name: rmSchedLat}, {Name: rmGCPauses}}}
}

// Produce reads both runtime histograms and converts them to OTel cumulative histograms.
func (r *runtimeHistograms) Produce(context.Context) ([]metricdata.ScopeMetrics, error) {
	r.mu.Lock()
	metrics.Read(r.samples)
	sched := rebucket(histogramValue(r.samples[0].Value))
	pauses := rebucket(histogramValue(r.samples[1].Value))
	r.mu.Unlock()

	now := time.Now()

	return []metricdata.ScopeMetrics{{
		Scope: instrumentation.Scope{Name: otelx.CoreScope},
		Metrics: []metricdata.Metrics{
			histogramMetric("go.schedule.duration",
				"The time goroutines have spent in the scheduler in a runnable state before actually running.", sched, now),
			histogramMetric("titen.go.gc.pause.duration",
				"Stop-the-world pauses caused by the garbage collector.", pauses, now),
		},
	}}, nil
}

// registerGoMetrics reports GC cycles, GC CPU time, the live heap and heap objects from runtime/metrics.
func registerGoMetrics(mp metric.MeterProvider) error {
	meter := mp.Meter(otelx.CoreScope)

	in, err := newGoInstruments(meter)
	if err != nil {
		return err
	}

	_, err = meter.RegisterCallback(in.observe, in.gcCycles, in.gcCPU, in.heapLive, in.heapObjects)

	return err
}

// newGoInstruments creates the titen.go.* instruments.
func newGoInstruments(meter metric.Meter) (goInstruments, error) {
	var (
		in  goInstruments
		err error
	)

	if in.gcCycles, err = meter.Int64ObservableCounter("titen.go.gc.cycles",
		metric.WithDescription("Completed GC cycles."),
		metric.WithUnit("{cycle}")); err != nil {
		return in, err
	}

	if in.gcCPU, err = meter.Float64ObservableCounter("titen.go.gc.cpu.time",
		metric.WithDescription("Estimated CPU time spent on garbage collection, including assists and pauses."),
		metric.WithUnit("s")); err != nil {
		return in, err
	}

	if in.heapLive, err = meter.Int64ObservableUpDownCounter("titen.go.memory.heap.live",
		metric.WithDescription("Heap memory still reachable after the last GC: the floor the GC can't go below."),
		metric.WithUnit("By")); err != nil {
		return in, err
	}

	in.heapObjects, err = meter.Int64ObservableUpDownCounter("titen.go.memory.heap.objects",
		metric.WithDescription("Objects on the heap, live or not yet swept."),
		metric.WithUnit("{object}"))

	return in, err
}

// observe reads the runtime samples. The slice is built per call: callbacks can run concurrently for several
// readers, and four samples are cheap.
func (in goInstruments) observe(_ context.Context, o metric.Observer) error {
	samples := []metrics.Sample{{Name: rmGCCycles}, {Name: rmGCCPU}, {Name: rmHeapLive}, {Name: rmHeapObjects}}
	metrics.Read(samples)

	o.ObserveInt64(in.gcCycles, uint64Value(samples[0].Value))
	o.ObserveFloat64(in.gcCPU, float64Value(samples[1].Value))
	o.ObserveInt64(in.heapLive, uint64Value(samples[2].Value))
	o.ObserveInt64(in.heapObjects, uint64Value(samples[3].Value))

	return nil
}

// histogramMetric wraps one cumulative data point as a metric.
func histogramMetric(name, desc string, dp metricdata.HistogramDataPoint[float64], now time.Time) metricdata.Metrics {
	dp.StartTime = processStart
	dp.Time = now
	dp.Attributes = *attribute.EmptySet()

	return metricdata.Metrics{
		Name:        name,
		Description: desc,
		Unit:        "s",
		Data: metricdata.Histogram[float64]{
			Temporality: metricdata.CumulativeTemporality,
			DataPoints:  []metricdata.HistogramDataPoint[float64]{dp},
		},
	}
}

// rebucket folds a runtime histogram into runtimeLatencyBounds. Each runtime bucket counts towards the OTel
// bucket holding its upper edge, so quantiles err on the slow side; the sum uses lower edges, so the mean errs
// on the fast side. Runtime buckets are narrow, so both errors are small.
func rebucket(h *metrics.Float64Histogram) metricdata.HistogramDataPoint[float64] {
	dp := metricdata.HistogramDataPoint[float64]{
		Bounds:       runtimeLatencyBounds,
		BucketCounts: make([]uint64, len(runtimeLatencyBounds)+1),
	}

	if h == nil {
		return dp
	}

	for i, n := range h.Counts {
		if n == 0 {
			continue
		}

		lower, upper := h.Buckets[i], h.Buckets[i+1]
		if math.IsInf(upper, 1) {
			upper = lower
		}

		dp.BucketCounts[sort.SearchFloat64s(runtimeLatencyBounds, upper)] += n
		dp.Count += n

		if lower > 0 && !math.IsInf(lower, 0) {
			dp.Sum += lower * float64(n)
		}
	}

	return dp
}

// histogramValue returns a runtime/metrics histogram (nil when the metric is unsupported).
func histogramValue(v metrics.Value) *metrics.Float64Histogram {
	if v.Kind() != metrics.KindFloat64Histogram {
		return nil
	}

	return v.Float64Histogram()
}

// uint64Value returns a runtime/metrics uint64 as int64 (0 when the metric is unsupported).
func uint64Value(v metrics.Value) int64 {
	if v.Kind() != metrics.KindUint64 {
		return 0
	}

	n := v.Uint64()
	if n > math.MaxInt64 {
		return math.MaxInt64
	}

	return int64(n)
}

// float64Value returns a runtime/metrics float64 (0 when the metric is unsupported).
func float64Value(v metrics.Value) float64 {
	if v.Kind() != metrics.KindFloat64 {
		return 0
	}

	return v.Float64()
}
