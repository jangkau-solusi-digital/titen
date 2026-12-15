// Command e2e proves titen's telemetry end to end. It sends realistic traffic to the example service running in the
// `make e2e` stack (two replicas, Postgres, Valkey, Grafana LGTM, Alloy), then asks Prometheus, Tempo and Loki
// whether the metrics, traces and logs arrived the way titen promises: standard metric names with bounded labels,
// error and slow traces kept by the tail sampler (across pods), and one log line per request carrying the request
// ID, the trace ID and every field the handler added.
//
//	make e2e                 # start the stack, run this, leave the stack up for Grafana
//	make e2e-test ARGS=-load=5m   # keep traffic flowing for five minutes (handy while looking at dashboards)
//
// It exits non-zero when any check fails.
package main
