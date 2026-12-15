# Orders Example

A small order service wired with every titen module, so you can see what the telemetry looks like in Grafana and
copy the setup and shutdown order into your own service. It runs as two replicas next to Postgres, Valkey, Redpanda
and Grafana LGTM, all in Docker.

## Run it

You need Docker and `make`; Go runs inside a container.

```sh
make e2e
```

That builds the example, starts the stack with two replicas, sends traffic and checks that traces, metrics and logs
reached Grafana. The stack stays up: open <http://localhost:13000> and pick the dashboards in the titen folder.

```sh
make e2e-test ARGS=-load=5m   # send traffic for five minutes, then run the checks again
make e2e-reload               # rebuild the example and replace the replicas after a code change
make e2e-down                 # stop and remove the stack
make proto                    # regenerate stockpb after editing stockpb/stock.proto
```

## What it shows

- **HTTP API:** gin on the hardened `http/server`, with a rate limit shared by both replicas through Valkey, and
  `errs` errors turned into JSON responses (a sold-out SKU answers 409 with `ORDER_SOLD_OUT`).
- **Outbound calls:** `http/client` prices an order against the service's own `/pricing/:sku` route, and
  `grpc/client` checks stock over gRPC, retrying a flaky first attempt.
- **gRPC server:** a `stock.v1.Stock` service on `grpc/server` at `:50051`, next to the HTTP API.
- **Database and cache:** sqlx on Postgres through `db/sqlx`, and prices cached in Valkey for 30s through
  `db/redis`.
- **Background work:** creating an order enqueues a River job in the same transaction, the job publishes to the
  Kafka topic `orders.confirmed`, and a consumer marks the order confirmed. Cron runs `orders.reconcile` every 5s
  (failing every fifth run on purpose) and `pricing.warmup` every 10s.
- **Failures on demand:** `GET /slow?ms=N` for slow requests the tail sampler keeps, `GET /boom` for a recovered
  panic, `GET /pricing/broken` for a downstream that fails after retries.
- **Shutdown:** on SIGTERM both servers drain, then cron, River, Kafka, the gRPC and HTTP clients, Redis, the
  database and telemetry close, in that order.

## Files

| File | What's in it |
|---|---|
| `main.go` | Setup and shutdown order: telemetry, stores, clients, queues, then both servers |
| `api.go` | The HTTP routes and the handlers behind them |
| `stock.go` | The gRPC stock service |
| `queue.go` | The River worker, the Kafka consumer and the cron jobs |
| `errors.go` | The `errs` sentinels and custom codes the handlers return |
| `stockpb/` | `stock.proto` and the code `make proto` generates from it |
| `doc.go` | Routes and environment variables |

The checks `make e2e` runs live in `test/e2e`.
