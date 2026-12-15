---
title: Errors
weight: 6
---

Return an error from a handler and titen answers the client with the right HTTP status or gRPC code, a message that's
safe to show, and puts the code and a stack trace on the log line and the span. The
[`errs`](../../packages/core/errs) package gives errors that code:

```go
import (
	"context"
	"database/sql"
	"errors"

	"github.com/jangkau-solusi-digital/titen/errs"
)

var ErrOrderNotFound = errs.Define(errs.NotFound, "order not found")

func (r *Repo) Get(ctx context.Context, id string) (Order, error) {
	o, err := r.load(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Order{}, errs.Wrap(ErrOrderNotFound, "load order %s", id) // keeps the code
	}
	if err != nil {
		return Order{}, errs.WrapAs(err, errs.Unavailable, "orders unavailable") // classify it
	}

	return o, nil
}
```

## What happens to it

{{< tabs >}}
{{< tab name="HTTP" >}}

Pass it to `server.WriteErr` ([`http/server`](../../packages/http/server)), or to `c.Error` in gin
([`http/gin`](../../packages/http/gin)):

```go
import (
	"net/http"

	"github.com/jangkau-solusi-digital/titen/http/server"
)

func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
	o, err := h.repo.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		server.WriteErr(w, r, err) // 404 "order not found", data.code NOT_FOUND
		return
	}

	server.WriteResponse(w, http.StatusOK, server.Response{Data: o})
}
```

{{< /tab >}}
{{< tab name="gRPC" >}}

Return it from the handler; [`grpc/server`](../../packages/grpc/server) turns it into a status on its own:

```go
import (
	"context"

	ordersv1 "example.com/orders/gen/orders/v1"
)

func (s *Service) GetOrder(
	ctx context.Context,
	req *ordersv1.GetOrderRequest,
) (*ordersv1.Order, error) {
	o, err := s.repo.Get(ctx, req.GetId())
	if err != nil {
		return nil, err // NOT_FOUND "order not found"
	}

	return toProto(o), nil
}
```

{{< /tab >}}
{{< /tabs >}}

Along the way:

- **Clients** see the code and the message given to `Define`, `New` or `WrapAs`, never the `Error()` text. Plain
  errors and `Internal`, `Unknown` or `DataLoss` answer `500 internal error` / `INTERNAL`.
- **Log lines** get `error`, `error_code` and a `stack` pointing where the error was created.
- **Spans** get `error.type`. Only server-side codes (`Internal`, `Unavailable`, ...) mark the span failed, so
  [tail sampling](../sampling) keeps real failures, not every 404.
- **Clients you call** keep it working across hops: the gRPC client turns a downstream's status back into a code that
  `errs.CodeOf` and `errs.HasCode` read. The HTTP client doesn't, on purpose: a downstream's 404 isn't necessarily
  yours, so classify it with `errs.FromHTTPStatus` where it matters.

{{< callout type="warning" >}}
The message given to `New`, `Define` or `WrapAs` is shown to clients. Keep hosts, SQL and other tenants' IDs out of it,
and put them in `errs.Wrap`'s context instead.
{{< /callout >}}

## Your own codes

Define a code on top of a canonical one, which decides the transport mapping:

```go
var CodeSoldOut = errs.MustCode("ORDER_SOLD_OUT",
	errs.FailedPrecondition,
	errs.WithHTTPStatus(http.StatusConflict),
)

func reserve(sku string, stock int) error {
	if stock == 0 {
		return errs.New(CodeSoldOut, "this item is sold out") // 409, data.code ORDER_SOLD_OUT
	}

	return nil
}
```

Over gRPC it travels as `FAILED_PRECONDITION` with an `ErrorInfo` whose reason is `ORDER_SOLD_OUT`, so
`errs.HasCode(err, CodeSoldOut)` is true in any service that declares the same code. The
[`errs` package page](../../packages/core/errs) has the full code table and the rules for naming codes.
