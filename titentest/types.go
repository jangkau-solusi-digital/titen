package titentest

import (
	"bytes"
	"sync"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// T holds the in-memory telemetry of one test. Build it with New.
type T struct {
	tb     testing.TB
	rec    *tracetest.SpanRecorder
	reader *sdkmetric.ManualReader
	logs   *buffer

	// TracerProvider is the global tracer provider for the rest of the test, for code that takes one explicitly.
	TracerProvider *sdktrace.TracerProvider

	// MeterProvider is the global meter provider for the rest of the test, for code that takes one explicitly.
	MeterProvider *sdkmetric.MeterProvider
}

// buffer is a goroutine-safe log sink.
type buffer struct {
	b  bytes.Buffer
	mu sync.Mutex
}
