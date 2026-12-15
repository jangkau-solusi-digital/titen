// No t.Parallel: titentest swaps the global telemetry providers and logger. The cases need the local test broker and
// skip when it is unreachable.
package kafka

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

var errDown = errors.New("database down")

func TestConsume(t *testing.T) {
	t.Run("given no client when consuming then ErrNoConsumerGroup is returned", func(t *testing.T) {
		assert.ErrorIs(t, Consume(context.Background(), nil, nil), ErrNoConsumerGroup)
	})

	t.Run("given a client without a group when consuming then ErrNoConsumerGroup is returned", func(t *testing.T) {
		assert.ErrorIs(t, Consume(context.Background(), &Client{}, nil), ErrNoConsumerGroup)
	})

	t.Run("given a record produced in a traced request when consuming then the trace continues and the request ID is restored", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		topic := newTopic(t, brokers, 1)
		c := newTestClient(t, brokers, WithConsumerGroup(uniqueName("group"), topic))
		ctx, span := tt.TracerProvider.Tracer("test").Start(context.Background(), "request")
		ctx = titen.WithRequestID(ctx, "req-123")
		assert.NoError(t, c.ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte("user-42"), Value: []byte("secret-value")}).FirstErr())
		span.End()
		got := make(chan string, 1)

		run := startConsume(c, func(ctx context.Context, _ *kgo.Record) error {
			log.Add(ctx, log.Str("order_id", "o_1"))
			log.Info(ctx, "handled")
			got <- titen.RequestID(ctx)
			return nil
		})

		assert.Equal(t, "req-123", waitFor(t, got))
		assert.NoError(t, run.stop())
		proc := tt.Span("process "+topic).HasKind(trace.SpanKindConsumer).
			ChildOf(tt.Span(topic+" publish")).
			HasAttr("messaging.system", "kafka").HasAttr("messaging.destination.name", topic).
			HasAttr("messaging.kafka.offset", 0).HasAttr("titen.request.id", "req-123").IsError(false)
		assert.Equal(t, span.SpanContext().TraceID(), proc.Raw().SpanContext().TraceID())
		for _, kv := range proc.Raw().Attributes() {
			assert.NotContains(t, kv.Value.String(), "secret-value", "attribute %s", kv.Key)
			assert.NotContains(t, kv.Value.String(), "user-42", "attribute %s", kv.Key)
		}
		handled := tt.Logs().Line("handled")
		assert.Equal(t, "req-123", handled["request_id"])
		assert.Equal(t, proc.Raw().SpanContext().TraceID().String(), handled["trace_id"])
		canonical := tt.Logs().Line("run finished")
		assert.Equal(t, "info", canonical["level"])
		assert.Equal(t, topic, canonical["topic"])
		assert.InDelta(t, 0, canonical["offset"], 0)
		assert.Equal(t, keyHash([]byte("user-42")), canonical["key_hash"])
		assert.Equal(t, "o_1", canonical["order_id"])
		assert.Equal(t, "success", canonical["kafka_outcome"])
		tt.Logs().Lacks("secret-value").Lacks("user-42")
		tt.Metric("titen.kafka.consume.records").Where("outcome", "success").HasCount(1)
		tt.Metric("titen.kafka.consume.commits").Where("outcome", "success").Exists()
		tt.Metric("titen.kafka.consume.lag").Exists()
	})

	t.Run("given WithLinkedTrace when consuming then the record starts a new trace linked to the producer", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		topic := newTopic(t, brokers, 1)
		c := newTestClient(t, brokers, WithConsumerGroup(uniqueName("group"), topic))
		ctx, span := tt.TracerProvider.Tracer("test").Start(context.Background(), "request")
		produceValues(t, ctx, c, topic, "v")
		span.End()
		h := &recorder{}

		run := startConsume(c, h.handle, WithLinkedTrace())
		waitCalls(t, h, 1)

		assert.NoError(t, run.stop())
		proc := tt.Span("process " + topic).Raw()
		pub := tt.Span(topic + " publish").Raw()
		assert.NotEqual(t, pub.SpanContext().TraceID(), proc.SpanContext().TraceID())
		assert.False(t, proc.Parent().IsValid())
		if assert.Len(t, proc.Links(), 1) {
			assert.Equal(t, pub.SpanContext().SpanID(), proc.Links()[0].SpanContext.SpanID())
		}
	})

	t.Run("given a poison record with retries and a dead-letter topic when consuming then it is retried, dead-lettered and committed", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		topic, dlq := newTopic(t, brokers, 1), newTopic(t, brokers, 1)
		group := uniqueName("group")
		c := newTestClient(t, brokers, WithConsumerGroup(group, topic))
		produceValues(t, context.Background(), c, topic, "poison", "fine")
		h := &recorder{fail: failOn("poison", errDown)}

		run := startConsume(c, h.handle, WithDeadLetter(dlq),
			WithConsumeRetry(retry.Config{MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}))
		waitCalls(t, h, 4)

		assert.NoError(t, run.stop())
		_, values := h.seen()
		assert.Equal(t, []string{"poison", "poison", "poison", "fine"}, values)
		dead := readAll(t, brokers, dlq, 1)
		if assert.Len(t, dead, 1) {
			assert.Equal(t, "poison", string(dead[0].Value))
			assert.Equal(t, topic, headerValue(dead[0], HeaderDLQTopic))
			assert.Equal(t, "0", headerValue(dead[0], HeaderDLQOffset))
			assert.Equal(t, "3", headerValue(dead[0], HeaderDLQAttempts))
			assert.Equal(t, errDown.Error(), headerValue(dead[0], HeaderDLQError))
		}
		tt.Metric("titen.kafka.consume.retry.attempts").Where("outcome", "retried").HasCount(2)
		tt.Metric("titen.kafka.consume.records").Where("outcome", "dead_lettered").HasCount(1)
		tt.Metric("titen.kafka.consume.records").Where("outcome", "success").HasCount(1)
		tt.Span("process " + topic).IsError(true).HasEvent("titen.kafka.consume.retry")
		tt.Span(dlq + " publish")
		assert.NoError(t, Shutdown(context.Background(), c))
		assertNoRedelivery(t, brokers, group, topic)
	})

	t.Run("given a failing record without a dead-letter topic when consuming then Consume stops and the next member gets it again", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		topic := newTopic(t, brokers, 1)
		group := uniqueName("group")
		c := newTestClient(t, brokers, WithConsumerGroup(group, topic))
		produceValues(t, context.Background(), c, topic, "one", "two", "three")
		h := &recorder{fail: failOn("two", errDown)}

		err := startConsume(c, h.handle).wait(t, 30*time.Second)

		assert.ErrorIs(t, err, errDown)
		assert.ErrorContains(t, err, "offset 1")
		assert.NoError(t, Shutdown(context.Background(), c))
		_, values := h.seen()
		assert.Equal(t, []string{"one", "two"}, values)
		tt.Metric("titen.kafka.consume.records").Where("outcome", "failed").HasCount(1)
		c2 := newTestClient(t, brokers, WithConsumerGroup(group, topic))
		h2 := &recorder{}
		run := startConsume(c2, h2.handle)
		waitCalls(t, h2, 2)
		assert.NoError(t, run.stop())
		_, values = h2.seen()
		assert.Equal(t, []string{"two", "three"}, values)
	})

	t.Run("given WithSkipFailed and a panicking record when consuming then it is skipped and logged", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		topic := newTopic(t, brokers, 1)
		c := newTestClient(t, brokers, WithConsumerGroup(uniqueName("group"), topic))
		produceValues(t, context.Background(), c, topic, "bad", "good")
		h := &recorder{fail: func(r *kgo.Record, _ int) error {
			if string(r.Value) == "bad" {
				panic("boom")
			}
			return nil
		}}

		run := startConsume(c, h.handle, WithSkipFailed())
		waitCalls(t, h, 2)

		assert.NoError(t, run.stop())
		tt.Metric("titen.kafka.consume.records").Where("outcome", "skipped").HasCount(1)
		tt.Logs().Has("kafka_outcome", "skipped").Has("error", "panic: boom")
	})

	t.Run("given a consume breaker and a failing handler when consuming then the open breaker stops the handler and only handled records are committed", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		tt := titentest.New(t)
		topic := newTopic(t, brokers, 1)
		group := uniqueName("group")
		c := newTestClient(t, brokers, WithConsumerGroup(group, topic))
		values := make([]string, 20)
		for i := range values {
			values[i] = "v"
		}
		produceValues(t, context.Background(), c, topic, values...)
		h := &recorder{fail: func(*kgo.Record, int) error { return errDown }}

		run := startConsume(c, h.handle, WithSkipFailed(), WithConsumeBreaker(breaker.Config{MinRequests: 3, OpenTimeout: time.Minute}))
		waitCalls(t, h, 3)
		time.Sleep(500 * time.Millisecond)

		calls, _ := h.seen()
		assert.Equal(t, 3, calls)
		state := tt.Metric("titen.kafka.consume.breaker.state").Where("messaging.consumer.group.name", group).Exists()
		if assert.NotEmpty(t, state.Points()) {
			assert.InDelta(t, 2, state.Points()[0].Value, 0)
		}
		assert.NoError(t, run.stop())
		tt.Metric("titen.kafka.consume.records").Where("outcome", "skipped").HasCount(3)
		assert.Equal(t, int64(3), committedOffset(t, c, topic))
	})

	t.Run("given three partitions and three workers when consuming then each partition stays in order", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		titentest.New(t)
		topic := newTopic(t, brokers, 3)
		c := newTestClient(t, brokers, WithConsumerGroup(uniqueName("group"), topic))
		var recs []*kgo.Record
		for p := range int32(3) {
			for i := range 5 {
				recs = append(recs, &kgo.Record{Topic: topic, Partition: p, Value: []byte{byte('a' + p), byte('0' + i)}})
			}
		}
		manual := newTestClient(t, brokers, WithKgoOptions(kgo.RecordPartitioner(kgo.ManualPartitioner())))
		assert.NoError(t, manual.ProduceSync(context.Background(), recs...).FirstErr())
		h := &recorder{}

		run := startConsume(c, h.handle, WithConcurrency(3))
		waitCalls(t, h, 15)

		assert.NoError(t, run.stop())
		_, values := h.seen()
		last := map[byte]int{'a': -1, 'b': -1, 'c': -1}
		for _, v := range values {
			assert.Greater(t, int(v[1]-'0'), last[v[0]], "partition %c out of order: %v", v[0], values)
			last[v[0]] = int(v[1] - '0')
		}
	})

	t.Run("given handled records when shutting down then they are committed and not delivered again", func(t *testing.T) {
		brokers := testenv.KafkaBrokers(t)
		titentest.New(t)
		topic := newTopic(t, brokers, 1)
		group := uniqueName("group")
		c := newTestClient(t, brokers, WithConsumerGroup(group, topic))
		produceValues(t, context.Background(), c, topic, "1", "2", "3", "4", "5")
		h := &recorder{}

		run := startConsume(c, h.handle)
		waitCalls(t, h, 5)

		assert.NoError(t, run.stop())
		assert.NoError(t, Shutdown(context.Background(), c))
		assertNoRedelivery(t, brokers, group, topic)
	})
}

// failOn returns a recorder failure that fails every record whose value is value.
func failOn(value string, err error) func(*kgo.Record, int) error {
	return func(r *kgo.Record, _ int) error {
		if string(r.Value) == value {
			return err
		}
		return nil
	}
}

// waitFor returns the next value from ch, failing the test after a timeout.
func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()

	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatal("timed out")
		var zero T
		return zero
	}
}

// waitCalls waits until the handler was called at least n times.
func waitCalls(t *testing.T, h *recorder, n int) {
	t.Helper()

	assert.Eventually(t, func() bool {
		calls, _ := h.seen()
		return calls >= n
	}, 30*time.Second, 20*time.Millisecond)
}

// assertNoRedelivery joins group again after one more record and checks that only that new record arrives.
func assertNoRedelivery(t *testing.T, brokers []string, group, topic string) {
	t.Helper()

	c := newTestClient(t, brokers, WithConsumerGroup(group, topic))
	produceValues(t, context.Background(), c, topic, "after")

	h := &recorder{}
	run := startConsume(c, h.handle)
	waitCalls(t, h, 1)
	time.Sleep(300 * time.Millisecond)
	assert.NoError(t, run.stop())

	_, values := h.seen()
	assert.Equal(t, []string{"after"}, values)
}

// committedOffset is the group's committed offset for partition 0 of topic, as the client sees it.
func committedOffset(t *testing.T, c *Client, topic string) int64 {
	t.Helper()

	offsets := c.Unwrap().CommittedOffsets()
	assert.Contains(t, offsets, topic)

	return offsets[topic][0].Offset
}
