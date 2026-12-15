package titenriver

import (
	"context"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// ScopeName is the instrumentation scope of the insert spans this package starts. Job spans come from titen.Run
// and use the core scope.
const ScopeName = "github.com/jangkau-solusi-digital/titen/queue/river"

// Defaults applied by Config.
const (
	// DefaultFetchCooldown replaces River's 100ms cooldown, which caps a client at about MaxWorkers / 100ms jobs
	// per second (1k/s with 100 workers).
	DefaultFetchCooldown = 5 * time.Millisecond

	// DefaultFetchPollInterval replaces River's 1s fallback poll, so a job whose notification was missed (or a
	// driver without LISTEN) waits 100ms instead of a second.
	DefaultFetchPollInterval = 100 * time.Millisecond
)

// Bounds on fields copied with WithLogFields, so a job's metadata stays small.
const (
	MaxLogFields     = 16
	MaxLogFieldBytes = 256
)

// Span and log vocabulary.
const (
	// metadataKey is the job metadata object holding titen's own fields; trace context sits at the top level
	// (traceparent, tracestate), the same place otelriver reads it from.
	metadataKey = "titen"

	jobSpanPrefix    = "river.job "
	insertSpanPrefix = "river.insert"
	messagingSystem  = "river"
)

// Outcomes recorded on titen.river.insert.jobs.
const (
	outcomeSuccess = "success"
	outcomeError   = "error"
)

var (
	_ rivertype.JobInsertMiddleware = (*middleware)(nil)
	_ rivertype.WorkerMiddleware    = (*middleware)(nil)
)

// Option configures Plugins and Config.
type Option func(*config)

// LogFieldsFunc returns string fields to copy from the inserting context into the job. Return nil for none.
type LogFieldsFunc func(ctx context.Context) map[string]string

// config is the resolved configuration.
type config struct {
	logFields    LogFieldsFunc
	riverMetrics bool
	parentSpan   bool
}

// middleware is titen's River middleware: it writes the request ID, trace context and log fields into the
// metadata of every inserted job, and runs every attempt of a job as a titen.Run that restores them.
type middleware struct {
	river.MiddlewareDefaults

	cfg config
}

// titenMeta is the "titen" object in job metadata.
type titenMeta struct {
	// Log holds the fields from WithLogFields.
	Log map[string]string `json:"log,omitempty"`

	// RequestID is titen.RequestID of the inserting context.
	RequestID string `json:"request_id,omitempty"`
}
