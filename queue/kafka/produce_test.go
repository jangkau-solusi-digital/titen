// Tests using titentest don't call t.Parallel: it swaps the global telemetry providers and logger. The integration
// cases need the local test broker and skip when it is unreachable.
package kafka

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestClient_ProduceSync(t *testing.T) {
	t.Run("given a traced request with an ID when producing then headers carry both and the span has no key or value", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		topic := newTopic(t, brokers, 1)
		c := newTestClient(t, brokers)
		ctx, span := tt.TracerProvider.Tracer("test").Start(context.Background(), "request")
		ctx = titen.WithRequestID(ctx, "req-123")
		r := &kgo.Record{Topic: topic, Key: []byte("user-42"), Value: []byte("secret-value")}

		err := c.ProduceSync(ctx, r).FirstErr()
		span.End()

		assert.NoError(t, err)
		assert.Equal(t, "req-123", headerValue(r, RequestIDHeader))
		assert.Contains(t, headerValue(r, "traceparent"), span.SpanContext().TraceID().String())
		pub := tt.Span(topic + " publish").HasKind(trace.SpanKindProducer).ChildOf(tt.Span("request"))
		for _, kv := range pub.Raw().Attributes() {
			assert.NotContains(t, kv.Value.String(), "secret-value", "attribute %s", kv.Key)
			assert.NotContains(t, kv.Value.String(), "user-42", "attribute %s", kv.Key)
		}
		tt.Metric("titen.kafka.produce.duration").Where("outcome", "success").Where("messaging.destination.name", topic).HasCount(1)
		tt.Metric("messaging.kafka.connects.count").Exists()
		assert.NoError(t, Check(c)(context.Background()))
	})

	t.Run("given a missing topic with retry and breaker when producing three times then the third fails fast on the open breaker", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		c := newTestClient(t, brokers,
			WithDeliveryTimeout(time.Second),
			WithProduceRetry(retry.Config{MaxAttempts: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}),
			WithProduceBreaker(breaker.Config{MinRequests: 2, OpenTimeout: time.Minute}))
		missing := uniqueName("missing")
		for range 2 {
			err := c.ProduceSync(context.Background(), &kgo.Record{Topic: missing, Value: []byte("v")}).FirstErr()
			assert.Error(t, err)
			assert.NotErrorIs(t, err, ErrCircuitOpen)
		}

		start := time.Now()
		err := c.ProduceSync(context.Background(), &kgo.Record{Topic: missing, Value: []byte("v")}).FirstErr()

		assert.ErrorIs(t, err, ErrCircuitOpen)
		assert.Less(t, time.Since(start), 50*time.Millisecond)
		tt.Metric("titen.kafka.produce.retry.attempts").Where("outcome", "retried").HasCount(2)
		tt.Metric("titen.kafka.produce.breaker.rejections").Where("messaging.destination.name", missing).HasCount(1)
		tt.Metric("titen.kafka.produce.breaker.state").Where("messaging.destination.name", missing).Exists()
		assert.Equal(t, missing, tt.Logs().Line("kafka produce retry")["topic"])
	})
}

func TestInjectRequestID(t *testing.T) {
	t.Parallel()

	type args struct {
		requestID string
		headers   []kgo.RecordHeader
	}
	tests := []struct {
		name        string
		args        args
		wantHeaders int
		wantID      string
	}{
		{
			name:        "given a record that already has a request ID when injecting then the upstream one is kept",
			args:        args{requestID: "mine", headers: []kgo.RecordHeader{{Key: RequestIDHeader, Value: []byte("upstream")}}},
			wantHeaders: 1,
			wantID:      "upstream",
		},
		{
			name: "given a context without a request ID when injecting then no header is added",
		},
		{
			name:        "given a context with a request ID when injecting then it is added",
			args:        args{requestID: "mine"},
			wantHeaders: 1,
			wantID:      "mine",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			if tt.args.requestID != "" {
				ctx = titen.WithRequestID(ctx, tt.args.requestID)
			}
			r := &kgo.Record{Headers: tt.args.headers}

			injectRequestID(ctx, r)

			assert.Len(t, r.Headers, tt.wantHeaders)
			assert.Equal(t, tt.wantID, headerValue(r, RequestIDHeader))
		})
	}
}

func TestShutdown(t *testing.T) {
	t.Parallel()

	t.Run("given a record in flight when shutting down then it is delivered first and later records are rejected", func(t *testing.T) {
		t.Parallel()

		brokers := testenv.KafkaBrokers(t)
		topic := newTopic(t, brokers, 1)
		c := newTestClient(t, brokers)
		var done []error
		c.Produce(context.Background(), &kgo.Record{Topic: topic, Value: []byte("in flight")},
			func(_ *kgo.Record, err error) { done = append(done, err) })

		err := Shutdown(context.Background(), c)

		assert.NoError(t, err)
		assert.Equal(t, []error{nil}, done)
		assert.ErrorIs(t, c.ProduceSync(context.Background(), &kgo.Record{Topic: topic, Value: []byte("late")}).FirstErr(), ErrClientClosed)
		assert.NoError(t, Shutdown(context.Background(), c))
	})

	t.Run("given a nil client when shutting down then it is a no-op", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, Shutdown(context.Background(), nil))
	})
}
