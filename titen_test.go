// Testify, table-driven and sub-tests. Every default is asserted here, so changing one fails a test. These tests
// set environment variables (t.Setenv) or install telemetry globals with Setup, so none of them is parallel. An
// internal test: it reads the resolved config.
package titen

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/jangkau-solusi-digital/titen/internal/metrictest"
	"github.com/jangkau-solusi-digital/titen/internal/mocks/sdktracemock"
	"github.com/jangkau-solusi-digital/titen/log"
)

var configEnv = []string{
	"TITEN_SHUTDOWN_TIMEOUT", "TITEN_ENV", "TITEN_SAMPLING", "TITEN_SAMPLING_RATIO", "TITEN_SLOW_THRESHOLD",
	"TITEN_LOG_LEVEL", "LOG_LEVEL", "TITEN_LOG_STACK", "TITEN_LOG_FORMAT", "OTEL_SERVICE_NAME",
}

type resolved struct {
	environment string
	serviceName string
	logLevel    string
	sampling    SamplingConfig
	shutdown    time.Duration
	logStack    bool
	logFormat   LogFormat
}

func setupTelemetryTest(t *testing.T) {
	t.Helper()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "")

	prevTP, prevMP, prevLog := otel.GetTracerProvider(), otel.GetMeterProvider(), log.Base()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		activeTail.Store(nil)
		log.Replace(prevLog)
	})
}

func TestNewConfig(t *testing.T) {
	defaultSampling := SamplingConfig{
		Mode: SamplingTail, Ratio: 0.1, SlowThreshold: time.Second, MaxSpansPerTrace: 1000, MaxTraces: 10000,
		DecisionTTL: 10 * time.Second,
	}

	type args struct {
		env  map[string]string
		opts []Option
	}
	tests := []struct {
		name string
		args args
		want resolved
	}{
		{
			name: "given no environment and no options when resolved then uses every default",
			args: args{env: map[string]string{"OTEL_SERVICE_NAME": "orders"}},
			want: resolved{environment: "production", serviceName: "orders", logLevel: "info", sampling: defaultSampling, shutdown: 5 * time.Second, logStack: true, logFormat: LogJSON},
		},
		{
			name: "given dev mode when resolved then logs pretty lines",
			args: args{env: map[string]string{"OTEL_SERVICE_NAME": "orders", "TITEN_ENV": "local"}},
			want: resolved{environment: "local", serviceName: "orders", logLevel: "info", sampling: defaultSampling, shutdown: 5 * time.Second, logStack: true, logFormat: LogPretty},
		},
		{
			name: "given dev mode and TITEN_LOG_FORMAT=json when resolved then logs JSON for a shipper",
			args: args{env: map[string]string{"OTEL_SERVICE_NAME": "orders", "TITEN_ENV": "local", "TITEN_LOG_FORMAT": "JSON"}},
			want: resolved{environment: "local", serviceName: "orders", logLevel: "info", sampling: defaultSampling, shutdown: 5 * time.Second, logStack: true, logFormat: LogJSON},
		},
		{
			name: "given environment variables when resolved then applies them",
			args: args{env: map[string]string{
				"TITEN_ENV": "local", "TITEN_SAMPLING": "RATIO", "TITEN_SAMPLING_RATIO": "0.25", "TITEN_SLOW_THRESHOLD": "300ms",
				"LOG_LEVEL": "debug", "OTEL_SERVICE_NAME": "orders", "TITEN_SHUTDOWN_TIMEOUT": "12s", "TITEN_LOG_STACK": "false",
				"TITEN_LOG_FORMAT": "pretty",
			}},
			want: resolved{
				environment: "local", serviceName: "orders", logLevel: "debug", shutdown: 12 * time.Second, logFormat: LogPretty,
				sampling: SamplingConfig{
					Mode: SamplingRatio, Ratio: 0.25, SlowThreshold: 300 * time.Millisecond, MaxSpansPerTrace: 1000,
					MaxTraces: 10000, DecisionTTL: 10 * time.Second,
				},
			},
		},
		{
			name: "given options and environment variables when resolved then options win",
			args: args{
				env: map[string]string{"OTEL_SERVICE_NAME": "orders", "TITEN_ENV": "local", "TITEN_LOG_STACK": "false", "TITEN_LOG_FORMAT": "json"},
				opts: []Option{
					WithServiceName("billing"), WithEnvironment("staging"), WithSampling(SamplingConfig{Ratio: 0.5}), WithLogStack(true),
					WithLogFormat(LogPretty),
				},
			},
			want: resolved{
				environment: "staging", serviceName: "billing", logLevel: "info", shutdown: 5 * time.Second, logStack: true,
				logFormat: LogPretty,
				sampling: SamplingConfig{
					Mode: SamplingTail, Ratio: 0.5, SlowThreshold: time.Second, MaxSpansPerTrace: 1000, MaxTraces: 10000,
					DecisionTTL: 10 * time.Second,
				},
			},
		},
		{
			name: "given invalid environment values when resolved then falls back to the defaults",
			args: args{env: map[string]string{
				"OTEL_SERVICE_NAME": "orders", "TITEN_SAMPLING": "bogus", "TITEN_SAMPLING_RATIO": "7", "TITEN_SLOW_THRESHOLD": "-1s",
				"LOG_LEVEL": "loud", "TITEN_LOG_STACK": "maybe", "TITEN_LOG_FORMAT": "xml",
			}},
			want: resolved{environment: "production", serviceName: "orders", logLevel: "info", sampling: defaultSampling, shutdown: 5 * time.Second, logStack: true, logFormat: LogJSON},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range configEnv {
				t.Setenv(k, tt.args.env[k])
			}

			c := newConfig(tt.args.opts)

			assert.Equal(t, tt.want, resolved{
				environment: c.environment, serviceName: c.serviceName, logLevel: c.logLevel.String(), sampling: c.sampling,
				shutdown: c.shutdown, logStack: *c.logStack, logFormat: c.logFormat,
			})
		})
	}

	t.Run("given no service name anywhere when resolved then falls back to the binary name", func(t *testing.T) {
		for _, k := range configEnv {
			t.Setenv(k, "")
		}

		c := newConfig(nil)

		assert.NotEmpty(t, c.serviceName)
	})
}

func TestOtlpProtocol(t *testing.T) {
	type args struct {
		general string
		traces  string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given no protocol set when resolved then uses the spec default http/protobuf", want: "http/protobuf"},
		{name: "given the general protocol when resolved then uses it", args: args{general: "grpc"}, want: "grpc"},
		{name: "given a signal-specific protocol when resolved then it wins", args: args{general: "grpc", traces: "http/protobuf"}, want: "http/protobuf"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", tt.args.general)
			t.Setenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", tt.args.traces)

			assert.Equal(t, tt.want, otlpProtocol("TRACES"))
		})
	}
}

func TestSetup(t *testing.T) {
	t.Run("given tail sampling when a run succeeds and one fails then exports only the failed one with the resource", func(t *testing.T) {
		setupTelemetryTest(t)
		exp := tracetest.NewInMemoryExporter()
		buf := &syncBuf{}
		tel, err := Setup(context.Background(), WithServiceName("orders"), WithVersion("1.2.3"),
			WithSpanExporter(exp), WithLogWriter(buf), WithoutRuntimeMetrics(), WithSampling(SamplingConfig{Ratio: 1e-12}))
		assert.NoError(t, err)

		_ = Run(context.Background(), "ok", func(context.Context) error { return nil })
		_ = Run(context.Background(), "fails", func(context.Context) error { return assert.AnError })
		assert.NoError(t, tel.TracerProvider().ForceFlush(context.Background()))
		t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })

		spans := exp.GetSpans()
		res := spans[0].Resource.Set()
		svc, _ := res.Value("service.name")
		ver, _ := res.Value("service.version")
		env, _ := res.Value("deployment.environment.name")
		assert.False(t, tel.Dev())
		assert.Len(t, spans, 1)
		assert.Equal(t, "fails", spans[0].Name)
		assert.Equal(t, codes.Error, spans[0].Status.Code)
		assert.Equal(t, "orders", svc.AsString())
		assert.Equal(t, "1.2.3", ver.AsString())
		assert.Equal(t, "production", env.AsString())
		assert.Len(t, buf.lines(t), 2)
		assert.Equal(t, "orders", buf.lines(t)[0]["service"])
	})

	t.Run("given no OTLP endpoint when set up then warns once and still works", func(t *testing.T) {
		setupTelemetryTest(t)
		buf := &syncBuf{}

		tel, err := Setup(context.Background(), WithLogWriter(buf), WithoutRuntimeMetrics())

		assert.NoError(t, err)
		assert.NoError(t, tel.Shutdown(context.Background()))
		assert.Contains(t, buf.lines(t)[0]["message"], "no OTLP endpoint")
	})

	t.Run("given the HTTP and RPC duration histograms when recorded then use the shared buckets below 5ms", func(t *testing.T) {
		setupTelemetryTest(t)
		reader := sdkmetric.NewManualReader()
		tel, err := Setup(context.Background(), WithoutExporters(), WithoutRuntimeMetrics(), WithMetricReader(reader),
			WithLogWriter(&syncBuf{}))
		assert.NoError(t, err)
		t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })

		recordAll(t, "http.server.request.duration", "http.client.request.duration", "rpc.server.call.duration",
			"rpc.client.call.duration", "db.client.operation.duration")

		got := histogramBoundsByName(t, reader)
		want := []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}
		assert.Equal(t, want, got["http.server.request.duration"])
		assert.Equal(t, want, got["http.client.request.duration"])
		assert.Equal(t, want, got["rpc.server.call.duration"])
		assert.Equal(t, want, got["rpc.client.call.duration"])
		assert.InDelta(t, 0.005, got["db.client.operation.duration"][0], 1e-12)
	})
}

func TestSetup_RuntimeMetrics(t *testing.T) {
	type args struct {
		opts []Option
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given the defaults when set up then registers runtime metrics", want: true},
		{name: "given WithoutRuntimeMetrics when set up then registers none", args: args{opts: []Option{WithoutRuntimeMetrics()}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTelemetryTest(t)
			reader := sdkmetric.NewManualReader()
			opts := append([]Option{WithoutExporters(), WithLogWriter(&syncBuf{}), WithMetricReader(reader)}, tt.args.opts...)

			tel, err := Setup(context.Background(), opts...)
			t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })

			got := metrictest.Collect(t, reader)
			assert.NoError(t, err)
			for _, name := range []string{"go.goroutine.count", "process.uptime", "titen.go.gc.cycles"} {
				assert.Equal(t, tt.want, got[name].Name == name, name)
			}
		})
	}
}

func TestTelemetry_Shutdown(t *testing.T) {
	t.Run("given an exporter that never finishes when shut down then returns an error once the timeout passes", func(t *testing.T) {
		setupTelemetryTest(t)
		exp := sdktracemock.NewSpanExporter(t)
		exp.EXPECT().ExportSpans(mock.Anything, mock.Anything).RunAndReturn(waitForExport).Maybe()
		exp.EXPECT().Shutdown(mock.Anything).RunAndReturn(waitForCancel).Maybe()
		tel, err := Setup(context.Background(), WithSpanExporter(exp), WithLogWriter(&syncBuf{}),
			WithoutRuntimeMetrics(), WithShutdownTimeout(150*time.Millisecond), WithSampling(SamplingConfig{Ratio: 1}))
		assert.NoError(t, err)
		_ = Run(context.Background(), "x", func(context.Context) error { return nil })
		start := time.Now()

		err = tel.Shutdown(context.Background())

		assert.Error(t, err)
		assert.Less(t, time.Since(start), 2*time.Second)
	})
}

func waitForCancel(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func waitForExport(ctx context.Context, _ []sdktrace.ReadOnlySpan) error { return waitForCancel(ctx) }

func recordAll(t *testing.T, names ...string) {
	t.Helper()

	semconv := metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10)
	for _, name := range names {
		h, err := otel.Meter("test").Float64Histogram(name, semconv)
		assert.NoError(t, err)
		h.Record(context.Background(), 0.0007)
	}
}

func histogramBoundsByName(t *testing.T, reader sdkmetric.Reader) map[string][]float64 {
	t.Helper()

	out := map[string][]float64{}
	for name, m := range metrictest.Collect(t, reader) {
		if h, ok := m.Data.(metricdata.Histogram[float64]); ok {
			out[name] = h.DataPoints[0].Bounds
		}
	}

	return out
}
