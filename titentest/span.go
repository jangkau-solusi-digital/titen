package titentest

import (
	"fmt"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// SpanAssert asserts on one span. Methods return the receiver for chaining.
type SpanAssert struct {
	tb testing.TB
	s  sdktrace.ReadOnlySpan
}

// Spans returns every ended span so far.
func (t *T) Spans() []sdktrace.ReadOnlySpan { return t.rec.Ended() }

// SpansNamed returns the ended spans with the given name.
func (t *T) SpansNamed(name string) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan

	for _, s := range t.rec.Ended() {
		if s.Name() == name {
			out = append(out, s)
		}
	}

	return out
}

// Span returns assertions on the first ended span with the given name, failing the test if there is none.
func (t *T) Span(name string) *SpanAssert {
	t.tb.Helper()

	spans := t.SpansNamed(name)
	if len(spans) == 0 {
		t.tb.Fatalf("titentest: no span named %q; ended spans: %v", name, t.spanNames())
	}

	return &SpanAssert{tb: t.tb, s: spans[0]}
}

// NoSpan fails the test if a span with the given name ended.
func (t *T) NoSpan(name string) {
	t.tb.Helper()

	if n := len(t.SpansNamed(name)); n > 0 {
		t.tb.Errorf("titentest: expected no span named %q, got %d", name, n)
	}
}

// spanNames lists the names of the ended spans, for failure messages.
func (t *T) spanNames() []string {
	var names []string
	for _, s := range t.rec.Ended() {
		names = append(names, s.Name())
	}

	return names
}

// Raw returns the underlying span.
func (a *SpanAssert) Raw() sdktrace.ReadOnlySpan { return a.s }

// HasAttr checks that the span has attribute key with a value equal to want (compared by its string form).
func (a *SpanAssert) HasAttr(key string, want any) *SpanAssert {
	a.tb.Helper()

	v, ok := a.attr(key)
	if !ok {
		a.tb.Errorf("titentest: span %q has no attribute %q (has %v)", a.s.Name(), key, a.s.Attributes())
		return a
	}

	if got := fmt.Sprint(v.AsInterface()); got != fmt.Sprint(want) {
		a.tb.Errorf("titentest: span %q attribute %q = %q, want %q", a.s.Name(), key, got, fmt.Sprint(want))
	}

	return a
}

// LacksAttr checks that the span has no attribute key (e.g. no db.query.text, no PII).
func (a *SpanAssert) LacksAttr(key string) *SpanAssert {
	a.tb.Helper()

	if v, ok := a.attr(key); ok {
		a.tb.Errorf("titentest: span %q unexpectedly has attribute %q = %v", a.s.Name(), key, v.AsInterface())
	}

	return a
}

// IsError checks whether the span status is Error.
func (a *SpanAssert) IsError(want bool) *SpanAssert {
	a.tb.Helper()

	if got := a.s.Status().Code == codes.Error; got != want {
		a.tb.Errorf("titentest: span %q error = %v, want %v (status %v)", a.s.Name(), got, want, a.s.Status())
	}

	return a
}

// HasEvent checks that the span recorded an event with the given name (e.g. "exception").
func (a *SpanAssert) HasEvent(name string) *SpanAssert {
	a.tb.Helper()

	for _, e := range a.s.Events() {
		if e.Name == name {
			return a
		}
	}

	a.tb.Errorf("titentest: span %q has no event %q", a.s.Name(), name)

	return a
}

// HasKind checks the span kind.
func (a *SpanAssert) HasKind(k trace.SpanKind) *SpanAssert {
	a.tb.Helper()

	if a.s.SpanKind() != k {
		a.tb.Errorf("titentest: span %q kind = %v, want %v", a.s.Name(), a.s.SpanKind(), k)
	}

	return a
}

// ChildOf checks that the span's parent is the given span.
func (a *SpanAssert) ChildOf(parent *SpanAssert) *SpanAssert {
	a.tb.Helper()

	if a.s.Parent().SpanID() != parent.s.SpanContext().SpanID() {
		a.tb.Errorf("titentest: span %q is not a child of %q", a.s.Name(), parent.s.Name())
	}

	return a
}

// attr looks up one attribute of the span.
func (a *SpanAssert) attr(key string) (attribute.Value, bool) {
	for _, kv := range a.s.Attributes() {
		if string(kv.Key) == key {
			return kv.Value, true
		}
	}

	return attribute.Value{}, false
}
