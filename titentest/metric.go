package titentest

import (
	"context"
	"fmt"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// Point is one metric data point.
type Point struct {
	// Attrs are the data point's attributes, values in their string form.
	Attrs map[string]string

	// Value is the counter or gauge value, or the histogram sum.
	Value float64

	// Count is the histogram observation count (0 for counters and gauges).
	Count uint64
}

// MetricAssert asserts on one metric's data points.
type MetricAssert struct {
	tb     testing.TB
	name   string
	points []Point
	found  bool
}

// Metric collects the named metric now and returns assertions on it.
func (t *T) Metric(name string) *MetricAssert {
	t.tb.Helper()

	var rm metricdata.ResourceMetrics
	if err := t.reader.Collect(context.Background(), &rm); err != nil {
		t.tb.Fatalf("titentest: collect metrics: %v", err)
	}

	m := &MetricAssert{tb: t.tb, name: name}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if md.Name == name {
				m.found = true
				m.points = append(m.points, points(md.Data)...)
			}
		}
	}

	return m
}

// Points returns the data points (optionally narrowed with Where).
func (m *MetricAssert) Points() []Point { return m.points }

// Where keeps only data points whose attribute key equals value.
func (m *MetricAssert) Where(key string, value any) *MetricAssert {
	out := &MetricAssert{tb: m.tb, name: m.name, found: m.found}

	for _, p := range m.points {
		if p.Attrs[key] == fmt.Sprint(value) {
			out.points = append(out.points, p)
		}
	}

	return out
}

// Exists fails the test if the metric was never recorded.
func (m *MetricAssert) Exists() *MetricAssert {
	m.tb.Helper()

	if !m.found || len(m.points) == 0 {
		m.tb.Errorf("titentest: metric %q has no data points", m.name)
	}

	return m
}

// Total returns the sum of counter values (or histogram counts) across the selected points.
func (m *MetricAssert) Total() float64 {
	var total float64

	for _, p := range m.points {
		if p.Count > 0 {
			total += float64(p.Count)
		} else {
			total += p.Value
		}
	}

	return total
}

// HasCount checks the total (counter sum or histogram observation count) across the selected points.
func (m *MetricAssert) HasCount(want float64) *MetricAssert {
	m.tb.Helper()

	if got := m.Total(); got != want {
		m.tb.Errorf("titentest: metric %q total = %v, want %v (points %v)", m.name, got, want, m.points)
	}

	return m
}

// SeriesCount returns how many distinct attribute sets were recorded (cardinality checks).
func (m *MetricAssert) SeriesCount() int { return len(m.points) }

// points flattens the data points of any sum, gauge or histogram.
func points(data metricdata.Aggregation) []Point {
	switch d := data.(type) {
	case metricdata.Sum[int64]:
		return valuePoints(d.DataPoints)
	case metricdata.Sum[float64]:
		return valuePoints(d.DataPoints)
	case metricdata.Gauge[int64]:
		return valuePoints(d.DataPoints)
	case metricdata.Gauge[float64]:
		return valuePoints(d.DataPoints)
	case metricdata.Histogram[int64]:
		return histogramPoints(d.DataPoints)
	case metricdata.Histogram[float64]:
		return histogramPoints(d.DataPoints)
	}

	return nil
}

// valuePoints converts counter and gauge data points.
func valuePoints[N int64 | float64](dps []metricdata.DataPoint[N]) []Point {
	out := make([]Point, 0, len(dps))
	for _, p := range dps {
		out = append(out, Point{Attrs: attrMap(p.Attributes), Value: float64(p.Value)})
	}

	return out
}

// histogramPoints converts histogram data points.
func histogramPoints[N int64 | float64](dps []metricdata.HistogramDataPoint[N]) []Point {
	out := make([]Point, 0, len(dps))
	for _, p := range dps {
		out = append(out, Point{Attrs: attrMap(p.Attributes), Value: float64(p.Sum), Count: p.Count})
	}

	return out
}

// attrMap renders an attribute set as strings.
func attrMap(s attribute.Set) map[string]string {
	out := map[string]string{}
	for _, kv := range s.ToSlice() {
		out[string(kv.Key)] = fmt.Sprint(kv.Value.AsInterface())
	}

	return out
}
