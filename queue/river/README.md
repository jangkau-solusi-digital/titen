# queue/river

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/queue/river.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/queue/river)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![River v0.49](https://img.shields.io/badge/River-v0.49-336791?logo=postgresql)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

Middleware for [River](https://riverqueue.com) that makes a job feel like a continuation of the request that
enqueued it: same request ID, a link to the same trace, and for every attempt a span, a duration metric and one
canonical log line. River keeps doing the retries, scheduling and discarding.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/queue/river
go get github.com/riverqueue/river
go get github.com/riverqueue/river/riverdriver/riverpgxv5
go get github.com/jackc/pgx/v5
```

## Quick start

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
)

// SendReceiptArgs are the args of an example job: IDs only, never the data itself.
type SendReceiptArgs struct {
	OrderID string `json:"order_id"`
}

// Kind implements river.JobArgs.
func (SendReceiptArgs) Kind() string { return "email.send_receipt" }

// SendReceiptWorker is an example worker.
type SendReceiptWorker struct {
	river.WorkerDefaults[SendReceiptArgs]
}

// Work implements river.Worker. ctx carries the enqueuing request's ID, and the job span is already started.
func (w *SendReceiptWorker) Work(ctx context.Context, job *river.Job[SendReceiptArgs]) error {
	log.Add(ctx, log.Str("order_id", job.Args.OrderID)) // on this attempt's canonical line
	log.Info(ctx, "sending receipt")                    // request_id and job_id included

	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "worker stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: otelriver binds to its meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	// titen/db/pgx's NewPool gives you a traced pool with safe limits.
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return errs.Wrap(err, "connect to postgres")
	}
	defer pool.Close()

	workers := river.NewWorkers()
	river.AddWorker(workers, &SendReceiptWorker{})

	jobs, err := river.NewClient(riverpgxv5.New(pool), titenriver.Config(&river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 50}},
		Workers: workers,
	}))
	if err != nil {
		return errs.Wrap(err, "create river client")
	}

	if err := jobs.Start(ctx); err != nil {
		return errs.Wrap(err, "start river")
	}
	// Deferred last, so River stops before the pool and telemetry close.
	defer func() {
		if err := jobs.Stop(context.WithoutCancel(ctx)); err != nil {
			log.Warn(ctx, "stop river", log.Err(err))
		}
	}()

	// In an HTTP handler, ctx is the request's: the job gets its request ID and a link to its span.
	if _, err := jobs.Insert(ctx, SendReceiptArgs{OrderID: "ord_42"}, nil); err != nil {
		return errs.Wrap(err, "enqueue receipt")
	}

	<-ctx.Done() // work jobs until SIGINT or SIGTERM

	return nil
}
```

## Documentation

- [Guide](https://jangkau-solusi-digital.github.io/titen/docs/packages/queue/river/): what happens on insert and on work,
  transactional enqueue, defaults, telemetry and gotchas
- [API reference](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/queue/river)
