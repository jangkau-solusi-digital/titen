# queue/kafka

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/queue/kafka.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/queue/kafka)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![franz-go](https://img.shields.io/badge/franz--go-v1.22-231F20?logo=apachekafka)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

Kafka producers and consumers that are traced, measured and safe from the first line. It's
[franz-go](https://github.com/twmb/franz-go) with production defaults, trace context and request IDs in record
headers, and a consumer loop where every record runs as a `titen.Run`: its own span, its own canonical log line,
panic recovery. Retries, circuit breakers and a dead-letter topic are one option away.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/queue/kafka
go get github.com/jangkau-solusi-digital/titen/resilience
go get github.com/twmb/franz-go
```

## Quick start

```go
package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"
	"syscall"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/queue/kafka"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

type order struct {
	ID string `json:"id"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "consumer stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: kotel binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	// KAFKA_BROKERS, or 127.0.0.1:9092
	c, err := kafka.NewClient(ctx, kafka.WithConsumerGroup("billing", "orders.created"))
	if err != nil {
		return errs.Wrap(err, "connect to kafka")
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }()

	// Runs until SIGINT or SIGTERM, then finishes the records in flight and commits them.
	return kafka.Consume(ctx, c, func(ctx context.Context, r *kgo.Record) error {
		var o order
		if err := json.Unmarshal(r.Value, &o); err != nil {
			return kafka.Permanent(err) // never retried: straight to the dead-letter topic
		}

		log.Add(ctx, log.Str("order_id", o.ID)) // lands on the record's canonical log line

		return nil
	},
		kafka.WithConsumeRetry(retry.Config{}),     // 3 attempts, 100ms→2s full jitter
		kafka.WithDeadLetter("orders.created.dlq"), // then park the record and move on
	)
}
```

## Documentation

- [Guide](https://jangkau-solusi-digital.github.io/titen/docs/packages/queue/kafka/): defaults, producing, consuming,
  telemetry, shutdown and gotchas
- [API reference](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/queue/kafka)
