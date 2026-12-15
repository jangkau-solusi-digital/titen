package kafka_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/queue/kafka"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// order is the payload of the examples' records.
type order struct {
	ID string `json:"id"`
}

// A consumer service: telemetry first, then the client, then Consume until the process is told to stop.
func Example() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "consumer stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: kotel binds to its tracer and meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	// KAFKA_BROKERS, or 127.0.0.1:9092
	c, err := kafka.NewClient(ctx, kafka.WithConsumerGroup("billing", "orders.created"))
	if err != nil {
		return errs.Wrap(err, "connect to kafka")
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }()

	// Runs until SIGINT or SIGTERM, then finishes the records in flight and commits them.
	return kafka.Consume(ctx, c, func(ctx context.Context, r *kgo.Record) error {
		var o order
		if err := json.Unmarshal(r.Value, &o); err != nil {
			return kafka.Permanent(err) // never retried: straight to the dead-letter topic
		}

		log.Add(ctx, log.Str("order_id", o.ID)) // lands on the record's canonical log line

		return nil
	},
		kafka.WithConsumeRetry(retry.Config{}),     // 3 attempts, 100ms→2s full jitter
		kafka.WithDeadLetter("orders.created.dlq"), // then park the record and move on
	)
}

// NewClient pings a broker once, so a wrong address fails at startup.
func ExampleNewClient() {
	ctx := context.Background()

	// Default: KAFKA_BROKERS, or 127.0.0.1:9092.
	c, err := kafka.NewClient(ctx, kafka.WithBrokers("kafka-0:9092", "kafka-1:9092"))
	if err != nil {
		return
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }()

	_ = c.Unwrap() // the *kgo.Client, for admin requests, transactions, manual commits...
}

// ProduceSync waits for the broker's acknowledgement. In an HTTP handler, ctx already carries the request ID.
func ExampleClient_ProduceSync() {
	// In a handler, titen/http/server has already set the request ID.
	ctx := titen.WithRequestID(context.Background(), "req-123")

	c, err := kafka.NewClient(ctx)
	if err != nil {
		return
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }()

	// The record leaves with traceparent and X-Request-Id: req-123 headers.
	err = c.ProduceSync(ctx, &kgo.Record{
		Topic: "orders.created",
		Key:   []byte("ord_42"),
		Value: []byte(`{"id":"ord_42"}`),
	}).FirstErr()
	if errors.Is(err, kafka.ErrCircuitOpen) {
		fmt.Println("kafka is down, try later")
	}
}

// Produce returns at once and reports the result to the promise, from franz-go's goroutine.
func ExampleClient_Produce() {
	ctx := context.Background()

	c, err := kafka.NewClient(ctx)
	if err != nil {
		return
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }() // delivers what is in flight

	record := &kgo.Record{Topic: "audit", Value: []byte("login")}

	c.Produce(ctx, record, func(_ *kgo.Record, err error) {
		if err != nil {
			log.Error(ctx, "audit record lost", log.Err(err))
		}
	})
}

// The produce retry and breaker are opt-in layers on top of franz-go's own retries.
func ExampleWithProduceRetry() {
	ctx := context.Background()

	c, err := kafka.NewClient(ctx,
		// franz-go retries inside the 30s delivery timeout; titen produces the record again after that.
		kafka.WithProduceRetry(retry.Config{MaxAttempts: 2}),
		// Fail fast per topic while the cluster keeps timing out.
		kafka.WithProduceBreaker(breaker.Config{}),
	)
	if err != nil {
		return
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }()
}

// WithKgoOptions passes raw franz-go options, applied after titen's so they win: SASL, TLS, offsets.
func ExampleWithKgoOptions() {
	ctx := context.Background()

	c, err := kafka.NewClient(ctx,
		kafka.WithConsumerGroup("search-indexer", "products.updated"),
		// A new group starts at the latest offset instead of replaying the topic.
		kafka.WithKgoOptions(kgo.ConsumeResetOffset(kgo.NewOffset().AtEnd())),
	)
	if err != nil {
		return
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }()
}

// Permanent marks input that will never work: no retries, straight to the dead-letter topic, and the consume
// breaker doesn't count it.
func ExamplePermanent() {
	handler := func(ctx context.Context, r *kgo.Record) error {
		var o order
		if err := json.Unmarshal(r.Value, &o); err != nil {
			return kafka.Permanent(err)
		}

		return nil
	}

	err := handler(context.Background(), &kgo.Record{Value: []byte("not json")})
	fmt.Println(err != nil)
	// Output: true
}

// WithLinkedTrace starts a new trace per record, linked to the producer's span: for fan-outs where one request
// produces thousands of records and one trace would hold them all.
func ExampleWithLinkedTrace() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	c, err := kafka.NewClient(ctx, kafka.WithConsumerGroup("notifier", "campaign.recipients"))
	if err != nil {
		return
	}
	defer func() { _ = kafka.Shutdown(context.WithoutCancel(ctx), c) }()

	_ = kafka.Consume(ctx, c, func(context.Context, *kgo.Record) error { return nil },
		kafka.WithLinkedTrace(),
		kafka.WithSkipFailed(), // log, count and commit a failed record instead of stopping
	)
}

// Consume handles records of one partition in order; WithConcurrency handles several partitions at once.
func ExampleConsume() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c, err := kafka.NewClient(ctx, kafka.WithConsumerGroup("mailer", "users.signed_up"))
	if err != nil {
		return
	}

	err = kafka.Consume(ctx, c, func(ctx context.Context, r *kgo.Record) error {
		return nil // send the welcome mail; ctx carries the producer's trace and request ID
	},
		kafka.WithConcurrency(4),                 // 4 partitions at once, each in order
		kafka.WithHandlerTimeout(10*time.Second), // per attempt
		kafka.WithConsumeBreaker(breaker.Config{OpenTimeout: 15 * time.Second}),
	)
	if err != nil {
		log.Error(ctx, "consumer stopped", log.Err(err)) // a record failed, no dead-letter topic
	}

	_ = kafka.Shutdown(context.WithoutCancel(ctx), c)
}
