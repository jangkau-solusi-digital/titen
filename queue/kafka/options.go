package kafka

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// WithBrokers sets the seed brokers (default: KAFKA_BROKERS, comma-separated, else 127.0.0.1:9092).
func WithBrokers(addrs ...string) Option {
	return func(c *config) { c.brokers = addrs }
}

// WithClientID sets the Kafka client ID (default: the service name, from OTEL_SERVICE_NAME or the binary name).
func WithClientID(id string) Option {
	return func(c *config) { c.clientID = id }
}

// WithConsumerGroup makes the client a member of group, consuming topics. Consume needs it. Offsets are committed
// only for records your handler finished (at-least-once); a new group starts at the earliest offset.
func WithConsumerGroup(group string, topics ...string) Option {
	return func(c *config) {
		c.group = group
		c.topics = topics
	}
}

// WithDeliveryTimeout bounds how long a produced record may wait, franz-go's internal retries included (default
// 30s). After it the record fails with kgo.ErrRecordTimeout, which WithProduceRetry may retry.
func WithDeliveryTimeout(d time.Duration) Option {
	return func(c *config) { c.deliveryTimeout = d }
}

// WithDialTimeout bounds opening a broker connection (default 5s).
func WithDialTimeout(d time.Duration) Option {
	return func(c *config) { c.dialTimeout = d }
}

// WithKgoOptions appends raw franz-go options after titen's defaults, so they win. Use it for SASL, TLS, a
// transactional ID or anything titen has no option for.
func WithKgoOptions(opts ...kgo.Opt) Option {
	return func(c *config) { c.kgoOpts = append(c.kgoOpts, opts...) }
}

// WithProduceBreaker turns on a circuit breaker per topic for Produce and ProduceSync. While a topic's breaker is
// open, records fail at once with ErrCircuitOpen instead of piling up in the producer buffer. Zero fields of bc
// keep their defaults (see breaker.Config).
func WithProduceBreaker(bc breaker.Config) Option {
	return func(c *config) {
		bc = bc.WithDefaults()
		c.produceBreaker = &bc
	}
}

// WithProduceRetry re-produces records that failed with a retriable error after franz-go gave up on them (delivery
// timeout, retries exhausted, retriable broker errors), with full-jitter backoff and a retry budget. Zero fields
// of rc keep their defaults (see retry.Config); MaxRetryAfter is not used.
func WithProduceRetry(rc retry.Config) Option {
	return func(c *config) {
		rc = rc.WithDefaults()
		c.produceRetry = &rc
	}
}

// WithShutdownTimeout bounds Shutdown (default 5s). A sooner ctx deadline wins.
func WithShutdownTimeout(d time.Duration) Option {
	return func(c *config) { c.shutdownTimeout = d }
}

// WithConcurrency handles up to n partitions at once (default 1). Records of one partition are always handled in
// order, one at a time.
func WithConcurrency(n int) ConsumeOption {
	return func(c *consumeConfig) { c.concurrency = n }
}

// WithConsumeBreaker turns on a circuit breaker around the handler. While it is open, Consume pauses fetching and
// waits instead of burning through records (and your dead-letter topic) while a dependency is down. Zero fields of
// bc keep their defaults (see breaker.Config); keep OpenTimeout well under the group's rebalance timeout (60s).
func WithConsumeBreaker(bc breaker.Config) ConsumeOption {
	return func(c *consumeConfig) {
		bc = bc.WithDefaults()
		c.breaker = &bc
	}
}

// WithConsumeRetry retries a failing handler with full-jitter backoff and a retry budget before giving up on the
// record (then WithDeadLetter or WithSkipFailed decide what happens). Zero fields of rc keep their defaults (see
// retry.Config); MaxRetryAfter is not used.
func WithConsumeRetry(rc retry.Config) ConsumeOption {
	return func(c *consumeConfig) {
		rc = rc.WithDefaults()
		c.retry = &rc
	}
}

// WithDeadLetter produces records whose handler still fails after the retries to topic (original key, value and
// headers, plus titen-dlq-* headers), then commits them and moves on. If the dead-letter produce fails, Consume
// stops without committing the record.
func WithDeadLetter(topic string) ConsumeOption {
	return func(c *consumeConfig) { c.deadLetter = topic }
}

// WithHandlerTimeout bounds each handler attempt (default 30s). A hung handler would otherwise block its partition
// and the group's rebalances.
func WithHandlerTimeout(d time.Duration) ConsumeOption {
	return func(c *consumeConfig) { c.handlerTimeout = d }
}

// WithLinkedTrace starts a new trace for each record, linked to the producer's span, instead of continuing the
// producer's trace. Use it when one upstream request fans out to many records and you want short traces.
func WithLinkedTrace() ConsumeOption {
	return func(c *consumeConfig) { c.linked = true }
}

// WithMaxPollRecords caps the records taken per poll (default 500).
func WithMaxPollRecords(n int) ConsumeOption {
	return func(c *consumeConfig) { c.maxPollRecords = n }
}

// WithSkipFailed logs, counts and commits records whose handler still fails after the retries, instead of
// stopping Consume. Without a dead-letter topic that loses the record: prefer WithDeadLetter.
func WithSkipFailed() ConsumeOption {
	return func(c *consumeConfig) { c.skipFailed = true }
}

// newConfig applies opts on top of the defaults.
func newConfig(opts []Option) config {
	c := config{}
	for _, o := range opts {
		o(&c)
	}

	if len(c.brokers) == 0 {
		c.brokers = splitBrokers(os.Getenv("KAFKA_BROKERS"))
	}
	if len(c.brokers) == 0 {
		c.brokers = []string{DefaultBrokers}
	}
	if c.clientID == "" {
		c.clientID = serviceName()
	}

	c.dialTimeout = orDefault(c.dialTimeout, DefaultDialTimeout)
	c.deliveryTimeout = orDefault(c.deliveryTimeout, DefaultDeliveryTimeout)
	c.shutdownTimeout = orDefault(c.shutdownTimeout, DefaultShutdownTimeout)

	return c
}

// newConsumeConfig applies opts on top of the consumer defaults.
func newConsumeConfig(opts []ConsumeOption) consumeConfig {
	c := consumeConfig{}
	for _, o := range opts {
		o(&c)
	}

	if c.concurrency <= 0 {
		c.concurrency = DefaultConcurrency
	}
	if c.maxPollRecords <= 0 {
		c.maxPollRecords = DefaultMaxPollRecords
	}

	c.handlerTimeout = orDefault(c.handlerTimeout, DefaultHandlerTimeout)

	return c
}

// splitBrokers parses a comma-separated broker list, dropping blanks.
func splitBrokers(s string) []string {
	var out []string
	for b := range strings.SplitSeq(s, ",") {
		if b = strings.TrimSpace(b); b != "" {
			out = append(out, b)
		}
	}

	return out
}

// serviceName is the service name titen.Setup would pick: OTEL_SERVICE_NAME, else the binary name.
func serviceName() string {
	if name := os.Getenv("OTEL_SERVICE_NAME"); name != "" {
		return name
	}

	if len(os.Args) > 0 {
		return filepath.Base(os.Args[0])
	}

	return "titen"
}

// orDefault returns d, or def when d is not positive.
func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}

	return def
}
