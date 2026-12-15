---
title: Spans in your code
weight: 5
---

Every integration already creates its spans: requests, calls, queries, jobs, messages. Add your own only for business
steps that span several of those, with `titen.Start` and `titen.Fail`:

```go
import (
	"context"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
)

func (s *Service) Checkout(ctx context.Context, id string) error {
	ctx, span := titen.Start(ctx, "Checkout") // scope = this package, found for you
	defer span.End()

	if err := s.repo.Reserve(ctx, id); err != nil {
		return titen.Fail(span, errs.Wrap(err, "reserve %s", id)) // records it, returns it
	}

	return nil
}
```

There's no tracer to declare per package: `titen.Start` uses the calling package as the instrumentation scope and
adds `code.function.name`, `code.file.path` and `code.line.number`. `titen.Fail` goes on the return line, so it
records exactly the error you return. Only server-side failures mark the span failed (see
[Tail sampling](../sampling)).

Don't wrap a repository method that runs a single query: the pgx span already is that span, named after the query
(`-- name: Order/Get` in the SQL). Start one around several queries, such as a transaction, and name it after the
business step.

## Work without a request

A job, a cron run, a consumer loop or a startup step has no server span around it. `titen.Run` gives it one:

```go
err := titen.Run(ctx, "orders.expire", func(ctx context.Context) error {
	n, err := s.repo.ExpireOrders(ctx)
	log.Add(ctx, log.Int("expired", n)) // lands on the run's summary line

	return err
})
```

You get a span (a new local root when `ctx` has none), panic recovery into a `*titen.PanicError`, a
`titen.run.duration` measurement by name and outcome, and one summary line. The cron, River and Kafka modules already
wrap each run, job and message this way. For several tasks at once, [`group`](../../packages/core/group) runs each one
through `titen.Run`.

{{< callout type="warning" >}}
Run names (and `group` task names) become the `titen.run.name` metric label. Keep them, and span names, constant
(`orders.expire`): an order ID in a name creates a new series per order. Put IDs in `log.Add` fields or span
attributes instead.
{{< /callout >}}
