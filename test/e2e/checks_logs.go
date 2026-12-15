package main

import (
	"context"
	"fmt"
	"strings"
)

const (
	logQuery  = `{service_name="orders-example", deployment_environment_name="e2e"}`
	logsGroup = "Logs (Loki via Alloy)"
)

// checkLogs asserts the canonical request lines, error stacks, request ID forwarding and redaction in Loki.
func checkLogs(ctx context.Context, b backends, r *report, t *traffic, boomTraceID string) {
	ok, _ := eventually(ctx, func() (bool, string) {
		return len(b.linesFor(ctx, t.boomID)) > 0 && len(b.linesFor(ctx, t.brokenID)) > 1, ""
	})
	r.check(logsGroup, "service logs reach Loki with service/env labels", ok, "found the scripted requests")

	checkRequestLine(ctx, b, r, t)
	checkErrorStacks(ctx, b, r, t)
	checkForwarding(ctx, b, r, t)
	checkRedactionAndTraceLink(ctx, b, r, t, boomTraceID)
}

// checkRequestLine asserts that the canonical request line carries every field the handler added with log.Add.
func checkRequestLine(ctx context.Context, b backends, r *report, t *traffic) {
	order, found := first(withRequestID(b.linesFor(ctx, t.orderID), t.orderID), "request")
	r.check(logsGroup, "one request line with every log.Add field", found && order["order_id"] == "o-e2e-1" &&
		order["amount"] == "125000.5" && order["trace_id"] != nil,
		"route=%v status=%v order_id=%v amount=%v", order["route"], order["status"], order["order_id"], order["amount"])
}

// checkErrorStacks asserts that a panic and a failing job both log a stack trace.
func checkErrorStacks(ctx context.Context, b backends, r *report, t *traffic) {
	boom := withRequestID(b.linesFor(ctx, t.boomID), t.boomID)
	_, hasStack := firstWith(boom, "stack")
	r.check(logsGroup, "a panic logs an error line with a stack trace", hasStack, "%d lines for request %s", len(boom), t.boomID)

	jobs, _ := b.logs(ctx, logQuery+` |= "\"run\":\"orders.reconcile\"" |= "\"outcome\":\"error\""`)
	job, found := firstWhere(jobs, func(l logLine) bool { return l["run"] == "orders.reconcile" && l["outcome"] == "error" })
	r.check(logsGroup, "a failing job logs its stack (log.WithStack)",
		found && strings.Contains(fmt.Sprint(job["stack"]), "reconcile"), "stack: %.80v", job["stack"])
}

// checkForwarding asserts that the request ID and the error code travel with a request across the HTTP and gRPC
// hops.
func checkForwarding(ctx context.Context, b backends, r *report, t *traffic) {
	routes := map[string]bool{}
	for _, l := range withRequestID(b.linesFor(ctx, t.brokenID), t.brokenID) {
		if l["message"] == "request" {
			routes[fmt.Sprint(l["route"])] = true
		}
	}
	r.check(logsGroup, "request ID forwarded downstream (same ID, both services)", routes["/orders"] && routes["/pricing/:sku"],
		"routes logged with %s: %v", t.brokenID, routes)

	soldOut := withRequestID(b.linesFor(ctx, t.soldOutID), t.soldOutID)
	rpcLine, found := firstWhere(soldOut, func(l logLine) bool {
		return l["message"] == "rpc" && l["rpc_method"] == "stock.v1.Stock/Check"
	})
	r.check(logsGroup, "grpc: request ID forwarded to the gRPC server's rpc line, with its error_code",
		found && rpcLine["grpc_code"] == "FAILED_PRECONDITION" && rpcLine["error_code"] == "ORDER_SOLD_OUT",
		"rpc line with %s: grpc_code %v, error_code %v", t.soldOutID, rpcLine["grpc_code"], rpcLine["error_code"])

	reqLine, found := firstWhere(soldOut, func(l logLine) bool {
		return l["message"] == "request" && l["route"] == "/orders" // the pricing call's line has the same ID
	})
	r.check(logsGroup, "errs: the request line carries the custom code across the gRPC hop",
		found && reqLine["error_code"] == "ORDER_SOLD_OUT" && fmt.Sprint(reqLine["status"]) == "409",
		"status %v, error_code %v", reqLine["status"], reqLine["error_code"])
}

// checkRedactionAndTraceLink asserts that query-string secrets are never logged, and that the kept trace's ID is.
func checkRedactionAndTraceLink(ctx context.Context, b backends, r *report, t *traffic, boomTraceID string) {
	leaks, _ := b.logs(ctx, logQuery+` |= "`+t.secretMarker+`"`)
	r.check(logsGroup, "query-string secrets never logged", len(leaks) == 0, "%d lines contain the marker", len(leaks))

	_, traced := firstWhere(b.linesFor(ctx, boomTraceID), func(l logLine) bool { return l["trace_id"] == boomTraceID })
	r.check(logsGroup, "log line ↔ trace: the kept trace's ID is in the logs", boomTraceID != "" && traced, "trace %s", boomTraceID)
}

// withRequestID returns the lines carrying request ID id.
func withRequestID(lines []logLine, id string) []logLine {
	var out []logLine
	for _, l := range lines {
		if id != "" && l["request_id"] == id {
			out = append(out, l)
		}
	}

	return out
}

// first returns the first line with the given message.
func first(lines []logLine, msg string) (logLine, bool) {
	return firstWhere(lines, func(l logLine) bool { return l["message"] == msg })
}

// firstWith returns the first line that has key.
func firstWith(lines []logLine, key string) (logLine, bool) {
	return firstWhere(lines, func(l logLine) bool { _, ok := l[key]; return ok })
}

// firstWhere returns the first line matching fn.
func firstWhere(lines []logLine, fn func(logLine) bool) (logLine, bool) {
	for _, l := range lines {
		if fn(l) {
			return l, true
		}
	}

	return logLine{}, false
}
