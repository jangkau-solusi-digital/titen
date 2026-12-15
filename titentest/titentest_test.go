// titentest.New swaps the OTel globals and the base logger, so these tests are not parallel.
package titentest_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestNew(t *testing.T) {
	t.Run("given a nested failing run when captured then asserts its spans, metrics and logs", func(t *testing.T) {
		tt := titentest.New(t)

		_ = titen.Run(context.Background(), "orders.expire", func(ctx context.Context) error {
			log.Add(ctx, log.Str("order_id", "o_1"), log.Stringer("password", log.NewSecret("hunter2")))
			return titen.Run(ctx, "orders.expire.one", func(context.Context) error { return assert.AnError })
		}, titen.RunAttrs(attribute.String("batch", "b1")))

		outer := tt.Span("orders.expire").HasAttr("batch", "b1").IsError(true).HasKind(trace.SpanKindInternal)
		tt.Span("orders.expire.one").ChildOf(outer).IsError(true).HasEvent("exception").LacksAttr("batch")
		tt.NoSpan("unrelated")
		tt.Metric("titen.run.duration").Exists().HasCount(2)
		tt.Metric("titen.run.duration").Where("titen.run.name", "orders.expire.one").HasCount(1)
		tt.Logs().Has("order_id", "o_1").Has("run", "orders.expire").Lacks("hunter2")
		assert.Equal(t, "error", tt.Logs().Line("run finished")["level"])
		assert.Equal(t, "orders.expire", outer.Raw().Name())
		assert.Len(t, tt.SpansNamed("orders.expire.one"), 1)
	})

	t.Run("given a counter when recorded then reports its total and series", func(t *testing.T) {
		tt := titentest.New(t)
		c, err := otel.Meter("test").Int64Counter("test.calls")
		assert.NoError(t, err)

		c.Add(context.Background(), 2, metricAttr("a"))
		c.Add(context.Background(), 3, metricAttr("b"))

		m := tt.Metric("test.calls")
		assert.InDelta(t, 5, m.Total(), 1e-9)
		assert.Equal(t, 2, m.SeriesCount())
		assert.Len(t, m.Where("k", "a").Points(), 1)
	})

	t.Run("given a fresh test when nothing ran then starts empty", func(t *testing.T) {
		tt := titentest.New(t)

		assert.Empty(t, tt.Spans())
		assert.Empty(t, tt.Logs().Lines())
	})
}

func TestT_Reset(t *testing.T) {
	t.Run("given captured logs when Reset called then forgets them", func(t *testing.T) {
		tt := titentest.New(t)
		log.Info(context.Background(), "before")

		tt.Reset()

		assert.Empty(t, tt.Logs().Lines())
	})
}

func metricAttr(v string) metric.AddOption { return metric.WithAttributes(attribute.String("k", v)) }
