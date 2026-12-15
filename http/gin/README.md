# http/gin

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/http/gin.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/http/gin)
![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8?logo=go)
![gin v1.12](https://img.shields.io/badge/gin-v1.12-00ADD8?logo=gin)
![Status: pre-release](https://img.shields.io/badge/status-pre--release-orange)
![License](https://img.shields.io/badge/license-MIT-blue)

A gin engine with titen's protections and telemetry already wired in. Serve it with `http/server` and every request
gets one span and one log line named after the route template, strict JSON, validation that actually runs, a client
IP that can't be spoofed, security headers, load shedding and a graceful drain. The package name is `titengin`.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/http/gin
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

	"github.com/gin-gonic/gin"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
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

	opts := []server.Option{server.WithTrustedProxies("10.0.0.0/8")}

	r := titengin.New(opts...)
	r.GET("/orders/:id", func(c *gin.Context) {
		log.Add(c, log.Str("order_id", c.Param("id"))) // on the request's log line
		c.JSON(http.StatusOK, gin.H{"id": c.Param("id")})
	})

	return server.New(r, opts...).Run(ctx) // :8080 + admin :9090 until SIGTERM
}
```

## Documentation

- [Guide and API on the titen docs site](https://jangkau-solusi-digital.github.io/titen/docs/packages/http/gin/)
- [Reference on pkg.go.dev](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/http/gin)
