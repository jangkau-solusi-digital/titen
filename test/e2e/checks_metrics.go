package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const svc = `service_name="orders-example"`

// The e2e pods run with these limits (Makefile: e2e-pods), so the container metrics have something to report.
const (
	e2ePodMemory = 256 << 20
	e2ePodCPUs   = 0.5
)

// promCheck is one Prometheus check: its name in the report and the probe eventually retries.
type promCheck struct {
	probe func(ctx context.Context) (bool, string)
	name  string
}

// metricChecks runs the PromQL queries of the metric checks.
type metricChecks struct {
	b    backends
	pods int
}

// checkMetrics asserts the standard metric names, labels and bounded cardinality in Prometheus.
func checkMetrics(ctx context.Context, b backends, r *report, pods int) {
	const g = "Metrics (Prometheus)"

	p := metricChecks{b: b, pods: pods}
	checks := slices.Concat(p.httpChecks(), p.grpcChecks(), p.databaseChecks(), p.jobChecks(), p.runtimeChecks())

	for _, c := range checks {
		ok, detail := eventually(ctx, func() (bool, string) { return c.probe(ctx) })
		r.check(g, c.name, ok, "%s", detail)
	}
}

// httpChecks covers the HTTP server and client, and the request duration buckets they share with gRPC.
func (p metricChecks) httpChecks() []promCheck {
	return []promCheck{
		{name: "http server: one series per route template", probe: p.httpRoutes},
		{name: "http server: 5xx recorded with status code label", probe: func(ctx context.Context) (bool, string) {
			n := p.total(ctx, `sum(http_server_request_duration_seconds_count{`+svc+`,http_response_status_code=~"5.."})`)
			return n > 0, fmt.Sprintf("%.0f 5xx responses", n)
		}},
		{name: "http server: active requests gauge", probe: p.everyPod(`last_over_time(http_server_active_requests{` + svc + `}[30s])`)},
		{name: "http client: retries counted, 503s recorded", probe: func(ctx context.Context) (bool, string) {
			retries := p.total(ctx, `sum(titen_http_client_retry_attempts_total{`+svc+`})`)
			e503 := p.total(ctx, `sum(http_client_request_duration_seconds_count{`+svc+`,http_response_status_code="503"})`)
			return retries > 0 && e503 > 0, fmt.Sprintf("%.0f retries, %.0f client 503s", retries, e503)
		}},
		{name: "http client: downstream name and route template on every attempt", probe: p.httpClientPeers},
		{name: "http and grpc durations: buckets below 5ms", probe: p.durationBuckets},
	}
}

// grpcChecks covers the gRPC server and client.
func (p metricChecks) grpcChecks() []promCheck {
	return []promCheck{
		{name: "grpc server: one series per method, status codes as names", probe: func(ctx context.Context) (bool, string) {
			methods := p.labelSet(ctx, `sum by (rpc_method) (rpc_server_call_duration_seconds_count{`+svc+`})`, "rpc_method")
			codes := p.labelSet(ctx, `sum by (rpc_response_status_code) (rpc_server_call_duration_seconds_count{`+svc+
				`,rpc_method="stock.v1.Stock/Check"})`, "rpc_response_status_code")
			ok := slices.Equal(methods, []string{"stock.v1.Stock/Check"}) &&
				containsAll(codes, []string{"FAILED_PRECONDITION", "OK", "UNAVAILABLE"})

			return ok, fmt.Sprintf("methods %v, codes %v", methods, codes)
		}},
		{name: "grpc server: active calls gauge", probe: p.everyPod(`last_over_time(titen_grpc_server_active_calls{` + svc + `}[30s])`)},
		{name: "grpc client: downstream name on every attempt, retries counted", probe: func(ctx context.Context) (bool, string) {
			peers := p.labelSet(ctx, `sum by (service_peer_name) (rpc_client_call_duration_seconds_count{`+svc+`})`, "service_peer_name")
			retries := p.total(ctx, `sum(titen_grpc_client_retry_attempts_total{`+svc+`,service_peer_name="stock",outcome="retried"})`)

			return slices.Equal(peers, []string{"stock"}) && retries > 0, fmt.Sprintf("peers %v, %.0f retries", peers, retries)
		}},
	}
}

// databaseChecks covers Postgres through sqlx and the Redis cache.
func (p metricChecks) databaseChecks() []promCheck {
	return []promCheck{
		{name: "database: operations by name, no SQL in labels", probe: func(ctx context.Context) (bool, string) {
			ops := p.labelSet(ctx, `sum by (db_operation_name) (db_client_operation_duration_seconds_count{`+svc+
				`,db_system_name="postgresql"})`, "db_operation_name")
			return containsAll(ops, []string{"INSERT", "SELECT"}), fmt.Sprint(ops)
		}},
		{name: "database: query names and tables, never SQL text", probe: p.queryNames},
		{name: "database: connection pool metrics per pod", probe: func(ctx context.Context) (bool, string) {
			n := p.count(ctx, `count by (service_instance_id) (last_over_time(db_client_connection_count{`+svc+`}[30s]))`)
			return n == p.pods, fmt.Sprintf("%d pods report pool metrics", n)
		}},
		{name: "redis: pool and command timing metrics", probe: func(ctx context.Context) (bool, string) {
			pool := p.count(ctx, `db_client_connections_usage{`+svc+`,db_system="redis"}`)
			use := p.total(ctx, `sum(db_client_connections_use_time_milliseconds_count{`+svc+`,db_system="redis"})`)
			return pool > 0 && use > 0, fmt.Sprintf("%d pool series, %.0f commands timed", pool, use)
		}},
		{name: "redis: commands by client name", probe: func(ctx context.Context) (bool, string) {
			ops := p.labelSet(ctx, `sum by (db_operation_name) (db_client_operation_duration_seconds_count{`+svc+
				`,db_system_name="redis",db_client_connection_pool_name="cache"})`, "db_operation_name")
			return containsAll(ops, []string{"GET", "SET"}), fmt.Sprint(ops)
		}},
	}
}

// jobChecks covers cron, titen.Run and the tail sampler.
func (p metricChecks) jobChecks() []promCheck {
	return []promCheck{
		{name: "cron: lag carries the schedule", probe: p.cronSchedules},
		{name: "jobs: titen.Run outcomes for orders.reconcile", probe: func(ctx context.Context) (bool, string) {
			outcomes := p.labelSet(ctx, `sum by (titen_run_outcome) (titen_run_duration_seconds_count{`+svc+
				`,titen_run_name="orders.reconcile"})`, "titen_run_outcome")
			return containsAll(outcomes, []string{"error", "success"}), fmt.Sprint(outcomes)
		}},
		{name: "tail sampler: keeps errors and slow, drops the rest", probe: p.samplerDecisions},
	}
}

// runtimeChecks covers the runtime, container and resource metrics every pod reports.
func (p metricChecks) runtimeChecks() []promCheck {
	return []promCheck{
		{name: "runtime: uptime and goroutines for every pod", probe: func(ctx context.Context) (bool, string) {
			// Only pods seen in the last 30s: replaced pods linger for Prometheus' 5m lookback, as in a rollout.
			up := p.count(ctx, `last_over_time(process_uptime_seconds{`+svc+`}[30s])`)
			gr := p.count(ctx, `last_over_time(go_goroutine_count{`+svc+`}[30s])`)
			return up == p.pods && gr == p.pods, fmt.Sprintf("uptime %d, goroutines %d series", up, gr)
		}},
		{name: "runtime: CPU, memory and container limits for every pod", probe: p.containerLimits},
		{name: "runtime: GC and scheduler histograms", probe: func(ctx context.Context) (bool, string) {
			gc := p.total(ctx, `sum(titen_go_gc_pause_duration_seconds_count{`+svc+`})`)
			sched := p.total(ctx, `sum(go_schedule_duration_seconds_count{`+svc+`})`)
			cycles := p.total(ctx, `sum(titen_go_gc_cycles_total{`+svc+`})`)
			return gc > 0 && sched > 0 && cycles > 0,
				fmt.Sprintf("%.0f GC pauses, %.0f GC cycles, %.0f scheduling events", gc, cycles, sched)
		}},
		{name: "resource: environment and version on every series", probe: func(ctx context.Context) (bool, string) {
			n := p.count(ctx, `last_over_time(target_info{`+svc+`,deployment_environment_name="e2e",service_version="0.1.0"}[30s])`)
			return n == p.pods, fmt.Sprintf("%d target_info series", n)
		}},
	}
}

// httpRoutes checks that requests are labelled by route template, never by raw path.
func (p metricChecks) httpRoutes(ctx context.Context) (bool, string) {
	routes := p.labelSet(ctx, `sum by (http_route) (http_server_request_duration_seconds_count{`+svc+`})`, "http_route")
	want := []string{"/boom", "/orders", "/orders/:id", "/pricing/:sku", "/slow"}
	raw := slices.ContainsFunc(routes, func(rt string) bool { return strings.Contains(rt, "o-") })

	return containsAll(routes, want) && !raw, fmt.Sprint(routes)
}

// httpClientPeers checks that every client attempt carries the downstream's name and route template.
func (p metricChecks) httpClientPeers(ctx context.Context) (bool, string) {
	res, _ := p.b.query(ctx, `sum by (service_peer_name, url_template) (http_client_request_duration_seconds_count{`+svc+`})`)
	got := make([]string, 0, len(res))
	for _, s := range res {
		got = append(got, s.labels["service_peer_name"]+" "+s.labels["url_template"])
	}

	return slices.Contains(got, "pricing /pricing/:sku") && len(got) == 1, fmt.Sprint(got)
}

// durationBuckets checks that every duration histogram has the sub-5ms buckets titen adds.
func (p metricChecks) durationBuckets(ctx context.Context) (bool, string) {
	got := map[string]bool{}
	for _, m := range []string{
		"http_server_request_duration_seconds", "http_client_request_duration_seconds",
		"rpc_server_call_duration_seconds", "rpc_client_call_duration_seconds",
	} {
		got[m] = p.count(ctx, `count(`+m+`_bucket{`+svc+`,le=~"0.0005|0.001|0.0025"}) by (le)`) == 3
	}

	return !slices.Contains(slices.Collect(maps.Values(got)), false), fmt.Sprint(got)
}

// queryNames checks that queries are labelled by their "-- name:" comment and table, never by SQL text.
func (p metricChecks) queryNames(ctx context.Context) (bool, string) {
	names := p.labelSet(ctx, `sum by (db_query_summary) (db_client_operation_duration_seconds_count{`+svc+
		`,db_system_name="postgresql"})`, "db_query_summary")
	tables := p.labelSet(ctx, `sum by (db_collection_name) (db_client_operation_duration_seconds_count{`+svc+
		`,db_system_name="postgresql"})`, "db_collection_name")
	sql := slices.ContainsFunc(names, func(n string) bool { return strings.ContainsAny(n, "$?=(") })
	ok := containsAll(names, []string{"Order/Get", "Order/Upsert"}) && slices.Contains(tables, "example_orders") && !sql

	return ok, fmt.Sprintf("summaries %v, tables %v", names, tables)
}

// cronSchedules checks that each cron job's lag series carries its schedule.
func (p metricChecks) cronSchedules(ctx context.Context) (bool, string) {
	res, _ := p.b.query(ctx, `sum by (titen_run_name, titen_cron_schedule) (titen_cron_lag_seconds_count{`+svc+`})`)
	got := make([]string, 0, len(res))
	for _, s := range res {
		got = append(got, s.labels["titen_run_name"]+" ("+s.labels["titen_cron_schedule"]+")")
	}
	missing := slices.ContainsFunc(res, func(s series) bool { return s.labels["titen_cron_schedule"] == "" })

	return len(got) >= 2 && !missing, fmt.Sprint(got)
}

// samplerDecisions checks that the tail sampler keeps errors, slow traces and about 10% of the rest.
func (p metricChecks) samplerDecisions(ctx context.Context) (bool, string) {
	res, _ := p.b.query(ctx, `sum by (titen_sampler_decision, titen_sampler_reason) (titen_sampler_traces_total{`+svc+`})`)
	got := map[string]float64{}
	for _, s := range res {
		got[s.labels["titen_sampler_decision"]+"/"+s.labels["titen_sampler_reason"]] = s.value
	}

	ratio := got["keep/ratio"] / (got["keep/ratio"] + got["drop/none"])
	ok := got["keep/error"] > 0 && got["keep/slow"] > 0 && got["drop/none"] > 0 && ratio > 0.02 && ratio < 0.25

	return ok, fmt.Sprintf("%v, random share kept %.1f%% (target 10%%)", got, ratio*100)
}

// containerLimits checks CPU and working set per pod, and that the reported limits are the pods' limits.
func (p metricChecks) containerLimits(ctx context.Context) (bool, string) {
	cpu := p.count(ctx, `sum by (service_instance_id) (rate(process_cpu_time_seconds_total{`+svc+`}[1m]))`)
	memLimit := p.total(ctx, `max(last_over_time(titen_container_memory_limit_bytes{`+svc+`}[30s]))`)
	cpuLimit := p.total(ctx, `max(last_over_time(titen_container_cpu_limit{`+svc+`}[30s]))`)
	ws := p.count(ctx, `last_over_time(titen_container_memory_working_set_bytes{`+svc+`}[30s])`)

	ok := cpu == p.pods && ws == p.pods && memLimit == e2ePodMemory && cpuLimit == e2ePodCPUs

	return ok, fmt.Sprintf("cpu %d series, working set %d series, limits %.0f bytes / %.2f cores", cpu, ws, memLimit, cpuLimit)
}

// everyPod checks that q returns at least one series per pod.
func (p metricChecks) everyPod(q string) func(ctx context.Context) (bool, string) {
	return func(ctx context.Context) (bool, string) {
		n := p.count(ctx, q)
		return n >= p.pods, fmt.Sprintf("%d series", n)
	}
}

// count returns how many series q returns.
func (p metricChecks) count(ctx context.Context, q string) int {
	res, _ := p.b.query(ctx, q)
	return len(res)
}

// labelSet returns label's value on every series q returns, sorted.
func (p metricChecks) labelSet(ctx context.Context, q, label string) []string {
	res, _ := p.b.query(ctx, q)
	out := make([]string, 0, len(res))
	for _, s := range res {
		out = append(out, s.labels[label])
	}
	slices.Sort(out)

	return out
}

// total sums the values of every series q returns.
func (p metricChecks) total(ctx context.Context, q string) float64 {
	res, _ := p.b.query(ctx, q)
	sum := 0.0
	for _, s := range res {
		sum += s.value
	}

	return sum
}

// containsAll reports whether got has every element of want.
func containsAll(got, want []string) bool {
	for _, w := range want {
		if !slices.Contains(got, w) {
			return false
		}
	}

	return true
}
