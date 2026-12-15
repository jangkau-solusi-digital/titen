// Testify, table-driven and sub-tests. TestLazy_Get swaps the global MeterProvider, so it is not parallel.
package otelx_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

func TestDurationBuckets(t *testing.T) {
	t.Parallel()

	t.Run("given the buckets when a caller changes its copy then the next call is unchanged", func(t *testing.T) {
		t.Parallel()

		got := otelx.DurationBuckets()
		got[0] = 99

		assert.InDelta(t, 0.005, otelx.DurationBuckets()[0], 1e-12)
		assert.InDelta(t, 300, otelx.DurationBuckets()[len(got)-1], 1e-12)
	})
}

func TestRequestDurationViews(t *testing.T) {
	t.Parallel()

	type args struct {
		instrument string
	}
	tests := []struct {
		name string
		args args
		want []float64
	}{
		{
			name: "given the HTTP server duration when recorded then uses the shared buckets",
			args: args{instrument: "http.server.request.duration"},
			want: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10},
		},
		{
			name: "given the RPC client duration when recorded then uses the shared buckets",
			args: args{instrument: "rpc.client.call.duration"},
			want: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10},
		},
		{
			name: "given another histogram when recorded then keeps its own buckets",
			args: args{instrument: "db.client.operation.duration"},
			want: []float64{1, 2},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reader := sdkmetric.NewManualReader()
			mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader), sdkmetric.WithView(otelx.RequestDurationViews()...))
			h, err := mp.Meter("test").Float64Histogram(tt.args.instrument, metric.WithExplicitBucketBoundaries(1, 2))
			assert.NoError(t, err)

			h.Record(context.Background(), 0.1)

			assert.Equal(t, tt.want, histogramBounds(t, reader))
		})
	}
}

func TestLazy_Get(t *testing.T) {
	prev := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(prev) })
	counter := otelx.Int64Counter("test", "test.calls")
	hist := otelx.Float64Histogram("test", "test.duration")

	t.Run("given a provider when the instrument is used then records into it", func(t *testing.T) {
		reader := installReader()

		counter.Get().Add(context.Background(), 2)
		otelx.Record(context.Background(), hist, 0.5)

		assert.Len(t, scopeMetrics(t, reader), 2)
	})

	t.Run("given a swapped provider when the instrument is used then follows the new provider", func(t *testing.T) {
		installReader()
		reader := installReader()

		counter.Get().Add(context.Background(), 1)

		assert.Len(t, scopeMetrics(t, reader), 1)
	})
}

func installReader() *sdkmetric.ManualReader {
	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))

	return reader
}

func scopeMetrics(t *testing.T, reader *sdkmetric.ManualReader) []metricdata.Metrics {
	t.Helper()

	var rm metricdata.ResourceMetrics
	assert.NoError(t, reader.Collect(context.Background(), &rm))

	var out []metricdata.Metrics
	for _, sm := range rm.ScopeMetrics {
		out = append(out, sm.Metrics...)
	}

	return out
}

func histogramBounds(t *testing.T, reader *sdkmetric.ManualReader) []float64 {
	t.Helper()

	for _, m := range scopeMetrics(t, reader) {
		if h, ok := m.Data.(metricdata.Histogram[float64]); ok {
			return h.DataPoints[0].Bounds
		}
	}

	return nil
}
