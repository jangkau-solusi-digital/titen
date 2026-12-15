---
title: Logging
weight: 4
---

Every request, gRPC call, job and consumed message gets **one summary line** with its outcome, duration and IDs, so
you rarely need a log line of your own. When you do, it carries `trace_id` and `span_id` from the context, plus
`request_id` inside anything a titen server or consumer started.

```go
import (
	"context"

	"github.com/jangkau-solusi-digital/titen/log"
)

func checkout(ctx context.Context, order Order) error {
	ctx = log.With(ctx, log.Str("order_id", order.ID)) // every later line, and the summary line
	log.Info(ctx, "charging card", log.Str("psp", order.PSP))

	if err := charge(ctx, order); err != nil {
		return err // server.WriteErr puts it on the summary line, with code and stack
	}

	log.Add(ctx, log.Stringer("amount", order.Total)) // on the summary line only, from anywhere

	return nil
}
```

`log.Add` and `log.With` work from any goroutine and any depth of the call tree: the server, consumer or `titen.Run`
that started the work writes the collected fields once, when it ends.

| You want                                       | Use                                                      |
| ---------------------------------------------- | -------------------------------------------------------- |
| a fact about the request on its summary line   | `log.Add(ctx, ...)`                                      |
| a field on every line from here on             | `ctx = log.With(ctx, ...)`                               |
| a line of its own                              | `log.Info`, `log.Warn`, `log.Error(ctx, msg, fields...)` |
| a stack trace for an error not built by `errs` | `log.WithStack(err)` where it's created                  |

The [`log` package page](../../packages/core/log) covers typed fields, stack traces, the raw zerolog escape hatch and
`slog`.

## Secrets

Wrap anything sensitive in `log.Secret`. It prints as `[REDACTED]` in logs, `fmt`, JSON and `slog`, and still decodes
from a JSON request body:

```go
type Login struct {
	Email    string             `json:"email"`
	Password log.Secret[string] `json:"password"`
}
```

Integrations redact URLs, headers and SQL arguments by default. Body logging, on by default only in dev mode, redacts
keys such as `password`, `token` and `secret`.

Shipping the lines to Loki: see [Log shipping with Alloy](../../operations/log-shipping).
