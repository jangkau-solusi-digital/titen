// Testify, table-driven and sub-tests. TestStart swaps the global TracerProvider and TestKeepTrace the active tail
// sampler, so they are not parallel; the other tests use their own provider. An internal test: it reads packagePath and the span attributes directly.
package titen

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/tailsample"
)

func setupSpanTest(t *testing.T) (*tracetest.SpanRecorder, trace.Tracer) {
	t.Helper()

	rec := tracetest.NewSpanRecorder()

	return rec, sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)).Tracer("test")
}

func TestStart(t *testing.T) {
	t.Run("given a parent span when Start called then names the caller's package and code location", func(t *testing.T) {
		rec, _, _ := installGlobals(t)

		ctx, parent := Start(context.Background(), "parent")
		_, child := Start(ctx, "child", trace.WithAttributes(attribute.String("order.id", "o_1")))
		child.End()
		parent.End()

		spans := rec.Ended()
		attrs := attrMap(spans[0])
		assert.Len(t, spans, 2)
		assert.Equal(t, "child", spans[0].Name())
		assert.Equal(t, "github.com/jangkau-solusi-digital/titen", spans[0].InstrumentationScope().Name)
		assert.Equal(t, spans[1].SpanContext().SpanID(), spans[0].Parent().SpanID())
		assert.Equal(t, "github.com/jangkau-solusi-digital/titen.TestStart.func1", attrs["code.function.name"])
		assert.Contains(t, attrs["code.file.path"], "span_test.go")
		assert.NotZero(t, attrs["code.line.number"])
		assert.Equal(t, "o_1", attrs["order.id"])
	})

	t.Run("given two call sites in a loop when Start called then each keeps its own line", func(t *testing.T) {
		installGlobals(t)
		lines := map[any]bool{}

		for range 3 {
			_, a := Start(context.Background(), "a")
			_, b := Start(context.Background(), "b")
			a.End()
			b.End()

			la, _ := attrValue(a, "code.line.number")
			lb, _ := attrValue(b, "code.line.number")
			lines[la], lines[lb] = true, true
		}

		assert.Len(t, lines, 2)
	})

	t.Run("given caller options with spare capacity when Start called then never writes into them", func(t *testing.T) {
		installGlobals(t)
		opts := make([]trace.SpanStartOption, 1, 4)
		opts[0] = trace.WithAttributes(attribute.Bool("a", true))
		extended := opts[:2]
		extended[1] = trace.WithAttributes(attribute.Bool("untouched", true))

		_, span := Start(context.Background(), "x", opts...)
		span.End()

		assert.Equal(t, trace.WithAttributes(attribute.Bool("untouched", true)), extended[1])
	})
}

func TestFail(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name          string
		args          args
		wantErr       assert.ErrorAssertionFunc
		wantStatus    codes.Code
		wantEvents    int
		wantErrorType any
	}{
		{
			name:    "given nil when Fail called then leaves the span alone and returns nil",
			wantErr: assert.NoError,
		},
		{
			name:       "given a plain error when Fail called then records it and marks the span failed",
			args:       args{err: assert.AnError},
			wantErr:    assert.Error,
			wantStatus: codes.Error,
			wantEvents: 1,
		},
		{
			name:          "given a server-side code when Fail called then records it, marks the span failed and sets error.type",
			args:          args{err: errs.New(errs.Unavailable, "psp down")},
			wantErr:       assert.Error,
			wantStatus:    codes.Error,
			wantEvents:    1,
			wantErrorType: "UNAVAILABLE",
		},
		{
			name:          "given a caller-side code when Fail called then only sets error.type",
			args:          args{err: errs.Wrap(errs.Define(errs.NotFound, "order not found"), "load order")},
			wantErr:       assert.Error,
			wantErrorType: "NOT_FOUND",
		},
		{
			name:          "given a custom code when Fail called then sets error.type to its name",
			args:          args{err: errs.New(errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition), "sold out")},
			wantErr:       assert.Error,
			wantErrorType: "ORDER_SOLD_OUT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec, tracer := setupSpanTest(t)
			_, span := tracer.Start(context.Background(), "charge")

			err := Fail(span, tt.args.err)
			span.End()

			tt.wantErr(t, err)
			assert.Equal(t, tt.args.err, err)
			got := rec.Ended()[0]
			assert.Equal(t, tt.wantStatus, got.Status().Code)
			assert.Len(t, got.Events(), tt.wantEvents)
			assert.Equal(t, tt.wantErrorType, attrMap(got)["error.type"])
		})
	}
}

func TestPackagePath(t *testing.T) {
	t.Parallel()

	type args struct {
		fn string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a method when parsed then returns its package", args: args{fn: "github.com/acme/orders/repo.(*Repo).Get"}, want: "github.com/acme/orders/repo"},
		{name: "given a closure when parsed then returns its package", args: args{fn: "github.com/acme/orders/repo.Get.func1"}, want: "github.com/acme/orders/repo"},
		{name: "given a dotted module path when parsed then keeps the dot", args: args{fn: "github.com/acme/orders.v2/repo.Load"}, want: "github.com/acme/orders.v2/repo"},
		{name: "given package main when parsed then returns main", args: args{fn: "main.main"}, want: "main"},
		{name: "given a generic function when parsed then returns its package", args: args{fn: "github.com/acme/svc.handler[...]"}, want: "github.com/acme/svc"},
		{name: "given an unknown function when parsed then falls back to titen's scope", want: ScopeName},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, packagePath(tt.args.fn))
		})
	}
}

func TestKeepTrace(t *testing.T) {
	t.Run("given no active tail sampler when KeepTrace is called then the trace is not kept", func(t *testing.T) {
		_, tracer := setupSpanTest(t)
		ctx, span := tracer.Start(context.Background(), "root")
		t.Cleanup(func() { span.End() })

		KeepTrace(ctx)

		assert.False(t, TraceKept(ctx))
	})

	t.Run("given an active tail sampler when KeepTrace is called then the trace is kept", func(t *testing.T) {
		p := tailsample.New(context.Background(), nil, SamplingConfig{}.withDefaults().tailConfig(),
			sdkmetric.NewMeterProvider().Meter("test"))
		activeTail.Store(p)
		tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(p.Sampler()), sdktrace.WithSpanProcessor(p))
		t.Cleanup(func() {
			activeTail.Store(nil)
			_ = tp.Shutdown(context.Background())
		})
		ctx, span := tp.Tracer("test").Start(context.Background(), "root")
		t.Cleanup(func() { span.End() })

		KeepTrace(ctx)

		assert.True(t, TraceKept(ctx))
	})
}

func BenchmarkStart(b *testing.B) {
	tp := sdktrace.NewTracerProvider()
	ctx := context.Background()

	b.Run("otel", func(b *testing.B) {
		tr := tp.Tracer(ScopeName)
		b.ReportAllocs()
		for b.Loop() {
			_, span := tr.Start(ctx, "op")
			span.End()
		}
	})

	b.Run("otel+code-attrs", func(b *testing.B) {
		tr := tp.Tracer(ScopeName)
		code := trace.WithAttributes(attribute.String("code.function.name", "pkg.Fn"),
			attribute.String("code.file.path", "/src/pkg/fn.go"), attribute.Int("code.line.number", 42))
		b.ReportAllocs()
		for b.Loop() {
			_, span := tr.Start(ctx, "op", code)
			span.End()
		}
	})

	b.Run("titen", func(b *testing.B) {
		globalsForBench(b, tp)
		b.ReportAllocs()
		for b.Loop() {
			_, span := Start(ctx, "op")
			span.End()
		}
	})
}

func attrMap(s sdktrace.ReadOnlySpan) map[string]any {
	out := map[string]any{}
	for _, kv := range s.Attributes() {
		out[string(kv.Key)] = kv.Value.AsInterface()
	}

	return out
}

func attrValue(span trace.Span, key string) (any, bool) {
	ro, ok := span.(sdktrace.ReadOnlySpan)
	if !ok {
		return nil, false
	}

	v, found := attrMap(ro)[key]

	return v, found
}
