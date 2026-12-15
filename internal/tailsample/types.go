package tailsample

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Trace-state key and value that mark a trace as "keep" for every titen service it reaches.
const (
	traceStateKey  = "titen"
	traceStateKeep = "k"
)

// Config tunes a Processor. Every field must be set: the root package resolves the defaults and the environment.
type Config struct {
	// Ratio of traces kept at random, consistent across services for the same trace ID, in [0, 1].
	Ratio float64

	// SlowThreshold keeps any trace whose local root lasted at least this long.
	SlowThreshold time.Duration

	// MaxSpansPerTrace bounds the buffer of one trace; beyond it the trace is decided early.
	MaxSpansPerTrace int

	// MaxTraces bounds how many undecided traces are buffered; beyond it new traces are decided by ratio at once.
	MaxTraces int

	// DecisionTTL is how long a decision is remembered for spans that end after their local root.
	DecisionTTL time.Duration
}

// Processor buffers spans per trace and forwards a trace's spans to next when it is kept.
type Processor struct {
	next        sdktrace.SpanProcessor // receives kept spans; nil drops everything (no exporter)
	decisions   metric.Int64Counter
	ctx         context.Context // detached from Setup's cancellation: OnEnd and the sweeper have no context of their own
	stop        chan struct{}
	done        chan struct{}
	now         func() time.Time
	shards      [shardCount]shard
	cfg         Config
	bound       uint64
	maxPerShard int
	stopOnce    sync.Once
}

// sampler records and samples every span; the keep/drop decision happens in Processor.
// It adds titen=k to the trace state of new spans whose trace is marked as kept, so the flag propagates.
type sampler struct{ p *Processor }
