package titen

import (
	"io"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/log"
)

// ScopeName is the instrumentation scope used by titen's own spans and metrics.
const ScopeName = otelx.CoreScope

const (
	// SamplingTail records every span and decides when the local root span ends: keep errors, slow work,
	// a consistent random share, and traces another service asked to keep. Needs no collector.
	SamplingTail SamplingMode = "tail"

	// SamplingRatio is classic head sampling: parent-based, trace-ID ratio. Lowest overhead.
	SamplingRatio SamplingMode = "ratio"

	// SamplingCollector exports every span, for when an OTel Collector or Alloy does tail sampling.
	SamplingCollector SamplingMode = "collector"
)

const (
	// LogJSON writes one JSON object per line: what log shippers (Alloy, Fluent Bit, Vector) parse.
	LogJSON LogFormat = "json"

	// LogPretty writes colored, human-readable console lines, for a terminal.
	LogPretty LogFormat = "pretty"
)

// LogFormat selects how log lines are written.
type LogFormat string

// SamplingMode selects how traces are sampled.
type SamplingMode string

// SamplingConfig configures trace sampling. Zero values take the defaults documented on each field.
type SamplingConfig struct {
	// Mode picks the sampler. Default SamplingTail (env TITEN_SAMPLING).
	Mode SamplingMode

	// Ratio of traces kept at random, consistent across services for the same trace ID. Default 0.1
	// (env TITEN_SAMPLING_RATIO).
	Ratio float64

	// SlowThreshold keeps any trace whose local root lasted at least this long. Default 1s
	// (env TITEN_SLOW_THRESHOLD).
	SlowThreshold time.Duration

	// MaxSpansPerTrace bounds the buffer of one trace; beyond it the trace is decided early. Default 1000.
	MaxSpansPerTrace int

	// MaxTraces bounds how many undecided traces are buffered; beyond it new traces fall back to ratio
	// sampling. Default 10000.
	MaxTraces int

	// DecisionTTL is how long a decision is remembered for spans that end after their local root. Default 10s.
	DecisionTTL time.Duration
}

// Option configures Setup.
type Option func(*config)

// RunOption configures Run.
type RunOption func(*runConfig)

// runConfig is the resolved Run configuration.
type runConfig struct {
	attrs     []attribute.KeyValue
	links     []trace.Link
	logFields []log.Field
	kind      trace.SpanKind
	quiet     bool
}

// config is the resolved Setup configuration.
type config struct {
	spanExporter  sdktrace.SpanExporter
	logWriter     io.Writer
	logLevel      *zerolog.Level
	logStack      *bool
	logFormat     LogFormat
	serviceName   string
	version       string
	environment   string
	metricReaders []sdkmetric.Reader
	resourceAttrs []attribute.KeyValue
	sampling      SamplingConfig
	shutdown      time.Duration
	noRuntime     bool
	noExporters   bool
}
