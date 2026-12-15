# http/client

[![Go Reference](https://pkg.go.dev/badge/github.com/jangkau-solusi-digital/titen/http/client.svg)](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/http/client)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-semconv%201.43-425CC7?logo=opentelemetry)
![License](https://img.shields.io/badge/license-MIT-blue)

Outbound HTTP that's ready for production the moment you create it. You get a plain `*http.Client` (or an
`http.RoundTripper` for third-party SDKs) with timeouts, retries, a per-host circuit breaker, optional rate limiting
and request coalescing, a response size limit, OpenTelemetry spans and metrics, and logs with secrets redacted. No
options needed.

## Install

```sh
go get github.com/jangkau-solusi-digital/titen
go get github.com/jangkau-solusi-digital/titen/http/client
```

## Quick start

```go
package main

import (
	"context"
	"io"
	"net/http"
	"os"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/log"
)

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "charge lookup failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	hc := client.New(client.WithName("payments")) // one per downstream, reused for every call
	defer func() { _ = client.Shutdown(context.WithoutCancel(ctx), hc) }()

	// Names the span "GET /v1/charges/{id}" and groups metrics by url.template.
	ctx = client.WithRoute(ctx, "/v1/charges/{id}")
	req, err := http.NewRequestWithContext(ctx,
		http.MethodGet,
		"https://payments.example.com/v1/charges/ch_1",
		nil,
	)
	if err != nil {
		return errs.Wrap(err, "build request")
	}

	resp, err := hc.Do(req)
	if err != nil {
		return errs.Wrap(client.RedactError(err), "get charge") // the raw URL may carry secrets
	}
	defer resp.Body.Close()

	if err := client.CheckStatus(resp); err != nil { // a non-2xx becomes a *client.StatusError
		return errs.Wrap(err, "get charge")
	}

	charge, err := io.ReadAll(resp.Body)
	if err != nil {
		return errs.Wrap(err, "read charge")
	}
	log.Info(ctx, "charge loaded", log.Int("bytes", len(charge)))

	return nil
}
```

## Documentation

- [Guide and API on the titen docs site](https://jangkau-solusi-digital.github.io/titen/docs/packages/http/client/)
- [Reference on pkg.go.dev](https://pkg.go.dev/github.com/jangkau-solusi-digital/titen/http/client)
