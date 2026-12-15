---
title: Configuration
weight: 1
---

Every setting has a production-safe default, an option in code and, for the ones you change per environment, a
variable. An option always wins over the environment, so deployment config can't override what the code decided.

The standard `OTEL_*` variables work as the OpenTelemetry spec describes: `OTEL_SERVICE_NAME`,
`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_PROTOCOL`, `OTEL_RESOURCE_ATTRIBUTES`,
`OTEL_METRIC_EXPORT_INTERVAL` (milliseconds) and the per-signal variants.

## Telemetry and logs

Read by `titen.Setup` ([`titen` package](../../packages/core/titen)):

| Variable                        | Default                  | What it does                                                     |
| ------------------------------- | ------------------------ | ---------------------------------------------------------------- |
| `TITEN_ENV`                     | `production`             | `local`, `dev` or `development` turns on dev mode (see below)    |
| `TITEN_SAMPLING`                | `tail`                   | `ratio` for head sampling, `collector` to export every span      |
| `TITEN_SAMPLING_RATIO`          | `0.1`                    | share of ordinary traces kept                                    |
| `TITEN_SLOW_THRESHOLD`          | `1s`                     | traces whose local root takes at least this long are always kept |
| `TITEN_LOG_LEVEL` / `LOG_LEVEL` | `info`                   | minimum log level                                                |
| `TITEN_LOG_STACK`               | `true`                   | stack traces on error lines                                      |
| `TITEN_LOG_FORMAT`              | `json` (`pretty` in dev) | set `json` in dev mode when a log shipper reads stdout           |
| `TITEN_SHUTDOWN_TIMEOUT`        | `5s`                     | bound on flushing spans and metrics at shutdown                  |

Dev mode prints pretty logs, prints spans to stdout when no OTLP endpoint is set, logs HTTP bodies and gRPC
payloads (redacted), and turns on gRPC reflection.

## Servers

Read by [`http/server`](../../packages/http/server), [`http/gin`](../../packages/http/gin) and
[`grpc/server`](../../packages/grpc/server):

| Variable                                    | Default          | What it does                            |
| ------------------------------------------- | ---------------- | --------------------------------------- |
| `PORT`                                      | `:8080`          | HTTP listen address (a bare port works) |
| `TITEN_GRPC_ADDR`                           | `:50051`         | gRPC listen address (a bare port works) |
| `TITEN_ADMIN_ADDR`                          | `:9090`          | probes, metrics and pprof               |
| `TITEN_MAX_IN_FLIGHT`                       | 256 × GOMAXPROCS | load-shedding limit                     |
| `TITEN_DRAIN_DELAY` / `TITEN_DRAIN_TIMEOUT` | `5s` / `25s`     | [graceful shutdown](../shutdown)        |

## Clients

| Variable    | Default                    | What it does                                              |
| ----------- | -------------------------- | --------------------------------------------------------- |
| `REDIS_URL` | `redis://127.0.0.1:6379/0` | Redis or Valkey for [`db/redis`](../../packages/db/redis) |

Postgres takes its DSN as an argument (`titenpgx.NewPool(ctx, dsn)`), so read it from whichever variable you like.
Each package page lists every option, with the reason behind each default.
