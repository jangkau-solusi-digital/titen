package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

const tracesGroup = "Traces (Tempo)"

// checkTraces asserts what the tail sampler kept in Tempo, and what those traces contain. It returns the trace ID
// of the panicking request, for the log checks.
func checkTraces(ctx context.Context, b backends, r *report, t *traffic) (boomTraceID string) {
	errIDs := findTraces(ctx, b, `{resource.service.name="orders-example" && status=error}`)
	r.check(tracesGroup, "error traces are kept", len(errIDs) > 0, "%d traces with status=error", len(errIDs))

	_, slow := traceOf(ctx, b, t.slowID)
	r.check(tracesGroup, "a request slower than 1s is kept", len(slow) > 0, "request %s: %d spans", t.slowID, len(slow))

	boomTraceID, boom := traceOf(ctx, b, t.boomID)
	checkPanicTrace(r, boom)

	_, broken := traceOf(ctx, b, t.brokenID)
	checkHTTPRetryTrace(r, broken)

	_, flaky := traceOf(ctx, b, t.flakyID)
	checkGRPCRetryTrace(r, flaky)

	checkSpanRedaction(r, broken, t.secretMarker)

	return boomTraceID
}

// checkPanicTrace asserts that a panicking request's server span is an error with an exception event.
func checkPanicTrace(r *report, spans []span) {
	server, ok := firstSpan(spans, func(s span) bool { return s.kind == "SPAN_KIND_SERVER" })
	r.check(tracesGroup, "a panic: server span is Error with an exception event",
		ok && server.error && slices.Contains(server.events, "exception"), "span %q events %v", server.name, server.events)
}

// checkHTTPRetryTrace asserts that a retried HTTP call has one client span per attempt, and the downstream's
// server spans in the same trace.
func checkHTTPRetryTrace(r *report, spans []span) {
	clients := filter(spans, func(s span) bool { return s.kind == "SPAN_KIND_CLIENT" && strings.HasPrefix(s.name, "GET") })
	resent := slices.ContainsFunc(clients, func(s span) bool { return s.attrs["http.request.resend_count"] != "" })
	r.check(tracesGroup, "failed downstream call: one client span per attempt", len(clients) >= 2 && resent,
		"%d client attempts, resend_count set: %v", len(clients), resent)

	_, downstream := firstSpan(spans, func(s span) bool { return s.name == "GET /pricing/:sku" })
	r.check(tracesGroup, "downstream server spans are in the same trace", downstream, "GET /pricing/:sku present: %v", downstream)
}

// checkGRPCRetryTrace asserts that a retried gRPC call has one client span per attempt, and the server spans in
// the same trace.
func checkGRPCRetryTrace(r *report, spans []span) {
	const method = "stock.v1.Stock/Check"

	clients := filter(spans, func(s span) bool { return s.kind == "SPAN_KIND_CLIENT" && s.name == method })
	resent := slices.ContainsFunc(clients, func(s span) bool { return s.attrs["titen.grpc.client.resend_count"] != "" })
	_, server := firstSpan(spans, func(s span) bool { return s.kind == "SPAN_KIND_SERVER" && s.name == method })
	r.check(tracesGroup, "grpc: retried call has one client span per attempt and server spans in the same trace",
		len(clients) >= 2 && resent && server,
		"%d client attempts, resend_count set: %v, server span: %v", len(clients), resent, server)
}

// checkSpanRedaction asserts that the secret sent in a query string shows up on no span attribute.
func checkSpanRedaction(r *report, spans []span, secret string) {
	leaked := ""
	for _, s := range spans {
		for k, v := range s.attrs {
			if strings.Contains(v, secret) {
				leaked = fmt.Sprintf("%s on %q", k, s.name)
			}
		}
	}

	r.check(tracesGroup, "query-string secrets never reach span attributes", leaked == "" && len(spans) > 0, "leak: %q", leaked)
}

// findTraces waits until a TraceQL search finds something, and returns the trace IDs it found.
func findTraces(ctx context.Context, b backends, traceql string) []string {
	var ids []string
	eventually(ctx, func() (bool, string) {
		ids, _ = b.searchTraces(ctx, traceql)
		return len(ids) > 0, ""
	})

	return ids
}

// traceOf returns the ID and the spans of the trace holding requestID, or nothing when Tempo never kept it.
func traceOf(ctx context.Context, b backends, requestID string) (traceID string, spans []span) {
	ids := findTraces(ctx, b, `{span.titen.request.id="`+requestID+`"}`)
	if len(ids) == 0 {
		return "", nil
	}

	spans, _ = b.trace(ctx, ids[0])

	return ids[0], spans
}

// firstSpan returns the first span matching fn.
func firstSpan(spans []span, fn func(span) bool) (span, bool) {
	for _, s := range spans {
		if fn(s) {
			return s, true
		}
	}

	return span{}, false
}

// filter returns the spans matching fn.
func filter(spans []span, fn func(span) bool) []span {
	var out []span
	for _, s := range spans {
		if fn(s) {
			out = append(out, s)
		}
	}

	return out
}
