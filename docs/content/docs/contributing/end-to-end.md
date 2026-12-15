---
title: End-to-end stack
weight: 2
---

```sh
make e2e        # start everything, send traffic, check every signal, leave it running
make e2e-down   # remove it
```

```mermaid
flowchart LR
    T["e2e checker"]
    subgraph pods["orders-example, 2 pods"]
        O["gin API, River jobs,<br/>Kafka, cron"]
    end
    subgraph deps["Dependencies"]
        direction TB
        PG[("Postgres")]
        VK[("Valkey")]
        RP[("Redpanda")]
    end
    AL["Alloy"]
    LGTM["Grafana LGTM<br/>Prometheus, Tempo, Loki"]
    T -- "traffic" --> pods
    pods --> deps
    pods -- "OTLP" --> LGTM
    pods -- "stdout logs" --> AL
    AL --> LGTM
    T -- "assertions" --> LGTM
```

It runs two replicas of [`examples/orders`](https://github.com/jangkau-solusi-digital/titen/tree/main/examples/orders):
a gin API with Postgres (sqlx), a Valkey cache and
shared rate limiter, an outbound HTTP call, River jobs enqueued in the order's transaction, a Kafka producer and
consumer, and cron jobs. The checker then asserts every signal arrived and looks right, for example:

- every metric uses the standard name and bounded labels (route templates, query names, never raw paths or SQL);
- downstream calls carry the downstream name and route template, and pods report CPU, memory and their container
  limits (the e2e pods run with 0.5 CPU and 256 MiB);
- error and slow traces are kept, about 10% of the rest, and a failed downstream call shows one span per attempt;
- one request ID follows an order from the HTTP request through the River job and the Kafka consumer, and the consumer
  runs inside the job's trace;
- query-string secrets never reach spans or logs.

Grafana is at <http://localhost:13000> (anonymous admin). Useful targets: `make e2e-reload` rebuilds and replaces the
pods, `make e2e-test ARGS=-load=5m` keeps traffic flowing while you look at the dashboard.
