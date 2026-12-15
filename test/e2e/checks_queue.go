package main

import (
	"context"
	"fmt"
)

// checkQueues follows one order from the HTTP request through River and Kafka: the same request ID on every line,
// and the Kafka consumer running inside the River job's trace (trace context carried in the record headers).
func checkQueues(ctx context.Context, b backends, r *report, t *traffic) {
	const g = "Queues (River → Kafka, cron)"

	var job, consumer logLine
	ok, _ := eventually(ctx, func() (bool, string) {
		mine := withRequestID(b.linesFor(ctx, t.orderID), t.orderID)

		var jobFound, consumerFound bool
		job, jobFound = firstWhere(mine, func(l logLine) bool { return l["run"] == "river.job order.confirm" && l["outcome"] == "success" })
		consumer, consumerFound = firstWhere(mine, func(l logLine) bool { return l["run"] == "process orders.confirmed" })

		return jobFound && consumerFound, ""
	})
	r.check(g, "one request ID: HTTP → River job → Kafka consumer", ok,
		"job_id=%v consumer topic=%v", job["job_id"], consumer["messaging_destination_name"])
	r.check(g, "Kafka consumer runs inside the River job's trace", ok && job["trace_id"] != nil && job["trace_id"] == consumer["trace_id"],
		"job trace %v, consumer trace %v", job["trace_id"], consumer["trace_id"])

	expect := func(name, q string, min int) {
		ok, detail := eventually(ctx, func() (bool, string) {
			res, _ := b.query(ctx, q)
			return len(res) >= min, fmt.Sprintf("%d series", len(res))
		})
		r.check(g, name, ok, "%s", detail)
	}

	expect("River: jobs worked (otelriver)", `river_work_count_total{`+svc+`,kind="order.confirm",status="ok"}`, 1)
	expect("Kafka: records produced and consumed", `titen_kafka_consume_records_total{`+svc+`,outcome="success"}`, 1)
	expect("Kafka: consumer lag per partition", `titen_kafka_consume_lag{`+svc+`}`, 1)
	expect("cron: schedule lag per job", `sum by (titen_run_name) (titen_cron_lag_seconds_count{`+svc+`})`, 2)
}
