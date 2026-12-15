# grpc/server

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/grpc/server.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/grpc/server)
![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8?logo=go)
![Status: pre-release](https://img.shields.io/badge/status-pre--release-orange)
![License](https://img.shields.io/badge/license-MIT-blue)

A production-ready gRPC server in one line. Register your services and you get Kubernetes-friendly keepalive and
connection-age settings, panic recovery, request IDs, OpenTelemetry spans and metrics, one log line per call, load
shedding, the standard health service driven by your readiness checks, a private admin port and a graceful drain.
Zero options is safe to ship.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/grpc/server
```

## Quick start

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/log"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "grpc server stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	srv := grpcserver.New()
	// orderspb.RegisterOrdersServer(srv, &ordersService{}) // register your services before Run

	return srv.Run(ctx) // :50051 + admin :9090 until SIGTERM, then drains
}
```

Call `titen.Setup` before `grpcserver.New`: the OpenTelemetry stats handler binds to the providers when the server is
built.

## Documentation

- [Guide and reference](https://jangkau-solusi-digital.github.io/titen/docs/packages/grpc/server/)
- [API on pkg.go.dev](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/grpc/server)
