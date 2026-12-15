---
title: Getting started
weight: 2
---

This page takes you from an empty `main.go` to a service that exports traces, metrics and logs. It builds an orders
API on gin and Postgres; the gRPC version is one tab away at each step.

{{% steps %}}

### Install the modules

Add the core module and the integrations your service uses:

{{< tabs >}}

{{< tab name="HTTP with gin" >}}

```bash
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/http/server
go get github.com/jangkau-solusi-digital/titen/http/gin
go get github.com/jangkau-solusi-digital/titen/db/sqlx
```

{{< /tab >}}

{{< tab name="gRPC" >}}

```bash
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/grpc/server
go get github.com/jangkau-solusi-digital/titen/grpc/client
go get github.com/jangkau-solusi-digital/titen/db/sqlx
```

{{< /tab >}}

{{< /tabs >}}

### Set up telemetry, then build the rest

Call `titen.Setup` before you create anything else: clients, pools and servers bind to the telemetry providers when
they're constructed, so anything built earlier reports nowhere.

{{< tabs >}}

{{< tab name="HTTP with gin" >}}

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/jangkau-solusi-digital/titen"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Error(ctx, "orders stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx, titen.WithServiceName("orders"))
	if err != nil {
		return err
	}
	defer tel.Shutdown(context.WithoutCancel(ctx))

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL")) // traced queries, pool metrics
	if err != nil {
		return err
	}
	defer titensqlx.Shutdown(context.WithoutCancel(ctx), db)

	r := titengin.New()
	r.POST("/orders", createOrder(db))

	srv := server.New(r,
		server.WithReadinessCheck("postgres", titensqlx.Check(db)),
	)
	return srv.Run(ctx) // :8080, admin :9090, drains on SIGTERM
}
```

{{< /tab >}}

{{< tab name="gRPC" >}}

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/jangkau-solusi-digital/titen"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/log"

	orderspb "example.com/orders/gen/orders/v1"
	stockpb "example.com/orders/gen/stock/v1"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Error(ctx, "orders stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx, titen.WithServiceName("orders"))
	if err != nil {
		return err
	}
	defer tel.Shutdown(context.WithoutCancel(ctx))

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer titensqlx.Shutdown(context.WithoutCancel(ctx), db)

	stock, err := grpcclient.New("dns:///stock:50051", grpcclient.WithName("stock"))
	if err != nil {
		return err
	}
	defer grpcclient.Shutdown(context.WithoutCancel(ctx), stock)

	gs := grpcserver.New(
		grpcserver.WithReadinessCheck("postgres", titensqlx.Check(db)),
	)
	orderspb.RegisterOrdersServer(gs, &ordersService{
		db:    db,
		stock: stockpb.NewStockClient(stock),
	})
	return gs.Run(ctx) // :50051 with the health service, drains on SIGTERM
}
```

`orderspb` and `stockpb` stand for your own generated packages.

{{< /tab >}}

{{< /tabs >}}

### Write a handler

Handlers use the request context: `log.Add` puts fields on the request's single log line, and an `errs` error becomes
the right status code with a message that's safe to show the client.

```go
import (
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

func createOrder(db *sqlx.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			ItemID   string `json:"item_id" binding:"required"`
			Quantity int    `json:"quantity" binding:"required,min=1"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			_ = c.Error(errs.WrapAs(err, errs.InvalidArgument, "invalid order")) // 400
			return
		}
		log.Add(c.Request.Context(), log.Str("item_id", req.ItemID))

		id, err := insertOrder(c.Request.Context(), db, req.ItemID, req.Quantity)
		if err != nil {
			_ = c.Error(errs.Wrap(err, "insert order")) // 500 "internal error", details in the log
			return
		}
		c.JSON(201, gin.H{"id": id})
	}
}
```

See [errors](../guides/errors) for the codes and how each server answers them.

### Run it and see the telemetry

Point the standard OpenTelemetry variable at an OTLP endpoint: an OTel Collector, Grafana Alloy, or any backend that
accepts OTLP.

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318
export DATABASE_URL='postgres://orders:orders@localhost:5432/orders'
go run .
```

No collector yet? Run with `TITEN_ENV=local` instead: spans print to stdout and logs are pretty-printed. Without an
endpoint titen logs one warning and keeps running.

{{% /steps %}}

## A complete example

[`examples/orders`](https://github.com/jangkau-solusi-digital/titen/tree/main/examples/orders) is a runnable service
with a gin API, Postgres, Redis, Kafka, River, cron, an HTTP downstream and a gRPC stock service, all in one process.

## Next steps

{{< cards >}}
  {{< card link="../guides/configuration" title="Configuration" subtitle="Every environment variable titen reads." >}}
  {{< card link="../guides/defaults" title="Defaults" subtitle="What each module does with no options, and why." >}}
  {{< card link="../guides/shutdown" title="Graceful shutdown" subtitle="The order to close things in." >}}
  {{< card link="../guides/production-checklist" title="Production checklist"
    subtitle="What to check before the first deploy." >}}
{{< /cards >}}
