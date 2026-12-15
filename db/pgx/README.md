# db/pgx

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/db/pgx.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/db/pgx)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![pgx v5](https://img.shields.io/badge/pgx-v5.11-336791?logo=postgresql)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

A pgx v5 connection pool that's traced, measured and sanely configured the moment you create it. Every query gets
a span named after what it does (`SELECT orders`), pool saturation shows up as metrics, and slow queries get a log
line. SQL literals and query arguments stay out of your telemetry unless you ask.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/db/pgx
```

## Quick start

```go
package main

import (
	"context"
	"os"

	"github.com/jangkau-solusi-digital/titen"
	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "orders report failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: the pool binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return errs.Wrap(err, "connect to postgres")
	}
	// Bounded, unlike pool.Close: a leaked connection can't hang the process.
	defer func() { _ = titenpgx.Shutdown(context.WithoutCancel(ctx), pool) }()

	var total int64

	err = pool.QueryRow(ctx,
		"SELECT coalesce(sum(amount), 0) FROM orders WHERE user_id = $1",
		42,
	).Scan(&total) // span "SELECT orders"
	if err != nil {
		return errs.Wrap(err, "sum orders")
	}

	log.Info(ctx, "orders summed", log.Int64("total", total))

	return nil
}
```

## Documentation

- [Guide](https://jangkau-solusi-digital.github.io/titen/docs/packages/db/pgx/): configuration, defaults, telemetry,
  shutdown and gotchas
- [API reference](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/db/pgx)
