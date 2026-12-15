package titen

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/internal/runtimemetrics"
	"github.com/jangkau-solusi-digital/titen/internal/tailsample"
	"github.com/jangkau-solusi-digital/titen/log"
)

// defaultMetricInterval is how often metrics are exported unless OTEL_METRIC_EXPORT_INTERVAL says otherwise.
const defaultMetricInterval = 15 * time.Second

// activeTail is the processor of the current tail-sampling TracerProvider (nil in other modes), for KeepTrace and
// TraceKept.
var activeTail atomic.Pointer[tailsample.Processor]

// Telemetry holds the configured providers. Call Shutdown before the process exits to flush them.
type Telemetry struct {
	logger         zerolog.Logger
	tracerProvider *sdktrace.TracerProvider
	meterProvider  *sdkmetric.MeterProvider
	resource       *resource.Resource
	env            string
	shutdown       []func(context.Context) error
	timeout        time.Duration
}

// tracingInputs is what newTracerProvider builds the tracer provider from.
type tracingInputs struct {
	exporter sdktrace.SpanExporter // nil: nothing is exported
	resource *resource.Resource
	meters   *sdkmetric.MeterProvider
	sampling SamplingConfig
}

// Setup configures logging, tracing and metrics, installs them as globals, and returns a handle to shut them down.
func Setup(ctx context.Context, opts ...Option) (*Telemetry, error) {
	cfg := newConfig(opts)
	tel := &Telemetry{env: cfg.environment, timeout: cfg.shutdown}
	tel.logger = setupLogging(cfg)

	res, err := newResource(ctx, cfg)
	if err != nil {
		return nil, errs.Wrap(err, "titen: resource")
	}

	tel.resource = res

	// Metrics first: the tail sampler records its decisions as metrics.
	if err := tel.setupMetrics(ctx, cfg); err != nil {
		return nil, err
	}

	if err := tel.setupTracing(ctx, cfg); err != nil {
		return nil, err
	}

	if cfg.noRuntime {
		return tel, nil
	}

	if err := runtimemetrics.Start(tel.meterProvider); err != nil {
		return nil, errs.Wrap(err, "titen")
	}

	return tel, nil
}

// RuntimeHistograms returns a metric producer for two Go runtime latency histograms: go.schedule.duration (how
// long runnable goroutines waited for a CPU) and titen.go.gc.pause.duration (stop-the-world GC pauses).
//
// The runtime keeps these histograms itself, so they're exported through a producer rather than an instrument.
// Setup attaches one to its OTLP reader. Readers you add with WithMetricReader need their own, e.g.
// prometheus.New(prometheus.WithProducer(titen.RuntimeHistograms())).
func RuntimeHistograms() sdkmetric.Producer { return runtimemetrics.Histograms() }

// TracerProvider returns the SDK tracer provider (also installed as the OTel global).
func (t *Telemetry) TracerProvider() *sdktrace.TracerProvider { return t.tracerProvider }

// MeterProvider returns the SDK meter provider (also installed as the OTel global).
func (t *Telemetry) MeterProvider() *sdkmetric.MeterProvider { return t.meterProvider }

// Logger returns the base logger (also installed as zerolog's default context logger).
func (t *Telemetry) Logger() zerolog.Logger { return t.logger }

// Resource returns the OTel resource describing this service.
func (t *Telemetry) Resource() *resource.Resource { return t.resource }

// Environment returns deployment.environment.name.
func (t *Telemetry) Environment() string { return t.env }

// Dev reports whether the service runs in a local/dev environment.
func (t *Telemetry) Dev() bool { return IsDev(t.env) }

// Shutdown flushes and stops tracing and metrics (pending tail-sampled traces are decided first). It is bounded
// by the shutdown timeout (WithShutdownTimeout, default 5s) or ctx's deadline, whichever is sooner. Call it last,
// after servers, clients and pools are shut down, so their final spans and metrics are flushed. Pass a context
// that isn't already cancelled, e.g. context.WithoutCancel(ctx).
func (t *Telemetry) Shutdown(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	var errs []error
	for i := len(t.shutdown) - 1; i >= 0; i-- {
		if err := t.shutdown[i](ctx); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// setupMetrics builds the meter provider (OTLP reader when an endpoint is set, plus WithMetricReader readers)
// and installs it as the global.
func (t *Telemetry) setupMetrics(ctx context.Context, cfg config) error {
	opts := []sdkmetric.Option{sdkmetric.WithResource(t.resource), sdkmetric.WithView(otelx.RequestDurationViews()...)}
	for _, r := range cfg.metricReaders {
		opts = append(opts, sdkmetric.WithReader(r))
	}

	if !cfg.noExporters && otlpConfigured("METRICS") {
		exp, err := newMetricExporter(ctx)
		if err != nil {
			return errs.Wrap(err, "titen: otlp metric exporter")
		}

		readerOpts := []sdkmetric.PeriodicReaderOption{sdkmetric.WithInterval(metricInterval())}
		if !cfg.noRuntime {
			readerOpts = append(readerOpts, sdkmetric.WithProducer(runtimemetrics.Histograms()))
		}

		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp, readerOpts...)))
	}

	t.meterProvider = sdkmetric.NewMeterProvider(opts...)
	t.shutdown = append(t.shutdown, t.meterProvider.Shutdown)
	otel.SetMeterProvider(t.meterProvider)

	return nil
}

// setupTracing builds the tracer provider behind the configured sampler and installs it and the W3C
// propagators as globals.
func (t *Telemetry) setupTracing(ctx context.Context, cfg config) error {
	exporter, err := spanExporter(ctx, cfg)
	if err != nil {
		return errs.Wrap(err, "titen: span exporter")
	}

	t.tracerProvider = newTracerProvider(ctx, tracingInputs{
		resource: t.resource, exporter: exporter, sampling: cfg.sampling, meters: t.meterProvider,
	})
	t.shutdown = append(t.shutdown, t.tracerProvider.Shutdown)
	otel.SetTracerProvider(t.tracerProvider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))

	return nil
}

// setupLogging installs the base logger.
func setupLogging(cfg config) zerolog.Logger {
	return log.Setup(log.Config{
		Writer: cfg.logWriter,
		Level:  cfg.logLevel,
		Stack:  cfg.logStack,
		Pretty: cfg.logFormat == LogPretty,
		Fields: []log.Field{log.Str("service", cfg.serviceName)},
	})
}

// spanExporter picks the span exporter: WithSpanExporter, else OTLP when an endpoint is set, else stdout in
// dev mode, else none (with one warning).
func spanExporter(ctx context.Context, cfg config) (sdktrace.SpanExporter, error) {
	switch {
	case cfg.spanExporter != nil:
		return cfg.spanExporter, nil
	case cfg.noExporters:
		return nil, nil //nolint:nilnil // no exporter is a valid choice: spans are recorded but not exported
	case otlpConfigured("TRACES"):
		return newSpanExporter(ctx)
	case IsDev(cfg.environment):
		return stdouttrace.New(stdouttrace.WithPrettyPrint())
	default:
		log.Warn(ctx, "titen: no OTLP endpoint configured (OTEL_EXPORTER_OTLP_ENDPOINT); spans and metrics are not exported")
		return nil, nil //nolint:nilnil // see above
	}
}

// newResource describes the service: identity, environment, host, process and container, plus
// OTEL_RESOURCE_ATTRIBUTES. Detectors that fail (no container, say) are not fatal.
func newResource(ctx context.Context, cfg config) (*resource.Resource, error) {
	attrs := []resource.Option{
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithProcessRuntimeName(),
		resource.WithProcessRuntimeVersion(),
		resource.WithContainer(),
		resource.WithAttributes(semconv.DeploymentEnvironmentNameKey.String(cfg.environment)),
		resource.WithAttributes(cfg.resourceAttrs...),
	}

	if cfg.serviceName != "" {
		attrs = append(attrs, resource.WithAttributes(semconv.ServiceName(cfg.serviceName)))
	}

	if cfg.version != "" {
		attrs = append(attrs, resource.WithAttributes(semconv.ServiceVersion(cfg.version)))
	}

	if host, err := os.Hostname(); err == nil {
		attrs = append(attrs, resource.WithAttributes(semconv.ServiceInstanceID(host)))
	}

	res, err := resource.New(ctx, attrs...)
	if errors.Is(err, resource.ErrPartialResource) || errors.Is(err, resource.ErrSchemaURLConflict) {
		return res, nil
	}

	return res, err
}

// newTracerProvider wires the sampler and processors for the sampling mode. in.exporter may be nil (nothing
// exported).
func newTracerProvider(ctx context.Context, in tracingInputs) *sdktrace.TracerProvider {
	s := in.sampling
	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(in.resource)}

	var batch sdktrace.SpanProcessor
	if in.exporter != nil {
		batch = sdktrace.NewBatchSpanProcessor(in.exporter)
	}

	if s.Mode == SamplingTail {
		tp := tailsample.New(ctx, batch, s.tailConfig(), in.meters.Meter(ScopeName))
		activeTail.Store(tp)

		return sdktrace.NewTracerProvider(append(opts, sdktrace.WithSampler(tp.Sampler()), sdktrace.WithSpanProcessor(tp))...)
	}

	activeTail.Store(nil)

	sampler := sdktrace.AlwaysSample()
	if s.Mode == SamplingRatio {
		sampler = sdktrace.ParentBased(sdktrace.TraceIDRatioBased(s.Ratio))
	}

	opts = append(opts, sdktrace.WithSampler(sampler))
	if batch != nil {
		opts = append(opts, sdktrace.WithSpanProcessor(batch))
	}

	return sdktrace.NewTracerProvider(opts...)
}

// otlpConfigured reports whether an OTLP endpoint is set for the signal ("TRACES" or "METRICS").
func otlpConfigured(signal string) bool {
	return os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" || os.Getenv("OTEL_EXPORTER_OTLP_"+signal+"_ENDPOINT") != ""
}

// otlpProtocol follows the OTel spec: OTEL_EXPORTER_OTLP_{SIGNAL}_PROTOCOL, then OTEL_EXPORTER_OTLP_PROTOCOL,
// default http/protobuf.
func otlpProtocol(signal string) string {
	p := os.Getenv("OTEL_EXPORTER_OTLP_" + signal + "_PROTOCOL")
	if p == "" {
		p = os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL")
	}

	if strings.EqualFold(p, "grpc") {
		return "grpc"
	}

	return "http/protobuf"
}

// newSpanExporter builds the OTLP span exporter for the configured protocol.
func newSpanExporter(ctx context.Context) (sdktrace.SpanExporter, error) {
	if otlpProtocol("TRACES") == "grpc" {
		return otlptracegrpc.New(ctx)
	}

	return otlptracehttp.New(ctx)
}

// newMetricExporter builds the OTLP metric exporter for the configured protocol.
func newMetricExporter(ctx context.Context) (sdkmetric.Exporter, error) {
	if otlpProtocol("METRICS") == "grpc" {
		return otlpmetricgrpc.New(ctx)
	}

	return otlpmetrichttp.New(ctx)
}

// metricInterval honours OTEL_METRIC_EXPORT_INTERVAL (milliseconds); default 15s.
func metricInterval() time.Duration {
	d, err := time.ParseDuration(os.Getenv("OTEL_METRIC_EXPORT_INTERVAL") + "ms")
	if err != nil || d <= 0 {
		return defaultMetricInterval
	}

	return d
}
