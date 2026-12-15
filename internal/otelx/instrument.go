package otelx

import (
	"context"
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// CoreScope is the instrumentation scope of the core module's own spans and metrics (titen.ScopeName). Internal
// packages use it because they can't import the root package.
const CoreScope = "github.com/jangkau-solusi-digital/titen"

// durationBuckets (seconds) follow the semconv HTTP duration buckets, extended for background jobs.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10, 30, 60, 300}

// Lazy creates an instrument from the current global MeterProvider and re-creates it if the global changes
// (titen.Setup or titentest swapping providers). The fast path is one atomic load, no lock.
type Lazy[I any] struct {
	cur    atomic.Pointer[lazyEntry[I]]
	create func(metric.Meter) (I, error)
	scope  string
	mu     sync.Mutex
}

type lazyEntry[I any] struct {
	mp   metric.MeterProvider
	inst I
}

// NewLazy returns a lazily created instrument in the given instrumentation scope.
func NewLazy[I any](scope string, create func(metric.Meter) (I, error)) *Lazy[I] {
	return &Lazy[I]{scope: scope, create: create}
}

// Get returns the instrument bound to the current global MeterProvider.
func (l *Lazy[I]) Get() I {
	mp := otel.GetMeterProvider()
	if e := l.cur.Load(); e != nil && e.mp == mp {
		return e.inst
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if e := l.cur.Load(); e != nil && e.mp == mp {
		return e.inst
	}

	inst, err := l.create(mp.Meter(l.scope))
	if err != nil {
		otel.Handle(err)
	}

	l.cur.Store(&lazyEntry[I]{mp: mp, inst: inst})

	return inst
}

// Float64Histogram is a lazily created histogram.
func Float64Histogram(scope, name string, opts ...metric.Float64HistogramOption) *Lazy[metric.Float64Histogram] {
	return NewLazy(scope, func(m metric.Meter) (metric.Float64Histogram, error) { return m.Float64Histogram(name, opts...) })
}

// Int64Counter is a lazily created counter.
func Int64Counter(scope, name string, opts ...metric.Int64CounterOption) *Lazy[metric.Int64Counter] {
	return NewLazy(scope, func(m metric.Meter) (metric.Int64Counter, error) { return m.Int64Counter(name, opts...) })
}

// Record is a convenience for Lazy histograms.
func Record(ctx context.Context, h *Lazy[metric.Float64Histogram], v float64, opts ...metric.RecordOption) {
	h.Get().Record(ctx, v, opts...)
}

// DurationBuckets returns the bucket boundaries (seconds) for job and message durations: the semconv HTTP
// duration buckets, extended to 5 minutes for background jobs. It returns a copy, so callers can't change them
// for everyone else.
func DurationBuckets() []float64 { return append([]float64(nil), durationBuckets...) }
