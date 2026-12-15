---
title: titen
layout: hextra-home
description: Production defaults and OpenTelemetry for Go services, in one import.
---

<!-- markdownlint-disable MD013 MD033 -- the landing page is laid out in HTML; its classes live in assets/css/custom.css -->
<div class="tl-home">

<section class="tl-hero">
  <img class="tl-hero-logo" src="images/logo.svg" alt="" width="112" height="112" />
  <h1 class="tl-hero-title">Production-ready Go services,<br />observable from the first request</h1>
  <p class="tl-hero-lead">
    titen sets up OpenTelemetry traces, metrics and logs in one call, and gives you servers, clients, databases and
    queues that are already timed out, retried, rate limited and redacted.
  </p>
  <div class="tl-hero-actions">
    <a class="tl-button tl-button-primary" href="docs/getting-started/">Get started</a>
    <a class="tl-button" href="docs/">Read the docs</a>
  </div>
  <code class="tl-install">go get github.com/jangkau-solusi-digital/titen</code>
</section>

<section class="tl-section">
  <h2 class="tl-section-title">Write the handler. The telemetry is already there.</h2>
  <p class="tl-section-lead">A gin API on Postgres, set up the way you'd ship it. Every request below comes out traced, measured and logged.</p>
  <div class="tl-showcase">
    <div class="tl-showcase-code">

```go
import (
	"context"
	"os"

	"github.com/jangkau-solusi-digital/titen"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/server"
)

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx, titen.WithServiceName("orders"))
	if err != nil {
		return err
	}
	defer tel.Shutdown(context.WithoutCancel(ctx))

	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}

	r := titengin.New()
	r.POST("/orders", createOrder(db))

	srv := server.New(r,
		server.WithReadinessCheck("postgres", titensqlx.Check(db)),
	)
	return srv.Run(ctx)
}
```

</div>
    <div class="tl-showcase-output">
      <div class="tl-panel">
        <div class="tl-panel-title"><span class="tl-dot tl-traces"></span>Trace, kept by the tail sampler</div>
        <div class="tl-waterfall" role="img" aria-label="A trace of POST /orders with a SELECT, a pricing call and an INSERT">
          <div class="tl-row"><span class="tl-row-name">POST /orders</span><span class="tl-track"><span class="tl-bar" style="--start:0%;--width:100%"></span></span><span class="tl-row-time">38 ms</span></div>
          <div class="tl-row tl-row-child"><span class="tl-row-name">SELECT orders</span><span class="tl-track"><span class="tl-bar tl-bar-db" style="--start:4%;--width:14%"></span></span><span class="tl-row-time">5 ms</span></div>
          <div class="tl-row tl-row-child"><span class="tl-row-name">GET pricing</span><span class="tl-track"><span class="tl-bar tl-bar-http" style="--start:20%;--width:52%"></span></span><span class="tl-row-time">20 ms</span></div>
          <div class="tl-row tl-row-child"><span class="tl-row-name">INSERT orders</span><span class="tl-track"><span class="tl-bar tl-bar-db" style="--start:76%;--width:18%"></span></span><span class="tl-row-time">7 ms</span></div>
        </div>
      </div>
      <div class="tl-panel">
        <div class="tl-panel-title"><span class="tl-dot tl-logs"></span>One log line per request</div>
        <pre class="tl-log"><code>{"level":"info","message":"request",
 "method":"POST","route":"/orders",
 "status":201,"duration_ms":38.2,
 "request_id":"0199c6f2-6b1e-7c3a-…",
 "trace_id":"4bf92f3577b34da6…",
 "order_id":"o_42"}</code></pre>
      </div>
      <div class="tl-panel">
        <div class="tl-panel-title"><span class="tl-dot tl-metrics"></span>Metrics, named by OpenTelemetry semantic conventions</div>
        <ul class="tl-metric-list">
          <li><code>http.server.request.duration</code></li>
          <li><code>db.client.operation.duration</code></li>
          <li><code>go.memory.used</code> and container CPU and memory</li>
        </ul>
      </div>
    </div>
  </div>
</section>

<section class="tl-section">
  <h2 class="tl-section-title">Defaults you'd otherwise learn in an incident</h2>
  <p class="tl-section-lead">Zero options is safe to ship. Every default has a reason in the package docs and a test that fails if it changes.</p>
  <div class="tl-defaults">
    <div class="tl-default"><b>2 s</b><span>to send request headers, so slowloris clients can't hold connections</span></div>
    <div class="tl-default"><b>1 MiB</b><span>request body limit, so one request can't take the service's memory</span></div>
    <div class="tl-default"><b>10 s</b><span>request deadline, below the server timeouts, so handlers see it first</span></div>
    <div class="tl-default"><b>5 s + 25 s</b><span>drain on shutdown: load balancers stop routing, then in-flight work finishes</span></div>
    <div class="tl-default"><b>0</b><span>retries of a POST without an idempotency key: clients retry only what is safe to send twice</span></div>
    <div class="tl-default"><b>0</b><span>SQL arguments, tokens or passwords in your spans and logs</span></div>
  </div>
</section>

<section class="tl-section">
  <h2 class="tl-section-title">Import only what you use</h2>
  <p class="tl-section-lead">Each integration is its own Go module, so a service downloads only the libraries it imports.</p>
  <div class="tl-modules">
    <a class="tl-module" href="docs/packages/core/titen/"><b>core</b><span>titen · log · errs · group</span><small>Setup, tail sampling, logging, coded errors</small></a>
    <a class="tl-module" href="docs/packages/http/server/"><b>http</b><span>server · client · gin</span><small>net/http and gin, hardened</small></a>
    <a class="tl-module" href="docs/packages/grpc/server/"><b>grpc</b><span>server · client</span><small>health service, safe retries, breaker</small></a>
    <a class="tl-module" href="docs/packages/db/pgx/"><b>db</b><span>pgx · sqlx · redis</span><small>traced queries, pool metrics</small></a>
    <a class="tl-module" href="docs/packages/queue/kafka/"><b>queue</b><span>kafka · river · cron</span><small>request ID and trace across messages and jobs</small></a>
    <a class="tl-module" href="docs/packages/resilience/retry/"><b>resilience</b><span>ratelimit · retry · breaker</span><small>the pieces the integrations share</small></a>
  </div>
</section>

<section class="tl-cta">
  <h2 class="tl-section-title">Ready in five minutes</h2>
  <p class="tl-section-lead">Set up telemetry, wrap your handler, and point <code>OTEL_EXPORTER_OTLP_ENDPOINT</code> at your collector.</p>
  <div class="tl-hero-actions">
    <a class="tl-button tl-button-primary" href="docs/getting-started/">Get started</a>
    <a class="tl-button" href="https://github.com/jangkau-solusi-digital/titen">View on GitHub</a>
  </div>
</section>

</div>
