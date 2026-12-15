<p align="center">
  <img src="docs/static/images/banner.svg" alt="titen: a Go gopher inspecting a trace through a magnifying glass" width="800">
</p>

<!-- markdownlint-disable MD013 -->
<p align="center">
  <a href="https://pkg.go.dev/github.com/jangkau-solusi-digital/titen">
    <img src="https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen.svg" alt="Go Reference"></a>
  <a href="https://github.com/jangkau-solusi-digital/titen/actions/workflows/ci.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/jangkau-solusi-digital/titen/ci.yml?branch=main&label=CI&logo=githubactions&logoColor=white" alt="CI"></a>
  <a href="https://jangkau-solusi-digital.github.io/titen/">
    <img src="https://img.shields.io/badge/docs-jangkau--solusi--digital.github.io%2Ftiten-00ADD8" alt="Documentation"></a>
  <img src="https://img.shields.io/badge/go-1.27%2B-00ADD8?logo=go" alt="Go 1.27+">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT"></a>
</p>
<!-- markdownlint-enable MD013 -->

**titen** wires up traces, metrics and logs for your Go service, and ships the production defaults you'd otherwise
learn the hard way. Import a module, and your server, HTTP client and database are already timed out, retried,
rate limited, redacted and observable.

**Documentation: <https://jangkau-solusi-digital.github.io/titen/>**

## Why you'll like it

- 🔭 **One call to set up OpenTelemetry.** `titen.Setup` reads the standard `OTEL_*` variables. No collector yet? It
  still works.
- 🎯 **Keeps the traces that matter.** In-process tail sampling keeps every error, every slow request and 10% of the
  rest. No extra infrastructure.
- 🛡️ **Safe defaults everywhere.** Slowloris-proof servers, load shedding, retries that never resend a payment,
  circuit breakers, and no secrets or SQL arguments in your traces.
- 🪵 **One log line per request**, with the request ID, the trace ID and every field you added along the way.
- 🧩 **Pay only for what you import.** Each integration is its own Go module.
- 🧪 **Testable telemetry.** `titentest` lets a unit test assert spans, metrics and logs.

## Quick start

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/http/server
go get github.com/jangkau-solusi-digital/titen/http/gin
```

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

	r := titengin.New() // build it after Setup: it binds to the telemetry providers
	r.GET("/orders/:id", func(c *gin.Context) {
		log.Add(c.Request.Context(), log.Str("order_id", c.Param("id"))) // lands on the request's log line
		c.JSON(http.StatusOK, gin.H{"id": c.Param("id")})
	})

	return server.New(r).Run(ctx) // :8080, admin :9090, drains on SIGTERM
}
```

```sh
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 go run .
```

The [getting started guide](https://jangkau-solusi-digital.github.io/titen/docs/getting-started/) adds a database,
an HTTP client and gRPC. [`examples/orders`](examples/orders) is a complete, runnable service.

## Modules

| Area       | Modules                                                                                            |
| ---------- | -------------------------------------------------------------------------------------------------- |
| core       | `titen` (Setup, tail sampling, `Run`, request IDs) with [`log`](log), [`errs`](errs), [`group`](group) |
| http       | [`server`](http/server) · [`client`](http/client) · [`gin`](http/gin)                               |
| grpc       | [`server`](grpc/server) · [`client`](grpc/client)                                                  |
| db         | [`pgx`](db/pgx) · [`sqlx`](db/sqlx) · [`redis`](db/redis)                                          |
| queue      | [`kafka`](queue/kafka) · [`river`](queue/river) · [`cron`](queue/cron)                             |
| resilience | [`ratelimit`](resilience/ratelimit) · [`retry`](resilience/retry) · [`breaker`](resilience/breaker) |
| testing    | [`titentest`](titentest)                                                                           |

Every module's defaults, options and telemetry are documented on its
[package page](https://jangkau-solusi-digital.github.io/titen/docs/packages/).

## Contributing

Everything runs in Docker through the Makefile, so you only need Docker and make. `make` lists the commands and
`make check` runs every gate CI runs. Read [CONTRIBUTING.md](CONTRIBUTING.md) before your first pull request, and
report vulnerabilities privately as the [security policy](.github/SECURITY.md) describes.

## License

[MIT](LICENSE). Made by [Jangkau Solusi Digital](https://github.com/jangkau-solusi-digital).

The Go gopher was designed by [Renée French](https://reneefrench.blogspot.com/) and is licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The titen gopher is an original drawing in the style of
[egonelbre/gophers](https://github.com/egonelbre/gophers).
