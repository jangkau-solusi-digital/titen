// Testify, sub-tests. An internal test of Start, against a meter provider of its own.
package runtimemetrics

import (
	"testing"

	"github.com/stretchr/testify/assert"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/jangkau-solusi-digital/titen/internal/metrictest"
)

func TestStart(t *testing.T) {
	t.Parallel()

	t.Run("given a meter provider when started then reports runtime, titen.go and process metrics", func(t *testing.T) {
		t.Parallel()

		reader := sdkmetric.NewManualReader()

		err := Start(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))

		got := metrictest.Collect(t, reader)
		assert.NoError(t, err)
		assert.Contains(t, got, "go.memory.used")
		assert.Contains(t, got, "titen.go.gc.cycles")
		assert.Contains(t, got, "process.uptime")
	})
}
