# db/sqlx

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/db/sqlx.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/db/sqlx)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![sqlx v1.4](https://img.shields.io/badge/sqlx-v1.4-336791?logo=postgresql)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

[jmoiron/sqlx](https://github.com/jmoiron/sqlx) on **one** pgx pool, traced and measured like `db/pgx`. Keep
writing `Get`, `Select` and `NamedExec`: every call gets a span named after what it does, and the same pool is there
for River or raw pgx when you need it.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/db/sqlx
```

## Quick start

```go
package main

import (
	"context"
	"os"

	"github.com/jangkau-solusi-digital/titen"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

type Order struct {
	ID     int64  `db:"id"`
	Status string `db:"status"`
}

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "order lookup failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: the pool binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return errs.Wrap(err, "connect to postgres")
	}
	defer func() { _ = titensqlx.Shutdown(context.WithoutCancel(ctx), db) }() // database, then pool

	var o Order

	// Span "SELECT orders", with db.query.text and the SQLSTATE on failure.
	err = db.GetContext(ctx, &o, "SELECT id, status FROM orders WHERE id = $1", 42)
	if err != nil {
		return errs.Wrap(err, "load order")
	}

	log.Info(ctx, "order loaded", log.Str("status", o.Status))

	return nil
}
```

## Documentation

- [Guide](https://jangkau-solusi-digital.github.io/titen/docs/packages/db/sqlx/): one pool with River, defaults, telemetry,
  shutdown and gotchas
- [API reference](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/db/sqlx)
