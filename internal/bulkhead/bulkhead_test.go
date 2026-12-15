// Testify, sub-tests: the cases differ in how the bulkhead is arranged (free, full, cancelled, released).
// TestBulkhead_ReportActive swaps the global MeterProvider, so it is not parallel.
package bulkhead_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/jangkau-solusi-digital/titen/internal/bulkhead"
)

func setupBulkheadTest(t *testing.T) *bulkhead.Bulkhead {
	t.Helper()

	return bulkhead.New(1)
}

func TestBulkhead_Acquire(t *testing.T) {
	t.Parallel()

	t.Run("given a free slot when Acquire called then takes it", func(t *testing.T) {
		t.Parallel()

		b := setupBulkheadTest(t)

		got := b.Acquire(context.Background())

		assert.True(t, got)
		assert.Equal(t, 1, b.InFlight())
	})

	t.Run("given a full bulkhead when Acquire called then sheds after MaxWait", func(t *testing.T) {
		t.Parallel()

		b := setupBulkheadTest(t)
		b.Acquire(context.Background())
		start := time.Now()

		got := b.Acquire(context.Background())

		assert.False(t, got)
		assert.GreaterOrEqual(t, time.Since(start), bulkhead.MaxWait)
	})

	t.Run("given a full bulkhead when the context is cancelled then gives up without a slot", func(t *testing.T) {
		t.Parallel()

		b := setupBulkheadTest(t)
		b.Acquire(context.Background())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		got := b.Acquire(ctx)

		assert.False(t, got)
	})

	t.Run("given a released slot when Acquire called then reuses it", func(t *testing.T) {
		t.Parallel()

		b := setupBulkheadTest(t)
		b.Acquire(context.Background())
		b.Release()

		got := b.Acquire(context.Background())

		assert.True(t, got)
		assert.Equal(t, 1, b.InFlight())
	})
}

func TestMaxWait(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 20*time.Millisecond, bulkhead.MaxWait)
}

func TestBulkhead_ReportActive(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	prev := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(prev) })

	b := setupBulkheadTest(t)
	b.Acquire(context.Background())

	b.ReportActive("test", "test.active_requests", "In-flight requests.")
	b.ReportActive("test", "test.active_requests", "In-flight requests.")

	var rm metricdata.ResourceMetrics
	assert.NoError(t, reader.Collect(context.Background(), &rm))
	assert.Len(t, rm.ScopeMetrics, 1)
	assert.Len(t, rm.ScopeMetrics[0].Metrics, 1)
	sum, ok := rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Sum[int64])
	assert.True(t, ok)
	assert.Equal(t, int64(1), sum.DataPoints[0].Value)
}
