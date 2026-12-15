package titen

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/log"
)

// Outcomes recorded on titen.run.duration and the summary log line.
const (
	outcomeSuccess = "success"
	outcomeError   = "error"
)

// maxPanicFrames bounds the program counters kept for a panic's log stack.
const maxPanicFrames = 64

var runDuration = otelx.Float64Histogram(ScopeName, "titen.run.duration",
	metric.WithDescription("Duration of units of work run with titen.Run."),
	metric.WithUnit("s"),
	metric.WithExplicitBucketBoundaries(otelx.DurationBuckets()...))

// PanicError is returned by Run when the function panicked.
type PanicError struct {
	// Value is what was passed to panic.
	Value any

	// Stack is the goroutine stack at the panic, as printed by runtime/debug.Stack.
	Stack []byte

	// pcs are the same frames as program counters, for the compact stack on log lines.
	pcs []uintptr
}

// run is one execution of Run: what the deferred finish needs to report it.
type run struct {
	start   time.Time
	span    trace.Span
	name    string
	cfg     runConfig
	ownsBag bool
}

// Run executes fn as a named, observed unit of work: a span (a local root when ctx has no span), panic recovery,
// a titen.run.duration{titen.run.name, titen.run.outcome} measurement and one summary log line.
//
// When ctx has no field bag yet, Run creates one and its summary line is the canonical line: it carries every
// field added with log.Add (or log.With) during fn. Nested Runs share the outer bag, so their fields bubble up.
// A panic in fn is recovered and returned as *PanicError, with the stack recorded on the span and the log line.
func Run(ctx context.Context, name string, fn func(context.Context) error, opts ...RunOption) (err error) {
	ctx, r := startRun(ctx, name, opts)

	defer func() {
		if v := recover(); v != nil {
			err = newPanicError(v)
		}

		r.finish(ctx, err)
	}()

	return fn(ctx)
}

// startRun applies opts, starts the span and gives ctx a field bag unless an outer request or Run has one.
func startRun(ctx context.Context, name string, opts []RunOption) (context.Context, *run) {
	cfg := runConfig{kind: trace.SpanKindInternal}
	for _, o := range opts {
		o(&cfg)
	}

	ctx, span := otel.GetTracerProvider().Tracer(ScopeName).Start(ctx, name,
		trace.WithSpanKind(cfg.kind), trace.WithAttributes(cfg.attrs...), trace.WithLinks(cfg.links...))

	ownsBag := !log.HasBag(ctx)
	if ownsBag {
		ctx = log.NewBag(ctx)
	}

	return ctx, &run{start: time.Now(), span: span, name: name, cfg: cfg, ownsBag: ownsBag}
}

// newPanicError captures the panicking goroutine's stack. It must be called from the deferred function that
// recovered, while the panicking frames are still on the stack.
func newPanicError(v any) *PanicError {
	pcs := make([]uintptr, maxPanicFrames)
	n := runtime.Callers(3, pcs) // skip runtime.Callers, newPanicError and the deferred function

	return &PanicError{Value: v, Stack: debug.Stack(), pcs: pcs[:n]}
}

// Error implements error.
func (e *PanicError) Error() string { return fmt.Sprintf("panic: %v", e.Value) }

// StackTrace returns the program counters of the panicking goroutine, so log lines show where the panic
// happened rather than where it was recovered.
func (e *PanicError) StackTrace() []uintptr { return e.pcs }

// finish records the outcome on the span, the duration metric and the summary log line, then ends the span.
func (r *run) finish(ctx context.Context, err error) {
	elapsed := time.Since(r.start)

	outcome := outcomeSuccess
	if err != nil {
		outcome = outcomeError
		recordSpanError(r.span, err)
	}

	runDuration.Get().Record(ctx, elapsed.Seconds(), metric.WithAttributes(
		attribute.String("titen.run.name", r.name), attribute.String("titen.run.outcome", outcome)))

	r.log(ctx, err, outcome, elapsed)
	r.span.End()
}

// log writes the summary line: info for an owned bag, debug when nested or quiet, error on failure.
func (r *run) log(ctx context.Context, err error, outcome string, elapsed time.Duration) {
	e := log.Event(ctx, r.level(err)).Str("run", r.name).Str("outcome", outcome).Dur("duration_ms", elapsed)
	e = log.Fields(e, r.cfg.logFields...)

	if r.ownsBag {
		e = log.AppendBag(ctx, e)
	}

	if err != nil {
		e = e.Err(err)
	}

	e.Msg("run finished")
}

// level picks the summary line's level.
func (r *run) level(err error) zerolog.Level {
	switch {
	case err != nil:
		return zerolog.ErrorLevel
	case r.cfg.quiet || !r.ownsBag:
		return zerolog.DebugLevel
	default:
		return zerolog.InfoLevel
	}
}

// recordSpanError marks the span failed; a panic also records its full stack as exception.stacktrace.
func recordSpanError(span trace.Span, err error) {
	if pe, ok := err.(*PanicError); ok { //nolint:errorlint // only Run's own, unwrapped panic error
		span.RecordError(pe, trace.WithAttributes(semconv.ExceptionStacktrace(string(pe.Stack))))
	} else {
		span.RecordError(err)
	}

	if name := errs.NameOf(err); name != "" {
		span.SetAttributes(semconv.ErrorTypeKey.String(name))
	}

	span.SetStatus(codes.Error, err.Error())
}
