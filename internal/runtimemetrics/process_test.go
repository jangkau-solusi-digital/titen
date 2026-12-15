// Testify, sub-tests. An internal test of the process metric registration.
package runtimemetrics

import (
	goruntime "runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/jangkau-solusi-digital/titen/internal/metrictest"
)

func setupProcessTest(t *testing.T) map[string]metricdata.Metrics {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	assert.NoError(t, registerProcessMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))

	return metrictest.Collect(t, reader)
}

func TestRegisterProcessMetrics(t *testing.T) {
	t.Parallel()

	t.Run("given a running process when collected then reports uptime in seconds", func(t *testing.T) {
		t.Parallel()

		got := setupProcessTest(t)

		gauge, _ := got["process.uptime"].Data.(metricdata.Gauge[float64])
		assert.Equal(t, "s", got["process.uptime"].Unit)
		assert.Positive(t, gauge.DataPoints[0].Value)
	})

	t.Run("given a Linux process when collected then reports CPU time by mode and resident memory", func(t *testing.T) {
		t.Parallel()

		if goruntime.GOOS != "linux" {
			t.Skip("process.cpu.time and process.memory.usage are Linux only")
		}

		got := setupProcessTest(t)

		cpu := metrictest.SumPoints[float64](t, got["process.cpu.time"], "cpu.mode")
		cpuSum, _ := got["process.cpu.time"].Data.(metricdata.Sum[float64])
		rss := metrictest.SumPoints[int64](t, got["process.memory.usage"], "")
		assert.Equal(t, "s", got["process.cpu.time"].Unit)
		assert.True(t, cpuSum.IsMonotonic)
		assert.Contains(t, cpu, "user")
		assert.Contains(t, cpu, "system")
		assert.Positive(t, cpu["user"]+cpu["system"])
		assert.Equal(t, "By", got["process.memory.usage"].Unit)
		assert.Greater(t, rss[""], int64(1<<20))
	})
}
