// Shared helpers for the core package's internal tests: in-memory OTel globals, a log buffer and metric lookups.
package titen

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/internal/metrictest"
	"github.com/jangkau-solusi-digital/titen/log"
)

type syncBuf struct {
	b  bytes.Buffer
	mu sync.Mutex
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.Write(p)
}

func (s *syncBuf) raw() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.String()
}

func (s *syncBuf) lines(t *testing.T) []map[string]any {
	t.Helper()

	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(s.raw()), "\n") {
		if l == "" {
			continue
		}

		var m map[string]any
		assert.NoError(t, json.Unmarshal([]byte(l), &m), l)
		out = append(out, m)
	}

	return out
}

// installGlobals swaps the OTel globals and the base logger for in-memory ones until the test ends. Tests that
// call it can't run in parallel.
func installGlobals(t *testing.T) (*tracetest.SpanRecorder, *sdkmetric.ManualReader, *syncBuf) {
	t.Helper()

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	prevTP, prevMP := otel.GetTracerProvider(), otel.GetMeterProvider()
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)

	buf := &syncBuf{}
	restore := log.Replace(log.New(log.Config{Writer: buf, Level: new(zerolog.DebugLevel)}))
	t.Cleanup(func() {
		restore()
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
	})

	return rec, reader, buf
}

func findHistogram(t *testing.T, reader sdkmetric.Reader, name string) metricdata.Histogram[float64] {
	t.Helper()

	h, ok := metrictest.Collect(t, reader)[name].Data.(metricdata.Histogram[float64])
	assert.True(t, ok, "metric %s is a histogram", name)

	return h
}

func globalsForBench(b *testing.B, tp trace.TracerProvider) {
	b.Helper()

	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	b.Cleanup(func() { otel.SetTracerProvider(prev) })
}
