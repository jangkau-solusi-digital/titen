// Testify, sub-tests. Run reads the global tracer and meter providers and logs through the base logger, which
// installGlobals swaps for the test, so these tests are not parallel. An internal test: it reads PanicError's
// fields.
package titen

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

func setupRunTest(t *testing.T) (*tracetest.SpanRecorder, *sdkmetric.ManualReader, *syncBuf) {
	t.Helper()

	return installGlobals(t)
}

func TestRun(t *testing.T) {
	t.Run("given a succeeding function when run then records a span, a success metric and an info line", func(t *testing.T) {
		rec, reader, buf := setupRunTest(t)

		err := Run(context.Background(), "orders.expire", func(ctx context.Context) error {
			log.Add(ctx, log.Int("expired", 3))
			return nil
		}, RunLogFields(log.Str("batch", "b1")))

		spans, lines := rec.Ended(), buf.lines(t)
		hist := findHistogram(t, reader, "titen.run.duration")
		outcome, _ := hist.DataPoints[0].Attributes.Value("titen.run.outcome")
		assert.NoError(t, err)
		assert.Len(t, spans, 1)
		assert.Equal(t, "orders.expire", spans[0].Name())
		assert.Equal(t, codes.Unset, spans[0].Status().Code)
		assert.Len(t, lines, 1)
		assert.Equal(t, "info", lines[0]["level"])
		assert.Equal(t, "orders.expire", lines[0]["run"])
		assert.Equal(t, "success", lines[0]["outcome"])
		assert.EqualValues(t, 3, lines[0]["expired"])
		assert.Equal(t, "b1", lines[0]["batch"])
		assert.Equal(t, spans[0].SpanContext().TraceID().String(), lines[0]["trace_id"])
		assert.Equal(t, "success", outcome.AsString())
	})

	t.Run("given a failing function when run then marks the span failed and logs an error line", func(t *testing.T) {
		rec, _, buf := setupRunTest(t)

		err := Run(context.Background(), "charge", func(context.Context) error { return assert.AnError })

		assert.ErrorIs(t, err, assert.AnError)
		assert.Equal(t, codes.Error, rec.Ended()[0].Status().Code)
		assert.Equal(t, "error", buf.lines(t)[0]["level"])
		assert.Equal(t, assert.AnError.Error(), buf.lines(t)[0]["error"])
	})

	t.Run("given an errs code when the run fails then marks the span failed and records error.type", func(t *testing.T) {
		rec, _, _ := setupRunTest(t)

		err := Run(context.Background(), "lookup", func(context.Context) error { return errs.New(errs.NotFound, "order not found") })

		assert.Error(t, err)
		assert.Equal(t, codes.Error, rec.Ended()[0].Status().Code)
		assert.Equal(t, "NOT_FOUND", attrMap(rec.Ended()[0])["error.type"])
	})

	t.Run("given a panicking function when run then returns a PanicError with one stack pointing at the panic", func(t *testing.T) {
		rec, _, buf := setupRunTest(t)

		err := Run(context.Background(), "boom", func(context.Context) error { panic("nil map") })

		var pe *PanicError
		stack, _ := buf.lines(t)[0]["stack"].(string)
		first, _, _ := strings.Cut(stack, "\n")
		assert.ErrorAs(t, err, &pe)
		assert.Equal(t, "nil map", pe.Value)
		assert.NotEmpty(t, pe.Stack)
		assert.Equal(t, codes.Error, rec.Ended()[0].Status().Code)
		assert.True(t, strings.HasPrefix(first, "titen.TestRun.func"), first)
		assert.Contains(t, first, "titen/run_test.go:")
		assert.Equal(t, 1, strings.Count(buf.raw(), `"stack"`))
		assert.Len(t, rec.Ended()[0].Events(), 1)
	})

	t.Run("given an error with an origin stack when run then the error line points where it was created", func(t *testing.T) {
		_, _, buf := setupRunTest(t)

		err := Run(context.Background(), "charge", func(context.Context) error { return chargeCard() })

		stack, _ := buf.lines(t)[0]["stack"].(string)
		assert.Error(t, err)
		assert.True(t, strings.HasPrefix(stack, "titen.chargeCard titen/run_test.go:"), stack)
	})

	t.Run("given nested runs when the inner one adds fields then they land on the outer line", func(t *testing.T) {
		_, _, buf := setupRunTest(t)

		err := Run(context.Background(), "outer", func(ctx context.Context) error {
			return Run(ctx, "inner", func(ctx context.Context) error {
				log.Add(ctx, log.Str("from_inner", "yes"))
				return nil
			})
		})

		outer, inner := linesByRun(t, buf)
		assert.NoError(t, err)
		assert.Equal(t, "yes", outer["from_inner"])
		assert.Equal(t, "debug", inner["level"])
	})

	t.Run("given RunQuiet when the run succeeds then logs only at debug", func(t *testing.T) {
		_, _, buf := setupRunTest(t)

		err := Run(context.Background(), "q", func(context.Context) error { return nil }, RunQuiet())

		assert.NoError(t, err)
		assert.Equal(t, "debug", buf.lines(t)[0]["level"])
	})
}

//go:noinline
func chargeCard() error { return log.WithStack(assert.AnError) }

func linesByRun(t *testing.T, buf *syncBuf) (outer, inner map[string]any) {
	t.Helper()

	for _, l := range buf.lines(t) {
		switch l["run"] {
		case "outer":
			outer = l
		case "inner":
			inner = l
		}
	}

	return outer, inner
}
