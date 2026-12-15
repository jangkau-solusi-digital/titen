---
title: Defaults and overhead
weight: 2
---

Zero options is safe to run in production, in every module. Each default can be changed with an option (many also
with an [environment variable](../configuration)), each has a test that fails if it changes, and each package page
says why it is what it is.

| Area                                      | Default                                                                                                                                                   |
| ----------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [HTTP server](../../packages/http/server) | ReadHeaderTimeout 2 s · body 1 MiB · request deadline 10 s · in-flight limit 256 × GOMAXPROCS · security headers · admin on `:9090` · drain 5 s + 25 s    |
| [HTTP client](../../packages/http/client) | 5 s per attempt, 15 s total · 3 attempts on 429/502/503/504 and connection errors, idempotent requests only · circuit breaker per host · 10 MiB responses |
| [gRPC server](../../packages/grpc/server) | `:50051` · unary deadline 10 s · 4 MiB messages · connections recycled every 30 min · drain 5 s + 25 s                                                    |
| [gRPC client](../../packages/grpc/client) | TLS · 5 s per attempt, 15 s total · retries safe unary calls on `UNAVAILABLE`/`RESOURCE_EXHAUSTED` · breaker per connection · round robin                 |
| [Postgres](../../packages/db/pgx)         | MaxConns 4 × GOMAXPROCS (≤ 32) · `statement_timeout` 30 s · slow-query log at 200 ms · span SQL sanitized (literals → `?`), never arguments               |
| [Redis](../../packages/db/redis)          | context deadlines honoured · 2 retries · read/write timeouts 3 s · no command arguments in spans                                                          |
| [Logs](../../packages/core/log)           | JSON on stdout · trace ID and request ID on every line · stack traces on errors · secrets redacted                                                        |
| [Telemetry](../../packages/core/titen)    | OTLP when `OTEL_EXPORTER_OTLP_ENDPOINT` is set · tail sampling, 10% of ordinary traces · 5 s flush on shutdown                                            |

## What it costs

|                   | Overhead                                                    |
| ----------------- | ----------------------------------------------------------- |
| Tail sampler      | ~2 µs per trace on top of head sampling                     |
| HTTP server stack | ~12 µs per request                                          |
| HTTP client chain | ~6 µs per call (no-op telemetry) to ~25 µs (full telemetry) |
| gRPC server chain | ~10 µs per unary call                                       |
| gRPC client chain | ~28 µs per call over a plain `grpc.NewClient`               |
| pgx tracer        | ~1 µs per query                                             |
| `titen.Start`     | ~0.35 µs per span on top of a plain OTel span               |

Next to a network hop or a database query, that's noise. Reproduce a number with `make bench PKG=./http/client`.

The HTTP and gRPC duration histograms get three buckets below the 5 ms where the OpenTelemetry list starts (0.5, 1
and 2.5 ms), so fast internal calls show their real latency instead of "about 5 ms". That's 20 series per label set
instead of 17 on those four histograms; every other histogram keeps the standard buckets.
