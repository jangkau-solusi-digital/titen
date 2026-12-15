package titen_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

// fieldPrinter prints the given fields of each JSON log line, leaving out timestamps and trace IDs so the
// example output is stable.
type fieldPrinter []string

func (keys fieldPrinter) Write(p []byte) (int, error) {
	var line map[string]any
	if err := json.Unmarshal(p, &line); err != nil {
		return 0, err
	}

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if v, ok := line[k]; ok {
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
	}

	fmt.Println(strings.Join(parts, " "))

	return len(p), nil
}

func Example() {
	ctx := context.Background()

	tel, err := titen.Setup(ctx,
		titen.WithServiceName("orders"),
		titen.WithoutExporters(), // no collector in this example
		titen.WithoutRuntimeMetrics(),
		titen.WithLogWriter(fieldPrinter{"level", "service", "run", "expired"}),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	_ = titen.Run(ctx, "orders.expire", func(ctx context.Context) error {
		log.Add(ctx, log.Int("expired", 3))
		return nil
	})

	// Output: level=info service=orders run=orders.expire expired=3
}

func ExampleSetup() {
	ctx := context.Background()

	// OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_SERVICE_NAME, TITEN_ENV, ... are read from the environment;
	// options win over them.
	tel, err := titen.Setup(ctx,
		titen.WithServiceName("orders"),
		titen.WithVersion("1.4.2"),
		titen.WithSampling(titen.SamplingConfig{Ratio: 0.05}),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}

	// Shut down last, after servers, clients and pools, so their final spans are flushed.
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	// Build clients, pools and servers here, after Setup.
}

func ExampleRun() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"level", "run", "outcome", "error", "batch"}}))
	defer restore()

	err := titen.Run(context.Background(), "payments.settle", func(ctx context.Context) error {
		return errors.New("psp unavailable")
	},
		titen.RunAttrs(attribute.String("payments.batch_id", "b_42")), // span only: IDs are fine here
		titen.RunLogFields(log.Str("batch", "b_42")),
	)

	fmt.Println("returned:", err)

	// Output:
	// level=error run=payments.settle outcome=error error=psp unavailable batch=b_42
	// returned: psp unavailable
}

func ExampleRun_panic() {
	restore := log.Replace(log.New(log.Config{Writer: io.Discard}))
	defer restore()

	err := titen.Run(context.Background(), "orders.import", func(context.Context) error {
		var orders []string
		_ = orders[3] // a bug: index out of range

		return nil
	})

	var pe *titen.PanicError
	fmt.Println(errors.As(err, &pe), err)

	// Output: true panic: runtime error: index out of range [3] with length 0
}

func ExampleKeepTrace() {
	ctx := context.Background()

	// Keep this trace whatever happens next, e.g. for a request flagged for debugging.
	titen.KeepTrace(ctx)
}

func ExampleWithSampling() {
	ctx := context.Background()

	// Keep 5% of ordinary traces, and every trace slower than 500ms. Errors are always kept.
	tel, err := titen.Setup(ctx, titen.WithSampling(titen.SamplingConfig{
		Ratio:         0.05,
		SlowThreshold: 500 * time.Millisecond,
	}))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()
}

// A queue consumer has no server to set the request ID: take it from the message and put it in the context, so
// log lines and downstream calls carry it.
func ExampleWithRequestID() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"run", "order_id"}}))
	defer restore()

	headers := map[string]string{"x-request-id": "r_42"} // the consumed message's headers

	ctx := titen.WithRequestID(context.Background(), headers["x-request-id"])

	_ = titen.Run(ctx, "orders.created.consume", func(ctx context.Context) error {
		fmt.Println("request ID:", titen.RequestID(ctx))
		log.Add(ctx, log.Str("order_id", "o_1"))

		return nil
	}, titen.RunKind(trace.SpanKindConsumer))

	// Output:
	// request ID: r_42
	// run=orders.created.consume order_id=o_1
}

// Start scopes the span to the calling package; Fail records the error on the return line, so the tail sampler
// keeps the trace of a failed checkout.
func ExampleStart() {
	charge := func(context.Context, string) error { return errors.New("card declined") }

	checkout := func(ctx context.Context, orderID string) error {
		ctx, span := titen.Start(ctx, "Checkout")
		defer span.End()

		if err := charge(ctx, orderID); err != nil {
			return titen.Fail(span, errs.Wrap(err, "charge %s", orderID))
		}

		return nil
	}

	fmt.Println(checkout(context.Background(), "o_1"))
	// Output: charge o_1: card declined
}
