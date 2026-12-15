package otelx

import (
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

// requestDurationBuckets (seconds) are the semconv HTTP and RPC duration buckets with three boundaries added below
// 5ms. The semconv list starts at 5ms, so every fast internal call would land in one bucket and p95 would read
// ~4.75ms whatever the real latency. The semconv boundaries are all kept, so queries written for them still work.
var requestDurationBuckets = []float64{
	0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10,
}

// requestDurations are the request and call duration histograms otelhttp and otelgrpc record.
var requestDurations = []string{
	"http.server.request.duration",
	"http.client.request.duration",
	"rpc.server.call.duration",
	"rpc.client.call.duration",
}

// RequestDurationViews gives the HTTP and RPC duration histograms the same buckets (semconv plus 0.5, 1 and
// 2.5ms), so their latencies compare like for like. A view wins over the boundaries the instrumentation advises.
func RequestDurationViews() []sdkmetric.View {
	views := make([]sdkmetric.View, 0, len(requestDurations))
	for _, name := range requestDurations {
		views = append(views, sdkmetric.NewView(
			sdkmetric.Instrument{Name: name},
			sdkmetric.Stream{Aggregation: sdkmetric.AggregationExplicitBucketHistogram{Boundaries: append([]float64(nil), requestDurationBuckets...)}},
		))
	}

	return views
}
