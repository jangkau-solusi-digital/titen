# queue/cron

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/queue/cron.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/queue/cron)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![gocron v2](https://img.shields.io/badge/gocron-v2.22-5A29E4?logo=go)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

Scheduled jobs you can actually see. Every run gets its own span, its own request ID, one canonical log line and a
duration metric; a slow run never piles up on top of itself, a panic never takes the process down, and shutdown
waits for the job that's running. Built on [gocron v2](https://github.com/go-co-op/gocron).

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/queue/cron
```

## Quick start

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/queue/cron"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "scheduler stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: job spans and metrics bind to its providers
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	s, err := cron.NewScheduler()
	if err != nil {
		return errs.Wrap(err, "create scheduler")
	}
	defer func() { _ = s.Shutdown(context.WithoutCancel(ctx)) }() // waits up to 5s for running jobs

	// Every run: a span "orders.expire", one log line, titen.run.duration, a fresh request ID.
	_, err = s.Every(time.Minute, "orders.expire", func(ctx context.Context) error {
		log.Add(ctx, log.Int("orders_expired", 12)) // lands on the run's canonical line

		return nil
	})
	if err != nil {
		return errs.Wrap(err, "schedule orders.expire")
	}

	s.Start()
	<-ctx.Done() // run jobs until SIGINT or SIGTERM

	return nil
}
```

## Documentation

- [Guide](https://jangkau-solusi-digital.github.io/titen/docs/packages/queue/cron/): schedules, defaults, telemetry,
  running on several replicas, testing and gotchas
- [API reference](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/queue/cron)
