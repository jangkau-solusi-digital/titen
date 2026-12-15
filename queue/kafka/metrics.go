package kafka

import (
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// titen-only metrics. kotel already counts records and bytes produced and fetched, broker connects and errors
// (messaging.kafka.*); these cover what it can't see: latency to acknowledgement, retries, breakers, handler
// outcomes, commits and lag. Attributes are bounded: topic (messaging.destination.name), consumer group, partition
// and outcome.
var (
	produceDuration = otelx.Float64Histogram(ScopeName, "titen.kafka.produce.duration",
		metric.WithDescription("Time from Produce to the broker's acknowledgement (or final failure), titen retries included."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(otelx.DurationBuckets()...))

	produceRetries = otelx.Int64Counter(ScopeName, "titen.kafka.produce.retry.attempts",
		metric.WithDescription("Produce retry decisions: outcome=retried is a re-produce; budget_exhausted and deadline were skipped."),
		metric.WithUnit("{attempt}"))

	produceBreakerState = otelx.NewLazy(ScopeName, func(m metric.Meter) (metric.Int64Gauge, error) {
		return m.Int64Gauge("titen.kafka.produce.breaker.state",
			metric.WithDescription("Producer circuit breaker state per topic: 0 closed, 1 half-open, 2 open."),
			metric.WithUnit("{state}"))
	})

	produceRejections = otelx.Int64Counter(ScopeName, "titen.kafka.produce.breaker.rejections",
		metric.WithDescription("Records rejected by an open producer circuit breaker without being sent."),
		metric.WithUnit("{record}"))

	consumeRecords = otelx.Int64Counter(ScopeName, "titen.kafka.consume.records",
		metric.WithDescription("Consumed records by final outcome: success, dead_lettered, skipped or failed (Consume stopped)."),
		metric.WithUnit("{record}"))

	consumeRetries = otelx.Int64Counter(ScopeName, "titen.kafka.consume.retry.attempts",
		metric.WithDescription("Handler retry decisions: outcome=retried is a new attempt; budget_exhausted was skipped."),
		metric.WithUnit("{attempt}"))

	consumeBreakerState = otelx.NewLazy(ScopeName, func(m metric.Meter) (metric.Int64Gauge, error) {
		return m.Int64Gauge("titen.kafka.consume.breaker.state",
			metric.WithDescription("Consumer circuit breaker state per group: 0 closed, 1 half-open, 2 open (fetching paused)."),
			metric.WithUnit("{state}"))
	})

	consumeCommits = otelx.Int64Counter(ScopeName, "titen.kafka.consume.commits",
		metric.WithDescription("Offset commits by outcome (success or error), automatic and final ones."),
		metric.WithUnit("{commit}"))

	consumeLag = otelx.NewLazy(ScopeName, func(m metric.Meter) (metric.Int64Gauge, error) {
		return m.Int64Gauge("titen.kafka.consume.lag",
			metric.WithDescription("Records between the last polled offset and the partition's high watermark."),
			metric.WithUnit("{record}"))
	})
)
