// Package titen makes a Go service observable with one call: OpenTelemetry traces and metrics, zerolog JSON
// logs with trace IDs, and production defaults you don't have to look up. Call Setup at startup, defer
// Shutdown, and every titen integration you import (HTTP server, HTTP client, Postgres, Redis, ...) shows up
// in your traces, dashboards and logs.
//
// The core module holds this package, [github.com/jangkau-solusi-digital/titen/log], [github.com/jangkau-solusi-digital/titen/errs] and
// [github.com/jangkau-solusi-digital/titen/group]. Integrations live in their own modules, so a service only downloads what it
// imports:
//
//   - HTTP: [github.com/jangkau-solusi-digital/titen/http/server], [github.com/jangkau-solusi-digital/titen/http/gin] (package titengin) and
//     [github.com/jangkau-solusi-digital/titen/http/client].
//   - gRPC: [github.com/jangkau-solusi-digital/titen/grpc/server] (package grpcserver) and
//     [github.com/jangkau-solusi-digital/titen/grpc/client] (package grpcclient).
//   - Databases: [github.com/jangkau-solusi-digital/titen/db/pgx] (titenpgx), [github.com/jangkau-solusi-digital/titen/db/sqlx] (titensqlx)
//     and [github.com/jangkau-solusi-digital/titen/db/redis] (titenredis).
//   - Queues and jobs: [github.com/jangkau-solusi-digital/titen/queue/kafka], [github.com/jangkau-solusi-digital/titen/queue/river]
//     (titenriver) and [github.com/jangkau-solusi-digital/titen/queue/cron].
//   - [github.com/jangkau-solusi-digital/titen/resilience] (retry, circuit breaker, rate limit) and, for tests,
//     [github.com/jangkau-solusi-digital/titen/titentest].
//
// # Quick start
//
// Setup comes first, and its Shutdown is deferred first so it runs last:
//
//	import (
//		"context"
//		"net/http"
//		"os"
//
//		"github.com/jangkau-solusi-digital/titen"
//		titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
//		"github.com/jangkau-solusi-digital/titen/http/server"
//	)
//
//	var version = "dev" // set at build time: -ldflags "-X main.version=1.4.2"
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx,
//			titen.WithServiceName("orders"),
//			titen.WithVersion(version),
//		)
//		if err != nil {
//			return err
//		}
//		defer tel.Shutdown(context.WithoutCancel(ctx)) // flushes spans and metrics, at most 5s
//
//		// Build pools, clients and servers after Setup: their instrumentation binds to the
//		// providers Setup installs.
//		pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
//		if err != nil {
//			return err
//		}
//		defer titenpgx.Shutdown(context.WithoutCancel(ctx), pool)
//
//		mux := http.NewServeMux()
//		mux.HandleFunc("GET /orders/{id}", getOrder(pool))
//
//		return server.New(mux).Run(ctx) // :8080 and admin :9090 until ctx is cancelled, then drains
//	}
//
// # What Setup gives you
//
//   - Resource: service.name, service.version, service.instance.id, deployment.environment.name, host,
//     process runtime and container attributes, plus anything in OTEL_RESOURCE_ATTRIBUTES.
//   - Propagation: W3C traceparent and baggage.
//   - Traces: OTLP (http/protobuf by default, gRPC with OTEL_EXPORTER_OTLP_PROTOCOL=grpc) behind titen's
//     tail sampler (see Sampling).
//   - Metrics: OTLP every 15s (OTEL_METRIC_EXPORT_INTERVAL, in milliseconds), exemplars, and runtime, process and
//     container metrics (see Runtime metrics). The HTTP and gRPC duration histograms (http.server.request.duration,
//     http.client.request.duration, rpc.server.call.duration, rpc.client.call.duration) share one bucket list: the
//     semconv boundaries plus 0.5ms, 1ms and 2.5ms below them. The semconv list starts at 5ms, so a fast internal
//     call would otherwise always read as about 5ms. It costs three more series per label set on those four
//     histograms (+18%).
//   - Logs: zerolog JSON on stdout with trace_id/span_id and the service name, and a stack trace on error lines,
//     installed as the base logger of package log.
//   - Dev mode (TITEN_ENV=local, dev or development): pretty console logs, and spans printed to stdout when no
//     OTLP endpoint is set.
//
// No collector around? Without OTEL_EXPORTER_OTLP_ENDPOINT (or the per-signal variables) logs still work, and
// spans and metrics just aren't exported: outside dev mode Setup logs one warning about it. Setup never fails
// because a collector is down.
//
// # Configuration
//
// Options win over environment variables. Besides the standard OTEL_* variables, titen reads:
//
//   - TITEN_ENV: deployment environment (default "production"; WithEnvironment).
//   - TITEN_SAMPLING: tail (default), ratio or collector (WithSampling).
//   - TITEN_SAMPLING_RATIO: share of ordinary traces kept at random (default 0.1).
//   - TITEN_SLOW_THRESHOLD: local root duration that always keeps a trace (default 1s).
//   - TITEN_LOG_LEVEL or LOG_LEVEL: minimum log level (default info; WithLogLevel).
//   - TITEN_LOG_STACK: stack traces on error log lines (default true; WithLogStack).
//   - TITEN_LOG_FORMAT: json or pretty (default pretty in dev mode, json elsewhere; WithLogFormat).
//   - TITEN_SHUTDOWN_TIMEOUT: bound on Telemetry.Shutdown (default 5s; WithShutdownTimeout).
//
// The service name comes from WithServiceName, else OTEL_SERVICE_NAME, else the binary's name.
//
// # Sampling
//
// Head sampling decides when a trace starts, so it can't know whether the work will fail or be slow. titen's
// default tail mode records every span, buffers it per trace, and decides when the local root span ends (the
// server span of a request, or the span of a [Run]). A trace is kept when:
//
//   - any of its spans has status Error or recorded an exception;
//   - its local root lasted at least the slow threshold (1s);
//   - its trace ID falls in the random ratio (10%), computed like OTel's TraceIDRatioBased sampler, so every
//     service makes the same choice for the same trace;
//   - [KeepTrace] was called, or an upstream service propagated the keep flag (trace state titen=k);
//   - a downstream titen server answered with the [KeepHeader] response header (the http/client module calls
//     KeepTrace for it).
//
// Buffers are bounded (1000 spans per trace, 10000 traces); beyond them traces are decided early or fall back
// to ratio sampling. Spans that end after their root follow the remembered decision for 10s. Metrics and logs
// are never sampled. TITEN_SAMPLING=ratio switches to plain parent-based ratio sampling, and
// TITEN_SAMPLING=collector exports everything for an OTel Collector or Grafana Alloy that does tail sampling.
// Decisions are counted in titen.sampler.traces{titen.sampler.decision, titen.sampler.reason}.
//
// Tail sampling costs about 2 µs more per trace than head sampling (a root and 4 child spans: 3.4 µs and 24
// allocations, against 1.1 µs and 10 for plain ratio sampling), and only the 10–15% of traces that are kept get
// exported.
//
// # Spans in your code
//
// [Start] starts a child span with a tracer scoped to the calling package, so there is no tracer to declare per
// package. [Fail] records an error on the span where you return it, and hands the error back:
//
//	func (s *Service) Checkout(ctx context.Context, id string) error {
//		ctx, span := titen.Start(ctx, "Checkout")
//		defer span.End()
//
//		if err := s.repo.Reserve(ctx, id); err != nil {
//			return titen.Fail(span, err)
//		}
//
//		return nil
//	}
//
// Fail goes on the return line on purpose. A deferred helper reading a named error result would also work, but it
// needs named results, and it records whatever err holds when the function returns, which is easy to get wrong
// once err is reused for cleanup. Fail records exactly the error you return, where you return it.
//
// Go's OpenTelemetry convention is one tracer per instrumentation scope, usually the package, so a trace shows
// which code produced each span. Start follows it without the boilerplate: it finds the calling package from the
// stack, caches it per call site, and adds code.function.name, code.file.path and code.line.number, so a span
// leads back to the line that started it. That costs about 0.35 µs and four allocations on top of a plain span
// (about 0.35 µs itself): noise next to the I/O a span usually wraps, but keep Start out of tight loops.
//
// Don't wrap a repository method that runs a single query: the pgx span already is that span, named after the
// query ("-- name: Order/Get" in the SQL), so you would name the same thing twice. Start a span only around
// several queries, such as a transaction, named after the business step.
//
// # Background work
//
// [Run] wraps a cron job, queue worker, consumer or startup step in a span, turns a panic into a
// [*PanicError], records titen.run.duration{titen.run.name, titen.run.outcome} and writes one summary line
// with every field added through log.Add or log.With along the way:
//
//	err := titen.Run(ctx, "orders.expire", func(ctx context.Context) error {
//		n, err := expireOrders(ctx)
//		log.Add(ctx, log.Int("expired", n))
//
//		return err
//	})
//
// The line is info on success (debug for nested or RunQuiet runs) and error on failure. A failed run's line
// has a stack field pointing where the error was created (errs.New, errs.Wrap, log.WithStack) or where the panic
// happened. A consumer passes RunKind(trace.SpanKindConsumer) and RunLinks to the producer's span; RunAttrs adds
// span attributes, RunLogFields fields on the summary line. To run many tasks at once, use package
// [github.com/jangkau-solusi-digital/titen/group].
//
// # Request IDs
//
// One ID should follow a request through every service it touches. The http/server and grpc/server modules store
// the incoming X-Request-Id (or a fresh UUIDv7) with [WithRequestID]; read it anywhere with [RequestID], and the
// HTTP and gRPC clients forward it downstream on their own:
//
//	id := titen.RequestID(ctx)
//
// Starting work outside a server, say a Kafka consumer that received an ID in a header? Put it in the context
// yourself with titen.WithRequestID(ctx, id), or titen.NewRequestID() when there is none. The kafka, river and cron
// modules already do.
//
// Both servers also answer with the trace ID ([TraceIDHeader], x-trace-id in gRPC metadata), so whoever holds a
// response can find its log lines and, when the trace was kept, its trace.
//
// # Errors
//
// Package [github.com/jangkau-solusi-digital/titen/errs] gives errors a code that maps to HTTP and gRPC, a client-safe message,
// wrapping that keeps the code, and one stack per chain. [Fail] reads it: error.type is the code's name, and only
// server-side codes (Internal, Unavailable, ...) mark the span failed, so the tail sampler keeps real failures
// rather than every 404. Log lines get error_code, and the servers answer from the code.
//
// # Runtime metrics
//
// Setup reports what you need to answer "is this pod about to be OOM-killed or throttled?" without cAdvisor.
// WithoutRuntimeMetrics turns all of it off.
//
//   - Go runtime (OTel contrib): go.memory.used, go.memory.limit (GOMEMLIMIT), go.memory.gc.goal,
//     go.memory.allocated, go.memory.allocations, go.goroutine.count, go.processor.limit, go.config.gogc.
//   - Go runtime (titen): titen.go.gc.cycles, titen.go.gc.cpu.time (CPU spent on GC; divide by process.cpu.time
//     for the GC share), titen.go.memory.heap.live and titen.go.memory.heap.objects.
//   - Latency histograms: go.schedule.duration (how long runnable goroutines waited for a CPU, the first thing
//     to rise under CPU throttling) and titen.go.gc.pause.duration (stop-the-world pauses), both with 15 buckets
//     from 10µs to 1s. The runtime keeps these itself, so they come from a metric producer: Setup adds
//     [RuntimeHistograms] to its OTLP reader, and readers you add with WithMetricReader need it passed in.
//   - Process (Linux): process.uptime, process.cpu.time{cpu.mode=user|system} and process.memory.usage (RSS).
//   - Container (Linux cgroup v2, or v1): titen.container.memory.limit, titen.container.memory.usage,
//     titen.container.memory.working_set (usage minus inactive page cache: what the OOM killer and kubelet
//     compare with the limit), titen.container.cpu.limit in cores, and the CFS throttling counters
//     titen.container.cpu.periods, titen.container.cpu.throttled.periods and titen.container.cpu.throttled.time.
//     A limit that isn't set isn't reported. They live under titen.* so they never mix with cAdvisor's
//     container_* series.
//
// Useful queries (Prometheus names):
//
//	# CPU use against the limit
//	rate(process_cpu_time_seconds_total[5m]) / titen_container_cpu_limit
//
//	# OOM headroom
//	titen_container_memory_working_set_bytes / titen_container_memory_limit_bytes
//
//	# share of CFS periods throttled
//	rate(titen_container_cpu_throttled_periods_total[5m])
//	  / rate(titen_container_cpu_periods_total[5m])
//
// # Shutdown
//
// Telemetry.Shutdown decides pending tail-sampled traces and flushes spans and metrics within the shutdown
// timeout. Call it last, after the server has drained and clients and pools are closed, so their final
// telemetry gets out, and pass a context that isn't cancelled yet (context.WithoutCancel(ctx)). Deferring it
// right after Setup gets that order for free.
//
// # Testing
//
// Use [github.com/jangkau-solusi-digital/titen/titentest] in unit tests: it swaps in in-memory providers and a captured
// logger, so you can assert spans, metrics and log lines without Setup. A program that needs the real Setup
// without a collector (a CLI, a smoke test) passes WithoutExporters.
//
// # Gotchas
//
//   - Create HTTP clients, database pools and servers after Setup: otelhttp, otelpgx and redisotel read the
//     global providers at construction time.
//   - Setup installs process globals (OTel providers, propagator, zerolog default logger). Call it once.
//   - Task and run names go on metrics: keep them constant ("orders.expire"), never per-item IDs.
package titen
