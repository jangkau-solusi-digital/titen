# http/server

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/http/server.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/http/server)
![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8?logo=go)
![Status: pre-release](https://img.shields.io/badge/status-pre--release-orange)
![License](https://img.shields.io/badge/license-MIT-blue)

A production-ready `net/http` server in one line. Wrap any handler and you get hardened timeouts, panic recovery,
request IDs, OpenTelemetry spans and metrics, one log line per request, security headers, load shedding, a private
admin port and a graceful drain. Zero options is safe to ship.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/http/server
```

## Quick start

```go
package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "server stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		log.Add(r.Context(), log.Str("order_id", r.PathValue("id"))) // on the request's log line
		server.WriteResponse(w, http.StatusOK, server.Response{Message: "ok"})
	})

	srv := server.New(mux,
		server.WithReadinessCheck("db", func(context.Context) error {
			return nil // ping your database here
		}),
	)

	return srv.Run(ctx) // :8080 + admin :9090 until SIGTERM, then drains
}
```

## Documentation

- [Guide and API on the titen docs site](https://jangkau-solusi-digital.github.io/titen/docs/packages/http/server/)
- [Reference on pkg.go.dev](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/http/server)
