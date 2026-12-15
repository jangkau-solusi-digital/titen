package titentest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// In a test, t is the *testing.T your test function receives.
func ExampleNew() {
	var t *testing.T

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

// Bounded cardinality: one series per route template and status, never per user or raw path.
func ExampleT_Metric() {
	var t *testing.T

	tt := titentest.New(t)

	// ... serve a few requests ...

	if n := tt.Metric("http.server.request.duration").SeriesCount(); n > 10 {
		t.Errorf("too many series: %d", n)
	}
}

// Parentage: the inner run's span is a child of the outer one.
func ExampleSpanAssert_ChildOf() {
	var t *testing.T

	tt := titentest.New(t)

	_ = titen.Run(t.Context(), "orders.expire", func(ctx context.Context) error {
		return titen.Run(ctx, "orders.load", func(context.Context) error { return nil })
	})

	tt.Span("orders.load").ChildOf(tt.Span("orders.expire"))
}

// Line finds the first log line with a message, to check fields Has can't express.
func ExampleLogAssert_Line() {
	var t *testing.T

	tt := titentest.New(t)

	log.Info(t.Context(), "order created", log.Str("order_id", "o_1"))

	if line := tt.Logs().Line("order created"); line["level"] != "info" {
		t.Errorf("level = %v", line["level"])
	}
}
