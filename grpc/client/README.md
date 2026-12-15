# grpc/client

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/grpc/client.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/grpc/client)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![gRPC](https://img.shields.io/badge/grpc--go-1.83-244c5a?logo=grpc)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

Outbound gRPC that's ready for production the moment you create it: a connection your generated clients take as is,
with timeouts, safe retries, a circuit breaker, round-robin load balancing, request ID forwarding and OpenTelemetry
spans and metrics. No options needed, except `WithInsecure()` for plaintext.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/grpc/client
```

## Quick start

```go
package main

import (
	"context"
	"os"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
	"github.com/jangkau-solusi-digital/titen/log"
)

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "orders health check failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	conn, err := grpcclient.New("dns:///orders-headless.default.svc.cluster.local:50051",
		grpcclient.WithName("orders"),
		grpcclient.WithInsecure(), // in-cluster plaintext; the default is TLS
	)
	if err != nil {
		return errs.Wrap(err, "dial orders")
	}
	defer func() { _ = grpcclient.Shutdown(context.WithoutCancel(ctx), conn) }()

	health := healthpb.NewHealthClient(conn) // generated clients take the *Conn as is

	res, err := health.Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		return errs.Wrap(err, "check orders health")
	}

	log.Info(ctx, "orders health", log.Str("status", res.GetStatus().String()))

	return nil
}
```

Build one connection per downstream after `titen.Setup` and keep it: the breaker, the retry budget and the HTTP/2
connections live inside it.

## Documentation

- [Guide and reference](https://jangkau-solusi-digital.github.io/titen/docs/packages/grpc/client/)
- [API on pkg.go.dev](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/grpc/client)
