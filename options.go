package titen

import (
	"io"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/log"
)

// RunAttrs adds span attributes. They are not added to metrics, so high-cardinality values (IDs) are fine.
func RunAttrs(attrs ...attribute.KeyValue) RunOption {
	return func(c *runConfig) { c.attrs = append(c.attrs, attrs...) }
}

// RunKind sets the span kind (default internal; consumers use trace.SpanKindConsumer).
func RunKind(k trace.SpanKind) RunOption { return func(c *runConfig) { c.kind = k } }

// RunLinks links the span to other spans, e.g. the producer of a message.
func RunLinks(links ...trace.Link) RunOption {
	return func(c *runConfig) { c.links = append(c.links, links...) }
}

// RunLogFields adds fields to the run's log lines.
func RunLogFields(fields ...log.Field) RunOption {
	return func(c *runConfig) { c.logFields = append(c.logFields, fields...) }
}

// RunQuiet logs only failures (useful for many small tasks, e.g. errgroup members).
func RunQuiet() RunOption { return func(c *runConfig) { c.quiet = true } }

// WithEnvironment sets deployment.environment.name. Default: env TITEN_ENV, else "production".
// "local", "dev" and "development" switch on dev mode (pretty logs, stdout traces).
func WithEnvironment(env string) Option { return func(c *config) { c.environment = env } }

// WithLogFormat picks JSON or pretty console log lines. Default: env TITEN_LOG_FORMAT, else pretty in dev mode and
// JSON everywhere else. Set JSON in dev mode when a log shipper reads the output.
func WithLogFormat(f LogFormat) Option { return func(c *config) { c.logFormat = f } }

// WithLogLevel sets the minimum log level. Default: env TITEN_LOG_LEVEL or LOG_LEVEL, else info.
func WithLogLevel(l zerolog.Level) Option { return func(c *config) { c.logLevel = &l } }

// WithLogStack turns the stack field on error log lines on or off. Default: env TITEN_LOG_STACK, else on.
func WithLogStack(on bool) Option { return func(c *config) { c.logStack = &on } }

// WithLogWriter sends logs somewhere other than stdout.
func WithLogWriter(w io.Writer) Option { return func(c *config) { c.logWriter = w } }

// WithMetricReader adds a metric reader, e.g. a Prometheus exporter for the admin server.
func WithMetricReader(r sdkmetric.Reader) Option {
	return func(c *config) { c.metricReaders = append(c.metricReaders, r) }
}

// WithResourceAttributes adds resource attributes on top of OTEL_RESOURCE_ATTRIBUTES.
func WithResourceAttributes(attrs ...attribute.KeyValue) Option {
	return func(c *config) { c.resourceAttrs = append(c.resourceAttrs, attrs...) }
}

// WithSampling overrides the sampling configuration (unset fields keep their defaults).
func WithSampling(s SamplingConfig) Option { return func(c *config) { c.sampling = s } }

// WithServiceName sets service.name. Default: OTEL_SERVICE_NAME, else the binary name.
func WithServiceName(name string) Option { return func(c *config) { c.serviceName = name } }

// WithShutdownTimeout bounds Telemetry.Shutdown (flushing spans and metrics). Default: env TITEN_SHUTDOWN_TIMEOUT,
// else 5s. A deadline on the context passed to Shutdown wins when it is sooner.
func WithShutdownTimeout(d time.Duration) Option { return func(c *config) { c.shutdown = d } }

// WithSpanExporter replaces the OTLP span exporter (tests, custom backends).
func WithSpanExporter(e sdktrace.SpanExporter) Option { return func(c *config) { c.spanExporter = e } }

// WithVersion sets service.version.
func WithVersion(v string) Option { return func(c *config) { c.version = v } }

// WithoutExporters disables OTLP and stdout exporters even when endpoints are configured (tests).
func WithoutExporters() Option { return func(c *config) { c.noExporters = true } }

// WithoutRuntimeMetrics disables Go runtime metrics.
func WithoutRuntimeMetrics() Option { return func(c *config) { c.noRuntime = true } }
