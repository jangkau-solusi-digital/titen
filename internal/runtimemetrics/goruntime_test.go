// Testify, table-driven and sub-tests. An internal test of the Go runtime metrics and their re-bucketing.
package runtimemetrics

import (
	"math"
	goruntime "runtime"
	"runtime/metrics"
	"testing"

	"github.com/stretchr/testify/assert"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/jangkau-solusi-digital/titen/internal/metrictest"
)

func TestRegisterGoMetrics(t *testing.T) {
	t.Parallel()

	t.Run("given a GC has run when collected then reports cycles, GC CPU time and the live heap", func(t *testing.T) {
		t.Parallel()

		reader := sdkmetric.NewManualReader()
		assert.NoError(t, registerGoMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))
		goruntime.GC()

		got := metrictest.Collect(t, reader)

		assert.Positive(t, metrictest.SumPoints[int64](t, got["titen.go.gc.cycles"], "")[""])
		assert.GreaterOrEqual(t, metrictest.SumPoints[float64](t, got["titen.go.gc.cpu.time"], "")[""], 0.0)
		assert.Positive(t, metrictest.SumPoints[int64](t, got["titen.go.memory.heap.live"], "")[""])
		assert.Positive(t, metrictest.SumPoints[int64](t, got["titen.go.memory.heap.objects"], "")[""])
		assert.Equal(t, "s", got["titen.go.gc.cpu.time"].Unit)
		assert.Equal(t, "By", got["titen.go.memory.heap.live"].Unit)
	})
}

func TestHistograms(t *testing.T) {
	t.Parallel()

	type args struct {
		metric string
	}
	tests := []struct {
		name string
		args args
	}{
		{name: "given the scheduler latency when produced then is a compact cumulative histogram", args: args{metric: "go.schedule.duration"}},
		{name: "given the GC pauses when produced then is a compact cumulative histogram with pauses", args: args{metric: "titen.go.gc.pause.duration"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reader := sdkmetric.NewManualReader(sdkmetric.WithProducer(Histograms()))
			_ = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			goruntime.GC()

			got := metrictest.Collect(t, reader)[tt.args.metric]

			hist, _ := got.Data.(metricdata.Histogram[float64])
			assert.Equal(t, "s", got.Unit)
			assert.Equal(t, metricdata.CumulativeTemporality, hist.Temporality)
			assert.Len(t, hist.DataPoints, 1)
			assert.Equal(t, runtimeLatencyBounds, hist.DataPoints[0].Bounds)
			assert.Len(t, hist.DataPoints[0].BucketCounts, len(runtimeLatencyBounds)+1)
			assert.Equal(t, hist.DataPoints[0].Count, sum(hist.DataPoints[0].BucketCounts))
			assert.Positive(t, hist.DataPoints[0].Count)
		})
	}
}

func TestRebucket(t *testing.T) {
	t.Parallel()

	runtimeHist := &metrics.Float64Histogram{
		Buckets: []float64{math.Inf(-1), 0.00001, 0.00002, 0.5, math.Inf(1)},
		Counts:  []uint64{1, 2, 3, 4},
	}
	wantCounts := make([]uint64, len(runtimeLatencyBounds)+1)
	wantCounts[0], wantCounts[1], wantCounts[13] = 1, 2, 7

	type args struct {
		h *metrics.Float64Histogram
	}
	tests := []struct {
		name       string
		args       args
		wantCounts []uint64
		wantCount  uint64
		wantSum    float64
	}{
		{
			name:       "given runtime buckets when re-bucketed then counts land at their upper edges and the sum uses lower edges",
			args:       args{h: runtimeHist},
			wantCounts: wantCounts,
			wantCount:  10,
			wantSum:    2*0.00001 + 3*0.00002 + 4*0.5,
		},
		{
			name:       "given no histogram when re-bucketed then returns empty buckets",
			wantCounts: make([]uint64, len(runtimeLatencyBounds)+1),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := rebucket(tt.args.h)

			assert.Equal(t, tt.wantCounts, got.BucketCounts)
			assert.Equal(t, tt.wantCount, got.Count)
			assert.InDelta(t, tt.wantSum, got.Sum, 1e-12)
		})
	}
}

func sum(counts []uint64) uint64 {
	var n uint64
	for _, c := range counts {
		n += c
	}

	return n
}
