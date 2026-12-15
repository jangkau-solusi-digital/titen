---
title: Graceful shutdown
weight: 7
---

On SIGTERM, a titen service finishes the requests it has, then closes clients and pools, then flushes the last spans
and metrics. You get that order by building things in dependency order and deferring each shutdown right after:
deferred calls run in reverse, so telemetry, built first, shuts down last.

```mermaid
flowchart TD
    A["SIGTERM"] --> B["Server: /readyz returns 503,<br/>drains requests for 5 s + 25 s"]
    B --> C["Clients: wait for in-flight calls, 5 s"]
    C --> D["Databases and Redis: wait for busy connections, 5 s"]
    D --> E["Telemetry: flush, 5 s"]
```

{{< tabs >}}
{{< tab name="HTTP" >}}

```go
import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jangkau-solusi-digital/titen"
	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/http/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return err
	}
	defer tel.Shutdown(context.WithoutCancel(ctx)) // 4. flush telemetry

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer titenpgx.Shutdown(context.WithoutCancel(ctx), pool) // 3. close the pool

	payments := client.New(client.WithName("payments"))
	defer client.Shutdown(context.WithoutCancel(ctx), payments) // 2. finish outbound calls

	srv := server.New(newHandler(pool, payments))

	return srv.Run(ctx) // 1. on SIGTERM: fail /readyz, drain, return
}
```

{{< /tab >}}
{{< tab name="gRPC" >}}

```go
import (
	"context"
	"os"

	"github.com/jangkau-solusi-digital/titen"
	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
)

func run(ctx context.Context) error { // ctx from signal.NotifyContext, as in the HTTP tab
	tel, err := titen.Setup(ctx)
	if err != nil {
		return err
	}
	defer tel.Shutdown(context.WithoutCancel(ctx)) // 4. flush telemetry

	pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer titenpgx.Shutdown(context.WithoutCancel(ctx), pool) // 3. close the pool

	payments, err := grpcclient.New("dns:///payments:50051", grpcclient.WithName("payments"))
	if err != nil {
		return err
	}
	defer grpcclient.Shutdown(context.WithoutCancel(ctx), payments) // 2. finish outbound calls

	srv := grpcserver.New(grpcserver.WithReadinessCheck("postgres", pool.Ping))
	registerServices(srv, pool, payments)

	return srv.Run(ctx) // 1. on SIGTERM: fail /readyz, drain, return
}
```

{{< /tab >}}
{{< /tabs >}}

Each shutdown takes a context that isn't cancelled yet (`context.WithoutCancel(ctx)`): the signal already cancelled
`ctx`, and a cancelled context would skip the wait.

{{< callout type="warning" >}}
The worst case, 5 s + 25 s of drain plus three 5 s budgets, is 45 s: longer than Kubernetes' default 30 s grace
period, after which the pod is killed mid-flush. Set `terminationGracePeriodSeconds: 45`, or lower the budgets with
`TITEN_DRAIN_DELAY`, `TITEN_DRAIN_TIMEOUT` and `TITEN_SHUTDOWN_TIMEOUT`.
{{< /callout >}}

Normally only the server drain takes real time: the other steps return as soon as nothing is in flight. Each package
page's Shutdown section has the details, for example [`http/server`](../../packages/http/server) and
[`db/pgx`](../../packages/db/pgx).
