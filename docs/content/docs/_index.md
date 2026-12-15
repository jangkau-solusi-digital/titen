---
title: Introduction
weight: 1
---

titen wires up traces, metrics and logs for your Go service and ships the production defaults you'd otherwise learn
the hard way. Import a module, and your server, HTTP client and database are already timed out, retried, rate
limited, redacted and observable.

> _Titen_ is Javanese for knowing something by watching it closely.

## How it fits together

You import titen's core and the integrations your service talks to. `titen.Setup` installs the OpenTelemetry
providers the integrations report to; traces and metrics leave over OTLP, and logs go to stdout as JSON for your log
shipper to pick up.

```mermaid
flowchart LR
    code["Your handlers"]
    integrations["Integrations you import<br/>http · grpc · db · queue"]
    core["titen.Setup<br/>providers and tail sampler"]
    collector["OTel Collector"]
    shipper["Log shipper"]
    code --> integrations
    integrations --> core
    core -- "traces and metrics, OTLP" --> collector
    core -- "JSON logs, stdout" --> shipper
```

## Modules

Each integration is its own Go module, so a service downloads only the libraries it imports. Integrations depend on
the core module and `resilience`; the only links between integrations are `http/gin` on `http/server` and `db/sqlx` on
`db/pgx`.

| Import path | Name in code | What you get |
| --- | --- | --- |
| [`github.com/jangkau-solusi-digital/titen`](packages/core/titen) | `titen` | `Setup`, in-process tail sampling, `Run` for background work, request IDs |
| [`github.com/jangkau-solusi-digital/titen/log`](packages/core/log) | `log` | context logging with typed fields and one canonical line per request |
| [`github.com/jangkau-solusi-digital/titen/errs`](packages/core/errs) | `errs` | coded errors that servers turn into status codes and client-safe messages |
| [`github.com/jangkau-solusi-digital/titen/group`](packages/core/group) | `group` | errgroup-style task groups where each task is observed and a panic can't crash the process |
| [`github.com/jangkau-solusi-digital/titen/http/server`](packages/http/server) | `server` | hardened `net/http` server: recovery, spans, request log line, load shedding, graceful drain |
| [`github.com/jangkau-solusi-digital/titen/http/client`](packages/http/client) | `client` | `*http.Client` with timeouts, safe retries, per-host circuit breaker, rate limiting |
| [`github.com/jangkau-solusi-digital/titen/http/gin`](packages/http/gin) | `titengin` | gin on top of `http/server`, with strict JSON and validation |
| [`github.com/jangkau-solusi-digital/titen/grpc/server`](packages/grpc/server) | `grpcserver` | gRPC server with the same safety as `http/server`, plus the health service |
| [`github.com/jangkau-solusi-digital/titen/grpc/client`](packages/grpc/client) | `grpcclient` | gRPC connection that retries idempotent methods only, with a circuit breaker |
| [`github.com/jangkau-solusi-digital/titen/db/pgx`](packages/db/pgx) | `titenpgx` | pgx pool with spans named after the query, pool metrics, slow-query log |
| [`github.com/jangkau-solusi-digital/titen/db/sqlx`](packages/db/sqlx) | `titensqlx` | sqlx on the same pgx pool |
| [`github.com/jangkau-solusi-digital/titen/db/redis`](packages/db/redis) | `titenredis` | go-redis for Redis or Valkey, plus a distributed rate limiter |
| [`github.com/jangkau-solusi-digital/titen/queue/kafka`](packages/queue/kafka) | `kafka` | franz-go producer and consumer with trace and request ID in headers, retries, dead letters |
| [`github.com/jangkau-solusi-digital/titen/queue/river`](packages/queue/river) | `titenriver` | River middleware that carries request ID, trace and log fields into jobs |
| [`github.com/jangkau-solusi-digital/titen/queue/cron`](packages/queue/cron) | `cron` | gocron scheduler where every run gets a span, a request ID and a log line |
| [`github.com/jangkau-solusi-digital/titen/resilience/ratelimit`](packages/resilience/ratelimit) | `ratelimit` | the limiter interface servers and clients share, plus an in-memory implementation |
| [`github.com/jangkau-solusi-digital/titen/resilience/retry`](packages/resilience/retry) | `retry` | the shared retry policy: full-jitter backoff and a retry budget |
| [`github.com/jangkau-solusi-digital/titen/resilience/breaker`](packages/resilience/breaker) | `breaker` | the shared circuit breaker, with one breaker per host, topic or tenant |
| [`github.com/jangkau-solusi-digital/titen/titentest`](packages/core/titentest) | `titentest` | in-memory traces, metrics and logs for unit tests |

The name in code differs from the folder only where the folder name would clash with the library it wraps (`gin`,
`pgx`, `sqlx`, `redis`, `river`) or with another titen package (`server`, `client`). `goimports` writes those names
for you:

```go
import (
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/server"
)
```

## What a request looks like

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant S as http/server
    participant H as Your handler
    participant D as Downstream
    participant P as Postgres
    C->>S: POST /orders
    Note over S: request ID, span, security headers,<br/>body limit, deadline, load shedding
    S->>H: ctx with trace, request ID and log fields
    H->>D: GET /pricing with X-Request-Id, retries and breaker
    H->>P: INSERT, span named after the query, no SQL arguments
    H-->>S: 201
    Note over S: one log line with status, duration, route,<br/>request_id, trace_id and every log.Add field
    S-->>C: 201 with X-Request-Id
```

The log line that request produces:

```json
{
  "level": "info",
  "message": "request",
  "method": "POST",
  "route": "/orders",
  "status": 201,
  "duration_ms": 38.2,
  "request_id": "0199c6f2-6b1e-7c3a-9f4e-2f6f0b8c1d23",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "order_id": "o_42",
  "amount": "125000.50",
  "client_ip": "203.0.113.7"
}
```

## Supported Go versions

Every module's `go.mod` and the `go.work` say `go 1.27.5`, the version CI tests with. Raising the minimum
is a breaking change: it only happens in a new minor version and is called out in the release notes.

## Where to next

{{< cards >}}
  {{< card link="getting-started" title="Getting started" subtitle="Install, set up telemetry and run a service." >}}
  {{< card link="guides" title="Guides" subtitle="Sampling, logging, errors, shutdown and testing." >}}
  {{< card link="packages" title="Packages" subtitle="Generated from the code: API, defaults and examples." >}}
{{< /cards >}}
