package kafka

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/otelx"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// ScopeName is the instrumentation scope of titen's Kafka spans and titen.kafka.* metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/queue/kafka"

// Client defaults. Every one is covered by a test that fails if it changes.
const (
	// DefaultBrokers is used when neither WithBrokers nor KAFKA_BROKERS is set.
	DefaultBrokers = "127.0.0.1:9092"

	// DefaultDialTimeout bounds opening a broker connection (franz-go's default is 10s).
	DefaultDialTimeout = 5 * time.Second

	// DefaultPingTimeout bounds the metadata check NewClient runs, when ctx has no sooner deadline.
	DefaultPingTimeout = 10 * time.Second

	// DefaultDeliveryTimeout bounds how long a record may wait in the producer, franz-go's own retries included
	// (franz-go's default is unlimited, so a down cluster would block ProduceSync forever).
	DefaultDeliveryTimeout = 30 * time.Second

	// DefaultShutdownTimeout bounds Shutdown: flush, final commit and leaving the group.
	DefaultShutdownTimeout = 5 * time.Second
)

// Consumer defaults.
const (
	// DefaultConcurrency is how many partitions are handled at once (records within a partition stay in order).
	DefaultConcurrency = 1

	// DefaultHandlerTimeout bounds one handler attempt.
	DefaultHandlerTimeout = 30 * time.Second

	// DefaultMaxPollRecords caps the records taken per poll.
	DefaultMaxPollRecords = 500
)

// Headers written on dead-lettered records, next to the original record's headers.
const (
	HeaderDLQTopic     = "titen-dlq-topic"
	HeaderDLQPartition = "titen-dlq-partition"
	HeaderDLQOffset    = "titen-dlq-offset"
	HeaderDLQError     = "titen-dlq-error"
	HeaderDLQAttempts  = "titen-dlq-attempts"
)

// RequestIDHeader is the record header that carries titen.RequestID between services: the same name the HTTP
// modules use, so one ID follows a request from the edge through every topic.
const RequestIDHeader = titen.RequestIDHeader

const (
	// maxTopics bounds per-topic producer breakers (and so the series of the breaker metrics); topics beyond it
	// get no breaker.
	maxTopics = 256

	// maxRequestIDLen bounds an incoming request ID.
	maxRequestIDLen = 128

	// maxDLQErrorLen truncates the error message written on a dead-lettered record.
	maxDLQErrorLen = 1024
)

// Values of the outcome attribute on metrics, span events and the canonical log line.
const (
	outcomeSuccess         = "success"
	outcomeError           = "error"
	outcomeRetried         = "retried"
	outcomeBudgetExhausted = "budget_exhausted"
	outcomeDeadline        = "deadline"
	outcomeDeadLettered    = "dead_lettered"
	outcomeSkipped         = "skipped"
	outcomeFailed          = "failed"
)

// Span events recorded on the caller's span (produce) or the record's span (consume).
const (
	eventProduceRetry    = "titen.kafka.produce.retry"
	eventProduceRejected = "titen.kafka.produce.breaker.rejected"
	eventConsumeRetry    = "titen.kafka.consume.retry"
)

var (
	// ErrCircuitOpen is returned (wrapped) when a circuit breaker rejects a record without sending it. It is
	// breaker.ErrOpen, so errors.Is works with either name.
	ErrCircuitOpen = breaker.ErrOpen

	// ErrClientClosed is returned for records produced after Shutdown began.
	ErrClientClosed = errors.New("kafka: client is shut down")

	// ErrNoConsumerGroup is returned by Consume when the client was built without WithConsumerGroup.
	ErrNoConsumerGroup = errors.New("kafka: client has no consumer group (use WithConsumerGroup)")
)

// breakerSpec describes a breaker: its name and settings, the attributes and gauge its state is recorded on, and an
// optional callback for every state change.
type breakerSpec struct {
	attrs    attribute.Set
	gauge    *otelx.Lazy[metric.Int64Gauge]
	onChange func(breaker.State) // nil for none
	name     string
	cfg      breaker.Config
}

// Client is a franz-go client with titen's defaults, telemetry and the produce helpers. Unwrap returns the
// *kgo.Client for anything else (admin requests, transactions, manual commits).
type Client struct {
	kc       *kgo.Client
	breakers *breaker.Set  // per topic; nil without WithProduceBreaker
	budget   *retry.Budget // nil without WithProduceRetry
	cfg      config
	inflight sync.WaitGroup // logical produces from Produce to their final promise, titen retries included
	once     sync.Once
	closed   atomic.Bool
}

// consumer is one running Consume call.
type consumer struct {
	c       *Client
	handler Handler
	breaker *breaker.Breaker   // nil without WithConsumeBreaker
	budget  *retry.Budget      // nil without WithConsumeRetry
	group   attribute.KeyValue // messaging.consumer.group.name, on every metric
	cfg     consumeConfig
}

// Handler handles one consumed record. Returning nil marks the record done (its offset is committed);
// returning an error retries it (WithConsumeRetry), then dead-letters it (WithDeadLetter), skips it
// (WithSkipFailed) or stops Consume. Wrap an error with Permanent to skip the retries.
type Handler func(ctx context.Context, r *kgo.Record) error

// Option configures NewClient.
type Option func(*config)

// ConsumeOption configures Consume.
type ConsumeOption func(*consumeConfig)

// config is the resolved NewClient configuration.
type config struct {
	produceRetry    *retry.Config   // nil: no titen-level produce retries (the default)
	produceBreaker  *breaker.Config // nil: no produce breaker (the default)
	clientID        string
	group           string
	brokers         []string
	topics          []string
	kgoOpts         []kgo.Opt
	dialTimeout     time.Duration
	deliveryTimeout time.Duration
	shutdownTimeout time.Duration
}

// consumeConfig is the resolved Consume configuration.
type consumeConfig struct {
	retry          *retry.Config   // nil: one attempt per record (the default)
	breaker        *breaker.Config // nil: no consume breaker (the default)
	deadLetter     string          // "": no dead-letter topic
	concurrency    int
	maxPollRecords int
	handlerTimeout time.Duration
	linked         bool
	skipFailed     bool
}
