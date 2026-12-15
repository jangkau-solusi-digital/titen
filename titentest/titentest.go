package titentest

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/log"
)

// New installs in-memory telemetry for the rest of the test (every span sampled, logs at debug level) and
// restores the previous providers, propagator and logger when the test ends.
func New(tb testing.TB) *T {
	tb.Helper()

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(rec))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader), sdkmetric.WithView(otelx.RequestDurationViews()...))
	buf := &buffer{}

	restore := install(tp, mp, buf)
	tb.Cleanup(func() {
		restore()
		_ = tp.Shutdown(context.Background())
		_ = mp.Shutdown(context.Background())
	})

	return &T{tb: tb, rec: rec, reader: reader, logs: buf, TracerProvider: tp, MeterProvider: mp}
}

// Reset forgets captured logs (spans and metrics are cumulative; compare counts instead).
func (t *T) Reset() { t.logs.reset() }

// install swaps the OTel globals and the base logger for in-memory ones and returns a function restoring them.
func install(tp *sdktrace.TracerProvider, mp *sdkmetric.MeterProvider, buf *buffer) (restore func()) {
	prevTP, prevMP, prevProp := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()

	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	restoreLog := log.Replace(log.New(log.Config{Writer: buf, Level: new(log.DebugLevel)}))

	return func() {
		restoreLog()
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		otel.SetTextMapPropagator(prevProp)
	}
}
