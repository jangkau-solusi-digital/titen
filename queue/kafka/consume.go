package kafka

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// topicPartition identifies a partition within one poll.
type topicPartition struct {
	topic     string
	partition int32
}

// Consume polls the client's consumer group and calls h for every record, each inside titen.Run (a consumer span
// continuing the producer's trace, the request ID restored, one canonical log line). It returns nil when ctx is
// cancelled, after the records in flight finished and their offsets were committed, or the error that made it stop
// (a record that failed with neither WithDeadLetter nor WithSkipFailed, or a dead-letter produce that failed). The
// client must be built with WithConsumerGroup. Call Shutdown afterwards to leave the group.
//
// Offsets are committed only for records whose handler returned nil, or that were dead-lettered or skipped:
// at-least-once delivery, so make handlers idempotent.
func Consume(ctx context.Context, c *Client, h Handler, opts ...ConsumeOption) error {
	if c == nil || c.cfg.group == "" {
		return ErrNoConsumerGroup
	}

	cs := newConsumer(ctx, c, h, newConsumeConfig(opts))

	return cs.run(ctx)
}

// newConsumer builds the consumer state; the breaker pauses fetching while it is open.
func newConsumer(ctx context.Context, c *Client, h Handler, cfg consumeConfig) *consumer {
	cs := &consumer{c: c, handler: h, cfg: cfg, group: semconv.MessagingConsumerGroupName(c.cfg.group)}

	if cfg.retry != nil {
		cs.budget = retry.NewBudget(*cfg.retry)
	}
	if cfg.breaker != nil {
		cs.breaker = newBreaker(context.WithoutCancel(ctx), breakerSpec{
			cfg: *cfg.breaker, name: c.cfg.group, attrs: attribute.NewSet(cs.group), gauge: consumeBreakerState,
			onChange: cs.onBreakerChange,
		})
	}

	return cs
}

// run is the poll loop. Rebalances wait until a poll's records are done (BlockRebalanceOnPoll), so an offset is
// never committed for a partition that already moved to another member.
func (cs *consumer) run(ctx context.Context) error {
	kc := cs.c.kc

	for {
		fetches := kc.PollRecords(ctx, cs.cfg.maxPollRecords)
		if fetches.IsClientClosed() {
			return nil
		}
		if ctx.Err() != nil {
			kc.AllowRebalance()
			return cs.stop(ctx, nil)
		}

		cs.logFetchErrors(ctx, fetches)
		err := cs.process(ctx, fetches)
		kc.AllowRebalance()

		if err != nil || ctx.Err() != nil {
			return cs.stop(ctx, err)
		}
	}
}

// process handles one poll: partitions concurrently (up to the concurrency limit), records of a partition in order.
func (cs *consumer) process(ctx context.Context, fetches kgo.Fetches) error {
	parts := cs.partitions(ctx, fetches)
	errs := make([]error, len(parts))
	sem := make(chan struct{}, cs.cfg.concurrency)

	var wg sync.WaitGroup
	for i, recs := range parts {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			errs[i] = cs.partition(ctx, recs)
		})
	}
	wg.Wait()

	return errors.Join(errs...)
}

// partition handles one partition's records in order and marks each finished one for commit. It stops at the
// first record that must not be committed: Consume is stopping, or the record failed for good.
func (cs *consumer) partition(ctx context.Context, recs []*kgo.Record) error {
	for _, r := range recs {
		if stopping(ctx) {
			return nil
		}

		done, err := cs.handle(ctx, r)
		if err != nil {
			return err
		}
		if !done {
			return nil
		}

		cs.c.kc.MarkCommitRecords(r)
	}

	return nil
}

// partitions groups a poll's records by partition, keeping their order, and records each partition's lag.
func (cs *consumer) partitions(ctx context.Context, fetches kgo.Fetches) [][]*kgo.Record {
	index := make(map[topicPartition]int)
	var out [][]*kgo.Record

	fetches.EachPartition(func(p kgo.FetchTopicPartition) {
		if len(p.Records) == 0 {
			return
		}

		cs.recordLag(ctx, p)

		key := topicPartition{topic: p.Topic, partition: p.Partition}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], p.Records...)
	})

	return out
}

// stop commits every finished record and returns err (joined with a commit error, if any).
func (cs *consumer) stop(ctx context.Context, err error) error {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cs.c.cfg.shutdownTimeout)
	defer cancel()

	return errors.Join(err, cs.c.commitMarked(cctx))
}

// onBreakerChange pauses fetching while the consume breaker is open, so the client doesn't buffer records nobody
// will handle, and resumes it once the breaker lets probes through.
func (cs *consumer) onBreakerChange(to breaker.State) {
	if to == breaker.Open {
		cs.c.kc.PauseFetchTopics(cs.c.cfg.topics...)
		return
	}

	cs.c.kc.ResumeFetchTopics(cs.c.cfg.topics...)
}

// logFetchErrors logs fetch errors; franz-go keeps retrying them, so they don't stop Consume.
func (cs *consumer) logFetchErrors(ctx context.Context, fetches kgo.Fetches) {
	fetches.EachError(func(topic string, partition int32, err error) {
		if errors.Is(err, context.Canceled) {
			return
		}

		log.Warn(ctx, "kafka fetch failed", log.Str("topic", topic), log.Int("partition", int(partition)), log.Err(err))
	})
}

// recordLag sets titen.kafka.consume.lag for a polled partition.
func (cs *consumer) recordLag(ctx context.Context, p kgo.FetchTopicPartition) {
	last := p.Records[len(p.Records)-1]
	lag := max(p.HighWatermark-(last.Offset+1), 0)

	consumeLag.Get().Record(ctx, lag, metric.WithAttributes(
		semconv.MessagingDestinationName(p.Topic),
		semconv.MessagingDestinationPartitionID(strconv.FormatInt(int64(p.Partition), 10)),
		cs.group))
}

// stopping reports whether Consume was asked to stop: records not started yet stay uncommitted.
func stopping(ctx context.Context) bool { return ctx.Err() != nil }
