package tailsample

import (
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var _ sdktrace.Sampler = sampler{}

// ShouldSample implements sdktrace.Sampler: record and sample every span, adding titen=k to the trace state
// of spans whose trace was marked with Keep.
func (s sampler) ShouldSample(params sdktrace.SamplingParameters) sdktrace.SamplingResult {
	ts := trace.SpanContextFromContext(params.ParentContext).TraceState()

	if ts.Get(traceStateKey) != traceStateKeep && s.p.isForced(params.TraceID) {
		if nts, err := ts.Insert(traceStateKey, traceStateKeep); err == nil {
			ts = nts
		}
	}

	return sdktrace.SamplingResult{Decision: sdktrace.RecordAndSample, Tracestate: ts}
}

// Description implements sdktrace.Sampler.
func (sampler) Description() string { return "TitenTailSampler" }
