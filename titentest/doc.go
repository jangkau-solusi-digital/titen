// Package titentest captures telemetry in memory so your unit tests can check the spans, metrics and log
// lines your code produces, and prove that no password or personal data leaks into them.
//
// # Quick start
//
//	import (
//		"context"
//		"errors"
//		"testing"
//
//		"github.com/jangkau-solusi-digital/titen"
//		"github.com/jangkau-solusi-digital/titen/log"
//		"github.com/jangkau-solusi-digital/titen/titentest"
//	)
//
//	func TestExpireOrder(t *testing.T) {
//		tt := titentest.New(t)
//
//		err := titen.Run(t.Context(), "orders.expire", func(ctx context.Context) error {
//			log.Add(ctx, log.Str("order_id", "o_1"))
//			return errors.New("lock timeout")
//		})
//		if err == nil {
//			t.Fatal("want the run's error")
//		}
//
//		tt.Span("orders.expire").IsError(true).HasEvent("exception")
//		tt.Metric("titen.run.duration").Where("titen.run.outcome", "error").HasCount(1)
//		tt.Logs().Has("order_id", "o_1").Lacks("hunter2")
//	}
//
// Swap titen.Run for the handler or service you're testing: an HTTP handler through httptest, a gRPC server on a
// bufconn listener, a consumer fed one record.
//
// [New] installs in-memory telemetry for the rest of the test and puts the previous providers, propagator and
// logger back when the test ends. No titen.Setup needed.
//
// # Assertions
//
//   - Spans: [T.Span] returns the first ended span with a name (failing the test if none), [T.SpansNamed] and
//     [T.Spans] list them, [T.NoSpan] checks one never ended. [SpanAssert] checks attributes (HasAttr,
//     LacksAttr), status (IsError), events (HasEvent), kind (HasKind) and parentage (ChildOf).
//   - Metrics: [T.Metric] collects a metric by name; [MetricAssert] narrows data points with Where and checks
//     Exists, HasCount, Total and SeriesCount (handy for cardinality checks).
//   - Logs: [T.Logs] parses the captured JSON lines; [LogAssert] checks Has and Lacks and finds a Line by message.
//
// Every assertion reports through testing.TB, so failures point at your test with a readable message. Chain them:
// each assertion method returns its receiver.
//
// # Configuration
//
// There is nothing to configure: New takes only the test. When code under test wants a provider passed in
// rather than read from the globals, hand it [T.TracerProvider] or [T.MeterProvider].
//
// # Defaults
//
//   - Every span is sampled (AlwaysSample) and recorded when it ends, so a test never depends on the tail
//     sampler's luck.
//   - Metrics are read on demand by a manual reader when you call Metric, so there is no export interval to wait
//     for. The HTTP and RPC duration histograms get the same buckets as in production.
//   - The propagator is W3C Trace Context plus Baggage, the one titen.Setup installs.
//   - Logs are JSON at debug level, so a test sees every line, including the ones production filters out.
//
// # Gotchas
//
//   - OTel providers and the base logger are process globals: tests using titentest must not call t.Parallel.
//   - Spans and metrics are cumulative within a test; [T.Reset] only forgets captured logs. Compare counts before
//     and after instead.
//   - Build clients, pools and servers after New, like after titen.Setup in production: some instrumentation
//     reads the global providers at construction time.
//   - [LogAssert.Lacks] searches the raw output, so it also catches a secret inside a larger value.
package titentest
