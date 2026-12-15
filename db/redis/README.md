# db/redis

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/db/redis.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/db/redis)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![go-redis v9](https://img.shields.io/badge/go--redis-v9-DC382D?logo=redis)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

A [go-redis](https://github.com/redis/go-redis) client for Redis or Valkey that is traced, measured and safe by
default, plus a distributed rate limiter that every replica of your service shares. You get a plain
`*redis.Client`, so everything you know about go-redis still works.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/db/redis
```

## Quick start

```go
package main

import (
	"context"
	"os"
	"time"

	"github.com/jangkau-solusi-digital/titen"
	titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "otp store failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: the client binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	// REDIS_URL, or redis://127.0.0.1:6379/0
	rdb, err := titenredis.NewClient(ctx, titenredis.WithName("cache"))
	if err != nil {
		return errs.Wrap(err, "connect to redis")
	}
	defer func() { _ = titenredis.Shutdown(context.WithoutCancel(ctx), rdb) }()

	// The span is named "set"; the OTP never reaches your traces.
	if err := rdb.Set(ctx, "otp:user-42", "493817", 5*time.Minute).Err(); err != nil {
		return errs.Wrap(err, "store otp")
	}

	return nil
}
```

## Documentation

- [Guide](https://jangkau-solusi-digital.github.io/titen/docs/packages/db/redis/): defaults, telemetry, rate limiting,
  shutdown and gotchas
- [API reference](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/db/redis)
