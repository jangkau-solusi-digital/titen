// Command orders is a small titen example service: a gin API on the hardened http/server, a sqlx database, a Redis
// (or Valkey) cache and shared rate limiter, an outbound http/client call, a gRPC stock service (grpc/server) called
// with grpc/client, a River job queue, a Kafka producer and consumer, and cron jobs, observed end to end.
// `make e2e` runs two replicas of it against Grafana, Tempo, Loki and Prometheus.
//
// Routes:
//
//   - POST /orders prices the SKU through GET /pricing/:sku with http/client, checks stock with stock.v1.Stock/Check
//     over gRPC, then inserts the order and enqueues an order.confirm River job in the same transaction. The SKU
//     "sold-out" gets the custom code ORDER_SOLD_OUT from the stock service, answered with 409; "flaky" fails its
//     first stock check with Unavailable, which the gRPC client retries. Failures are titen errs errors handed to
//     c.Error: the status, the safe message and data.code come from the error's code (see errors.go).
//   - GET /orders/:id reads an order; a missing one is errOrderNotFound (404, NOT_FOUND).
//   - GET /pricing/:sku returns a price; the SKU "broken" answers 503 so the client retries and fails.
//   - GET /slow?ms=N sleeps, to show slow requests being kept by the tail sampler.
//   - GET /boom panics, to show recovery (JSON 500, error line with stack, kept trace).
//
// Background work, each with its own span, request ID and log line:
//
//   - The order.confirm River job publishes the order to the orders.confirmed Kafka topic.
//   - A Kafka consumer (group orders-example) marks the order confirmed, under the request ID of the HTTP request
//     that created it.
//   - Cron runs orders.reconcile every 5s (failing on purpose every fifth run) and pricing.warmup every 10s.
//
// Prices are cached in Redis for 30s, and every replica shares one rate limit through Redis.
//
// The gRPC stock service listens on :50051 next to the HTTP API (stockpb holds the generated code; make proto
// regenerates it).
//
// On SIGTERM both servers drain (Run), then the rest closes in reverse order of creation: cron, River, Kafka, the gRPC
// and HTTP clients, Redis, the database, then telemetry.
//
// Environment: DATABASE_URL, REDIS_URL, KAFKA_BROKERS, PRICING_URL (this service's own base URL), STOCK_TARGET
// (this service's own gRPC target, default dns:///localhost:50051), PORT, TITEN_ADMIN_ADDR and the standard OTEL_*
// variables, for example OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318.
package main
