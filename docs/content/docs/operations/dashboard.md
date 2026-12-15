---
title: Service dashboard
weight: 1
---

One dashboard,
[`titen-service.json`](https://github.com/jangkau-solusi-digital/titen/blob/main/deploy/grafana/dashboards/titen-service.json),
works for **any** titen service: pick the environment and service at the top, and everything else follows from titen's
standard metric names.

| Section | What you see |
|---|---|
| **Health** | availability, req/s, 4xx and 5xx rate, p95 and p99, pods, restarts, version, and a per-pod table (uptime, req/s, in-flight, CPU and memory against their limits, goroutines) |
| **HTTP Server** | by `[METHOD] /route`: req/s, 4xx rate, 5xx rate, p95, p99, slow-request share (> 1 s), request and response size; status classes and codes, overall percentiles, in-flight, shed requests, and a routes table |
| **HTTP Client** | by `[downstream][METHOD] /route`: req/s, error rate (5xx, 429, no response), p95, p99, retries, breaker rejections, rate-limit waits and coalescing; status codes and breaker state per downstream |
| **gRPC Server** | availability, calls/s, caller and server error share, p95, p99; by `package.Service/Method`: calls/s, server-error rate, p95, p99; calls by status code, in-flight, shed and rate-limited calls, and a methods table |
| **gRPC Client** | by `[downstream] package.Service/Method`: calls/s (per attempt), error rate (codes that blame the downstream), p95, p99, retries, breaker rejections, rate-limit waits and limiter errors; status codes and breaker state per downstream |
| **Database (Postgres)** | by query name (`Order/Get`, or `SELECT orders` when unnamed): queries/s, p95, p99, database time, errors by SQLSTATE; queries by table; connections, pool usage and wait per pod; a **slow queries** table from traces with the sanitized SQL |
| **Redis / Valkey** | by `[client] COMMAND`: commands/s, p95, p99, errors; pool connections and timeouts |
| **River** | by `[queue] kind`: jobs worked by status, failure rate, p95, inserts, fetch latency per queue |
| **Kafka** | produced, produce p95/p99 and retries per topic; consumed by `[group] topic · outcome`, lag per partition, consumer retries and commit errors; breaker state; broker connection errors |
| **Cron** | by `job (schedule)`: schedule lag, runs by outcome, skipped runs (overlap or lock) |
| **Runs** | every `titen.Run` (jobs, cron runs, consumers): rate, failure rate, p95 and p99 by name |
| **Resources** | CPU cores used against the container limit, CPU throttling, memory headroom before an OOM kill (working set / limit), memory by pod, Go memory against `GOMEMLIMIT`, live heap |
| **Go Runtime** | GC share of CPU, GC cycles/s, GC pause p50/p99, goroutines, scheduler latency p99, allocation rate, GOMAXPROCS, heap objects |
| **Tracing** | traces kept and dropped by reason, share kept |

Every time series has its legend as a table under the chart, one series per row with mean, max and last; click a
column to sort. Latency panels show exemplars when your Prometheus stores them: click one to open that trace.

The dashboard runs no log queries: the **Logs** and **Traces** links at the top open Explore (Loki, Tempo) filtered to
the selected service and environment, so you only pay for a log search when you ask for one.

| Health and HTTP server | HTTP server latency and sizes |
|---|---|
| ![Health and HTTP server](../../../images/dashboard/health-and-http.png) | ![HTTP server latency](../../../images/dashboard/http-latency.png) |
| **HTTP client** | **gRPC server** |
| ![HTTP client](../../../images/dashboard/http-client.png) | ![gRPC server](../../../images/dashboard/grpc-server.png) |
| **gRPC client** | **Postgres by query** |
| ![gRPC client](../../../images/dashboard/grpc-client.png) | ![Postgres by query](../../../images/dashboard/database.png) |
| **Pool and slow queries** | **River and Kafka** |
| ![Pool and slow queries](../../../images/dashboard/slow-queries.png) | ![River and Kafka](../../../images/dashboard/river-kafka.png) |
| **Kafka and cron** | **Runs and resources** |
| ![Kafka and cron](../../../images/dashboard/kafka-cron.png) | ![Runs and resources](../../../images/dashboard/runs-resources.png) |
| **Memory and Go runtime** | **GC, scheduler and tracing** |
| ![Memory and Go runtime](../../../images/dashboard/memory-runtime.png) | ![GC, scheduler and tracing](../../../images/dashboard/runtime-tracing.png) |

*Screenshots from `make e2e` (two pods, deliberate failures included, so error panels have something to show).*

Variables: `datasource` (Prometheus/Mimir), `env` (`deployment_environment_name`), `service` (`service_name`) and
`instance` (`service_instance_id`). The Tempo and Loki data sources are hidden variables used by the slow-queries table
and the Explore links.

## Wiring it up

{{% steps %}}

### Promote the resource attributes to labels

The dashboard filters on `deployment_environment_name`, `service_name` and `service_instance_id`, so those resource
attributes must become labels when metrics arrive over OTLP. In Prometheus:

```yaml
otlp:
  promote_resource_attributes:
    - service.name
    - service.instance.id
    - service.version
    - deployment.environment.name
```

In Mimir:

```sh
-distributor.otel-promote-resource-attributes=service.name,service.instance.id,service.version,deployment.environment.name
```

### Provision the dashboard

Mount `deploy/grafana/dashboards/` and drop
[`deploy/grafana/provisioning/titen-dashboards.yaml`](https://github.com/jangkau-solusi-digital/titen/blob/main/deploy/grafana/provisioning/titen-dashboards.yaml)
into Grafana's `provisioning/dashboards/` directory, or import the JSON in the UI.

### Ship the logs

Ship stdout with the [Alloy config](../log-shipping), or any agent that keeps `service_name` and
`deployment_environment_name` as labels.

### Name your clients and queries

Legends read as well as your names do. Give each HTTP client `client.WithName("payments")` and each call
`client.WithRoute(ctx, "/users/{id}")`, give each gRPC connection `grpcclient.WithName("payments")`, name queries with
a `-- name: User/FindByEmail` comment (or `titenpgx.WithQueryName`), and name Redis clients with
`titenredis.WithName("cache")`. Without them, panels fall back to the host, `(unknown)` routes and `SELECT users`-style
summaries.

{{% /steps %}}
