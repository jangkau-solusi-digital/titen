package log

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"
)

var (
	// base is titen's base logger; an atomic pointer so Replace is safe while other goroutines log.
	base atomic.Pointer[zerolog.Logger]

	// globalsOnce guards zerolog's package globals: they are written once, so Setup and Replace never race with
	// goroutines that are logging.
	globalsOnce sync.Once

	// processStdout is stdout as the process started with it. The default logger writes there even when it is
	// built later, after a test (an Example, say) has swapped os.Stdout for a pipe it closes afterwards.
	processStdout = os.Stdout

	// defaultBase is the base logger until Setup or Replace installs one, built on first use.
	defaultBase = sync.OnceValue(func() *zerolog.Logger {
		l := newLogger(Config{Writer: processStdout})
		return &l
	})
)

var _ zerolog.Hook = traceHook{}

// traceHook adds trace_id and span_id when the event carries a context with a valid span.
type traceHook struct{}

// Setup builds the base logger, installs it as titen's base logger and as zerolog's default context logger,
// applies Config.Stack process-wide and returns the logger. titen.Setup calls it once at startup; call it
// directly only when not using titen.Setup.
func Setup(cfg Config) zerolog.Logger {
	l := New(cfg)
	base.Store(&l)
	noStacks.Store(cfg.Stack != nil && !*cfg.Stack)
	zerolog.DefaultContextLogger = &l // a zerolog global: only written here, at startup

	return l
}

// New builds a logger with titen's settings (trace-ID hook, base fields) without installing it.
func New(cfg Config) zerolog.Logger { return newLogger(cfg) }

// Replace installs l as titen's base logger and returns a function restoring the previous one (tests).
// Unlike Setup it doesn't touch zerolog globals, so it is safe while other goroutines log.
func Replace(l zerolog.Logger) (restore func()) {
	prev := base.Swap(&l)

	return func() { base.Store(prev) }
}

// Base returns the base logger.
func Base() zerolog.Logger { return *loadBase() }

// Ctx returns the logger stored in ctx, or the base logger. It is the escape hatch to raw zerolog when the
// helpers don't fit; chain .Ctx(ctx) on the event so it still gets trace_id and span_id:
//
//	log.Ctx(ctx).Info().Ctx(ctx).RawJSON("payload", b).Msg("webhook received")
func Ctx(ctx context.Context) *zerolog.Logger {
	if l := zerolog.Ctx(ctx); l != nil && l != zerolog.DefaultContextLogger && l.GetLevel() != zerolog.Disabled {
		return l
	}

	return loadBase()
}

// With returns a context whose logger carries the given fields on every later line. It replaces
// log.Ctx(ctx).With().Str(...).Logger().WithContext(ctx).
//
// When ctx carries a field bag (inside a request handled by http/server, or a titen.Run job), the fields are
// added to the bag too, so the request's or job's canonical line has them as well. Use Add for fields that
// belong on the canonical line only.
func With(ctx context.Context, fields ...Field) context.Context {
	c := Ctx(ctx).With()
	for _, f := range fields {
		c = f.appendCtx(c)
	}

	Add(ctx, fields...)

	l := c.Logger()

	return l.WithContext(ctx)
}

// Debug writes a debug line with msg and fields. trace_id and span_id come from ctx.
func Debug(ctx context.Context, msg string, fields ...Field) {
	write(ctx, zerolog.DebugLevel, msg, fields)
}

// Info writes an info line with msg and fields.
func Info(ctx context.Context, msg string, fields ...Field) {
	write(ctx, zerolog.InfoLevel, msg, fields)
}

// Warn writes a warn line with msg and fields.
func Warn(ctx context.Context, msg string, fields ...Field) {
	write(ctx, zerolog.WarnLevel, msg, fields)
}

// Error writes an error line with msg and fields. An error attached with the Err field also adds a stack
// field, unless stacks are turned off (Config.Stack).
func Error(ctx context.Context, msg string, fields ...Field) {
	write(ctx, zerolog.ErrorLevel, msg, fields)
}

// Level writes a line at the given level. From error level up it behaves like Error. Fatal and panic levels
// are written like errors: Level never exits or panics.
func Level(ctx context.Context, lvl zerolog.Level, msg string, fields ...Field) {
	write(ctx, lvl, msg, fields)
}

// Enabled reports whether a line at lvl would be written for ctx. Use it to skip building fields that cost
// something (formatting, redaction) when the line is filtered out anyway.
func Enabled(ctx context.Context, lvl zerolog.Level) bool {
	l := Ctx(ctx)

	return lvl >= l.GetLevel() && lvl >= zerolog.GlobalLevel()
}

// Event starts a line at lvl and hands back the zerolog event, for code that builds a long line step by step
// (middleware summary lines, adapters for other loggers). From error level up it behaves like Error: an error
// attached with Err adds a stack field. Finish it with Msg or Send. Prefer Info, Warn and friends elsewhere.
func Event(ctx context.Context, lvl zerolog.Level) *zerolog.Event {
	e := Ctx(ctx).WithLevel(lvl).Ctx(ctx)
	if lvl >= zerolog.ErrorLevel && lvl <= zerolog.PanicLevel {
		return withStack(e)
	}

	return e
}

// Summary starts a canonical summary line (one per request or job) at the given level. Unlike Event, it never adds
// a call-site stack: a summary is written by middleware, so its call site is the middleware, not your code. Pair it
// with AppendBag, which adds the origin stack of the first error in the bag that carries one (WithStack).
func Summary(ctx context.Context, lvl zerolog.Level) *zerolog.Event {
	return Ctx(ctx).WithLevel(lvl).Ctx(ctx)
}

// Fields appends fields to a zerolog event, for code that builds events itself (Summary, or Ctx(ctx)):
// log.Fields(log.Ctx(ctx).Info(), f1, f2).Msg("...").
func Fields(e *zerolog.Event, fields ...Field) *zerolog.Event {
	for _, f := range fields {
		e = f.AppendTo(e)
	}

	return e
}

// Slog returns a *slog.Logger that writes through the base zerolog logger, for libraries that log via slog.
func Slog() *slog.Logger { return slog.New(zerolog.NewSlogHandler(Base())) }

// Run implements zerolog.Hook.
func (traceHook) Run(e *zerolog.Event, _ zerolog.Level, _ string) {
	ctx := e.GetCtx()
	if ctx == nil {
		return
	}

	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		e.Str("trace_id", sc.TraceID().String()).Str("span_id", sc.SpanID().String())
	}
}

// write builds and sends one line. The fields slice never escapes, so a call with a few fields doesn't allocate
// for them.
func write(ctx context.Context, lvl zerolog.Level, msg string, fields []Field) {
	e := Event(ctx, lvl)
	if e == nil { // filtered out by level
		return
	}

	Fields(e, fields...).Msg(msg)
}

// newLogger builds a zerolog logger from cfg, filling in the defaults.
func newLogger(cfg Config) zerolog.Logger {
	globalsOnce.Do(setGlobals)

	lvl := zerolog.InfoLevel
	if cfg.Level != nil {
		lvl = *cfg.Level
	}

	c := zerolog.New(writer(cfg)).Level(lvl).With().Timestamp()
	for _, f := range cfg.Fields {
		c = f.appendCtx(c)
	}

	return c.Logger().Hook(traceHook{})
}

// setGlobals sets zerolog's package-level formatting once per process.
func setGlobals() {
	zerolog.TimeFieldFormat = time.RFC3339Nano
	zerolog.DurationFieldUnit = time.Millisecond
	zerolog.DurationFieldInteger = false
	zerolog.ErrorStackMarshaler = marshalStack
}

// writer returns the configured output, stdout by default, wrapped for console output when Pretty is set.
func writer(cfg Config) io.Writer {
	w := cfg.Writer
	if w == nil {
		w = os.Stdout
	}

	if cfg.Pretty {
		w = zerolog.ConsoleWriter{Out: w, TimeFormat: "15:04:05.000"}
	}

	return w
}

// loadBase returns the installed base logger, or the default one when none is installed yet.
func loadBase() *zerolog.Logger {
	if l := base.Load(); l != nil {
		return l
	}

	return defaultBase()
}
