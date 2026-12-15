package metrictest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// Collect collects reader once and returns the metrics by name.
func Collect(t *testing.T, reader sdkmetric.Reader) map[string]metricdata.Metrics {
	t.Helper()

	var rm metricdata.ResourceMetrics
	assert.NoError(t, reader.Collect(context.Background(), &rm))

	byName := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			byName[m.Name] = m
		}
	}

	return byName
}

// SumPoints returns the data points of the sum m keyed by the value of attribute key ("" when a point lacks it).
// It fails the test when m is not a sum of N.
func SumPoints[N int64 | float64](t *testing.T, m metricdata.Metrics, key string) map[string]N {
	t.Helper()

	points := map[string]N{}

	sum, ok := m.Data.(metricdata.Sum[N])
	if !assert.True(t, ok, "%s is a %T", m.Name, m.Data) {
		return points
	}

	for _, dp := range sum.DataPoints {
		v, _ := dp.Attributes.Value(attribute.Key(key))
		points[v.AsString()] = dp.Value
	}

	return points
}
