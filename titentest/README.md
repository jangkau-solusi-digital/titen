# titentest

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/titentest.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/titentest)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![License](https://img.shields.io/badge/license-MIT-blue)

Assert on the spans, metrics and log lines your code produces, right in your unit tests. `titentest.New(t)` swaps in
in-memory telemetry for the rest of the test and puts everything back when it ends, so you can check that a failure
is recorded, that a metric keeps its cardinality bounded, and that no password or personal data reaches a log line.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/titentest
```

## Quick start

```go
package orders_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestExpireOrder(t *testing.T) {
	tt := titentest.New(t)

	err := titen.Run(t.Context(), "orders.expire", func(ctx context.Context) error {
		log.Add(ctx, log.Str("order_id", "o_1"))
		return errors.New("lock timeout")
	})
	if err == nil {
		t.Fatal("want the run's error")
	}

	tt.Span("orders.expire").IsError(true).HasEvent("exception")
	tt.Metric("titen.run.duration").Where("titen.run.outcome", "error").HasCount(1)
	tt.Logs().Has("order_id", "o_1").Lacks("hunter2")
}
```

Tests that use titentest swap process-wide telemetry, so they can't call `t.Parallel()`.

## Documentation

- [Guide and reference](https://jangkau-solusi-digital.github.io/titen/docs/packages/core/titentest/)
- [API on pkg.go.dev](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/titentest)
