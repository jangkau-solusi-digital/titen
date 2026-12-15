package titen

import (
	"context"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// BenchmarkSampling measures one trace of a root + 4 child spans under each sampling mode,
// exporting to a no-op exporter through the batch processor.
func BenchmarkSampling(b *testing.B) {
	modes := []SamplingMode{SamplingRatio, SamplingCollector, SamplingTail}
	for _, m := range modes {
		b.Run(string(m), func(b *testing.B) {
			s := SamplingConfig{Mode: m, Ratio: 0.1}.withDefaults()
			mp := sdkmetric.NewMeterProvider()
			tp := newTracerProvider(context.Background(), tracingInputs{exporter: tracetest.NewNoopExporter(), sampling: s, meters: mp})
			defer func() { _ = tp.Shutdown(context.Background()); activeTail.Store(nil) }()
			tr := tp.Tracer("bench")
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					ctx, root := tr.Start(context.Background(), "root")
					for range 4 {
						_, c := tr.Start(ctx, "child")
						c.End()
					}
					root.End()
				}
			})
		})
	}
}
