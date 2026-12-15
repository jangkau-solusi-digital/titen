package titen

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// KeepHeader is set on HTTP responses whose trace was kept, so a titen client keeps the caller's trace too.
const KeepHeader = "Titen-Trace-Keep"

// callSites caches what Start learns about each call site (its scope and code attributes), keyed by the
// caller's program counter, so the stack is only symbolized the first time a call site runs.
var callSites sync.Map // map[uintptr]*callSite

// callSite is the instrumentation scope and code location of one Start call.
type callSite struct {
	tracer atomic.Pointer[siteTracer] // the tracer for the current global provider
	code   trace.SpanStartOption      // code.function.name, code.file.path, code.line.number
	scope  string
}

// siteTracer is a tracer and the provider it came from, so a provider swap (titentest) gets a fresh tracer.
type siteTracer struct {
	provider trace.TracerProvider
	tracer   trace.Tracer
}

// Start starts a span named name as a child of the span in ctx, and returns a context carrying it. The tracer's
// instrumentation scope is the calling package (github.com/acme/orders/repo, ...), found automatically, so there
// is no tracer to declare per package. The span also gets code.function.name, code.file.path and
// code.line.number, pointing at the call.
//
// End the span with span.End, and record errors where you return them with Fail:
//
//	func (s *Service) Checkout(ctx context.Context, id string) error {
//		ctx, span := titen.Start(ctx, "Checkout")
//		defer span.End()
//
//		if err := s.repo.Reserve(ctx, id); err != nil {
//			return titen.Fail(span, err)
//		}
//		...
//	}
//
// Each call site is symbolized once and cached. On top of a plain OTel span (about 0.35 µs), finding the call site
// costs about 0.15 µs and one allocation, and the three code attributes about 0.2 µs and three allocations
// (go test -bench Start .).
func Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	site := callerSite()

	if len(opts) == 0 {
		opts = []trace.SpanStartOption{site.code}
	} else {
		// Full slice expression: append copies instead of writing into the caller's backing array.
		opts = append(opts[:len(opts):len(opts)], site.code)
	}

	return site.tracerFor(otel.GetTracerProvider()).Start(ctx, name, opts...) //nolint:spancheck // the caller ends it
}

// Fail records err on span and returns it, so it fits on the return line:
//
//	if err := s.psp.Charge(ctx, order); err != nil {
//		return titen.Fail(span, errs.Wrap(err, "charge"))
//	}
//
// A server-side failure (a plain error, or an errs code such as Internal or Unavailable, see
// errs.Code.IsServerError) is recorded as an exception event and marks the span failed, so the tail sampler keeps
// the trace. A caller-side errs code (NotFound, InvalidArgument, a business rule's FailedPrecondition) only sets
// error.type: the request was handled correctly, and keeping every 404's trace would crowd out the real failures.
// error.type is the code's name ("NOT_FOUND", "ORDER_SOLD_OUT") whenever err carries one.
//
// A nil err leaves the span alone and returns nil, so return titen.Fail(span, err) is safe at the end of a
// function too. Fail doesn't end the span: defer span.End() does.
func Fail(span trace.Span, err error) error {
	if err == nil {
		return nil
	}

	if errs.CodeOf(err).IsServerError() {
		recordSpanError(span, err)
	} else if name := errs.NameOf(err); name != "" {
		span.SetAttributes(semconv.ErrorTypeKey.String(name))
	}

	return err
}

// KeepTrace marks the trace in ctx to be kept by the tail sampler, whatever its outcome.
// Spans started after the call carry the keep flag downstream (trace state titen=k).
// It is a no-op when tail sampling is not active or ctx carries no span.
func KeepTrace(ctx context.Context) {
	if p := activeTail.Load(); p != nil {
		p.Keep(ctx)
	}
}

// TraceKept reports whether the trace in ctx is already marked to be kept (by KeepTrace, an upstream service,
// or a recorded error). Servers use it to set KeepHeader on responses. It is false when tail sampling is not
// active or ctx carries no span.
func TraceKept(ctx context.Context) bool {
	p := activeTail.Load()

	return p != nil && p.Kept(ctx)
}

// tracerFor returns the call site's tracer from tp, reusing it while tp stays the global provider.
func (c *callSite) tracerFor(tp trace.TracerProvider) trace.Tracer {
	if st := c.tracer.Load(); st != nil && st.provider == tp {
		return st.tracer
	}

	st := &siteTracer{provider: tp, tracer: tp.Tracer(c.scope)}
	c.tracer.Store(st)

	return st.tracer
}

// callerSite returns the call site of the function calling Start, symbolizing it on first use.
func callerSite() *callSite {
	var pcs [1]uintptr
	if runtime.Callers(3, pcs[:]) == 0 { // skip runtime.Callers, callerSite and Start
		return &callSite{scope: ScopeName, code: trace.WithAttributes()}
	}

	if site, ok := callSites.Load(pcs[0]); ok {
		return site.(*callSite) // only *callSite is stored
	}

	frame, _ := runtime.CallersFrames(pcs[:]).Next()
	site := &callSite{
		scope: packagePath(frame.Function),
		code: trace.WithAttributes(
			semconv.CodeFunctionName(frame.Function),
			semconv.CodeFilePath(frame.File),
			semconv.CodeLineNumber(frame.Line),
		),
	}

	actual, _ := callSites.LoadOrStore(pcs[0], site)

	return actual.(*callSite) // only *callSite is stored
}

// packagePath returns the import path of a function's package: "github.com/acme/orders/repo.(*Repo).Get" gives
// "github.com/acme/orders/repo". Unknown functions fall back to titen's own scope.
func packagePath(fn string) string {
	if fn == "" {
		return ScopeName
	}

	slash := strings.LastIndexByte(fn, '/')
	if dot := strings.IndexByte(fn[slash+1:], '.'); dot >= 0 {
		return fn[:slash+1+dot]
	}

	return fn
}
