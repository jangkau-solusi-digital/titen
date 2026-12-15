---
title: Testing your telemetry
weight: 8
---

A unit test can check that a handler produced the right span, metric and log line, and that a password never reached
any of them. [`titentest`](../../packages/core/titentest) swaps the global providers and the logger for in-memory ones,
no `titen.Setup` needed:

```go
import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestCreateOrder(t *testing.T) {
	tt := titentest.New(t)
	srv := httptest.NewServer(server.New(newMux()).Handler())

	body := strings.NewReader(`{"sku":"sku_1","password":"hunter2"}`)
	resp, err := http.Post(srv.URL+"/orders", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	tt.Span("POST /orders").HasAttr("http.route", "/orders").IsError(false)
	tt.Metric("http.server.request.duration").HasCount(1)
	tt.Logs().Has("order_id", "o_1").Lacks("hunter2")
}
```

Build servers, clients and pools after `titentest.New`, like after `titen.Setup` in production: their instrumentation
binds to the providers when it's created.

{{< callout type="warning" >}}
`titentest.New` changes process-wide state (OTel providers and the base logger), so tests that use it can't call
`t.Parallel()`. Say why once, in the test file's package comment.
{{< /callout >}}

To check log lines without titentest, swap a logger in with `log.Replace(log.New(...))`; the
[`log` package page](../../packages/core/log) shows how.
