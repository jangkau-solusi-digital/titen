package kafka

import (
	"context"
	"fmt"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/plugin/kotel"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/reqid"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// breakerPoll is how often a consumer waiting on an open breaker asks it again.
const breakerPoll = 100 * time.Millisecond

// outcomeInterrupted is a record Consume stopped waiting on (shutdown during a backoff or an open breaker): it is
// not committed and will be delivered again.
const outcomeInterrupted = "interrupted"

// attemptsResult is what the retry loop ended with.
type attemptsResult struct {
	err         error // the last attempt's error
	attempts    int
	interrupted bool // Consume is stopping: leave the record uncommitted
}

// handle runs the whole pipeline for one record inside titen.Run: attempts with retries and the breaker, then the
// dead-letter topic, skip or stop. done reports whether the record may be committed; err stops Consume.
func (cs *consumer) handle(stop context.Context, r *kgo.Record) (done bool, err error) {
	ctx, opts := cs.recordContext(stop, r)
	outcome := outcomeSuccess

	var fatal error
	_ = titen.Run(ctx, "process "+r.Topic, func(ctx context.Context) error {
		res := cs.attempts(ctx, stop, r)

		switch {
		case res.interrupted:
			outcome = outcomeInterrupted
		case res.err != nil:
			outcome, fatal = cs.giveUp(ctx, r, res)
		}

		log.Add(ctx, log.Str("kafka_outcome", outcome))

		return res.err // a failed handler marks the span (and the trace) as failed
	}, opts...)

	if outcome == outcomeInterrupted {
		return false, nil
	}

	cs.countRecord(stop, r, outcome)
	if fatal != nil {
		return false, errs.Wrap(fatal, "kafka: %s/%d offset %d", r.Topic, r.Partition, r.Offset)
	}

	return true, nil
}

// attempts calls the handler until it succeeds, fails permanently, runs out of attempts or retry budget, or
// Consume stops. Each attempt first waits for the breaker.
func (cs *consumer) attempts(ctx, stop context.Context, r *kgo.Record) attemptsResult {
	maxAttempts := 1
	if cs.cfg.retry != nil {
		maxAttempts = cs.cfg.retry.MaxAttempts
		cs.budget.Request()
	}

	var res attemptsResult
	for attempt := 0; ; attempt++ {
		done, ok := cs.waitBreaker(stop)
		if !ok {
			res.interrupted = true
			return res
		}

		res.err = cs.call(ctx, r)
		res.attempts = attempt + 1
		if done != nil {
			done(breakerOutcome(res.err))
		}

		if res.err == nil || isPermanent(res.err) || res.attempts >= maxAttempts || !cs.allowRetry(ctx, r) {
			return res
		}

		wait := cs.cfg.retry.Backoff(attempt)
		cs.recordRetry(ctx, r, res, wait)

		if !retry.Sleep(stop, wait) {
			res.interrupted = true
			return res
		}
	}
}

// call runs one handler attempt under the handler timeout, turning a panic into *titen.PanicError.
func (cs *consumer) call(ctx context.Context, r *kgo.Record) (err error) {
	ctx, cancel := context.WithTimeout(ctx, cs.cfg.handlerTimeout)
	defer cancel()

	defer func() {
		if v := recover(); v != nil {
			err = &titen.PanicError{Value: v, Stack: debug.Stack()}
		}
	}()

	return cs.handler(ctx, r)
}

// giveUp decides what happens to a record that failed for good: dead-letter it, skip it, or stop Consume.
func (cs *consumer) giveUp(ctx context.Context, r *kgo.Record, res attemptsResult) (string, error) {
	switch {
	case cs.cfg.deadLetter != "":
		dl := deadLetterRecord(cs.cfg.deadLetter, r, res.attempts, res.err)
		if err := cs.c.ProduceSync(ctx, dl).FirstErr(); err != nil {
			return outcomeFailed, fmt.Errorf("dead-letter to %s: %w (handler: %w)", cs.cfg.deadLetter, err, res.err)
		}

		return outcomeDeadLettered, nil
	case cs.cfg.skipFailed:
		return outcomeSkipped, nil
	default:
		return outcomeFailed, res.err
	}
}

// waitBreaker waits until the consume breaker lets an attempt through. It returns the function reporting the
// attempt's outcome (nil without a breaker), or ok=false when Consume stops while waiting.
func (cs *consumer) waitBreaker(stop context.Context) (done func(error), ok bool) {
	if cs.breaker == nil {
		return nil, true
	}

	for {
		done, err := cs.breaker.Allow()
		if err == nil {
			return done, true
		}

		if !retry.Sleep(stop, breakerPoll) {
			return nil, false
		}
	}
}

// allowRetry spends one retry from the budget, counting it when the budget is exhausted.
func (cs *consumer) allowRetry(ctx context.Context, r *kgo.Record) bool {
	if cs.budget.AllowRetry() {
		return true
	}

	cs.countRetry(ctx, r, outcomeBudgetExhausted)

	return false
}

// recordRetry counts a retry, adds a span event to the record's span and logs a warning.
func (cs *consumer) recordRetry(ctx context.Context, r *kgo.Record, res attemptsResult, wait time.Duration) {
	cs.countRetry(ctx, r, outcomeRetried)

	trace.SpanFromContext(ctx).AddEvent(eventConsumeRetry, trace.WithAttributes(
		attribute.Int("titen.kafka.retry.attempt", res.attempts),
		attribute.Float64("titen.kafka.retry.delay", wait.Seconds()),
		attribute.String("error.message", res.err.Error())))

	log.Warn(ctx, "kafka handler retry", log.Int("attempt", res.attempts), log.Dur("delay_ms", wait), log.Err(res.err))
}

// countRetry adds one retry decision to titen.kafka.consume.retry.attempts.
func (cs *consumer) countRetry(ctx context.Context, r *kgo.Record, outcome string) {
	consumeRetries.Get().Add(ctx, 1, metric.WithAttributes(
		semconv.MessagingDestinationName(r.Topic), cs.group, attribute.String("outcome", outcome)))
}

// countRecord adds the record's final outcome to titen.kafka.consume.records.
func (cs *consumer) countRecord(ctx context.Context, r *kgo.Record, outcome string) {
	consumeRecords.Get().Add(ctx, 1, metric.WithAttributes(
		semconv.MessagingDestinationName(r.Topic), cs.group, attribute.String("outcome", outcome)))
}

// recordContext builds the context and Run options for one record. The context is detached from Consume's:
// cancelling Consume lets the record finish instead of failing it, and the record gets its own field bag (its
// own canonical line) even when Consume runs inside a titen.Run or group task. It keeps the logger of Consume's
// context, continues (or links to) the producer's trace from the headers, and restores the request ID.
func (cs *consumer) recordContext(stop context.Context, r *kgo.Record) (context.Context, []titen.RunOption) {
	ctx := log.Ctx(stop).WithContext(context.Background())
	ctx = otel.GetTextMapPropagator().Extract(ctx, kotel.NewRecordCarrier(r))

	hash := keyHash(r.Key)
	attrs := cs.spanAttrs(r, hash)
	fields := []log.Field{
		log.Str("topic", r.Topic), log.Int64("partition", int64(r.Partition)), log.Int64("offset", r.Offset),
		log.Str("consumer_group", cs.c.cfg.group),
	}
	if hash != "" {
		fields = append(fields, log.Str("key_hash", hash))
	}

	opts := []titen.RunOption{titen.RunKind(trace.SpanKindConsumer)}
	if producer := trace.SpanContextFromContext(ctx); cs.cfg.linked && producer.IsValid() {
		ctx = trace.ContextWithSpanContext(ctx, trace.SpanContext{}) // start a new trace, linked below
		opts = append(opts, titen.RunLinks(trace.Link{SpanContext: producer}))
	}

	if id := requestIDFrom(r); id != "" {
		ctx = titen.WithRequestID(ctx, id)
		ctx = log.With(ctx, log.Str("request_id", id))
		attrs = append(attrs, attribute.String(reqid.Attr, id))
	}

	return ctx, append(opts, titen.RunAttrs(attrs...), titen.RunLogFields(fields...))
}

// spanAttrs are the semconv messaging attributes of a record's span. Never the value; the key only as a hash.
func (cs *consumer) spanAttrs(r *kgo.Record, hash string) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		semconv.MessagingSystemKafka,
		semconv.MessagingOperationTypeProcess,
		semconv.MessagingOperationName("process"),
		semconv.MessagingDestinationName(r.Topic),
		semconv.MessagingDestinationPartitionID(strconv.FormatInt(int64(r.Partition), 10)),
		semconv.MessagingKafkaOffset(int(r.Offset)),
		cs.group,
	}
	if hash != "" {
		attrs = append(attrs, attribute.String("titen.kafka.message.key_hash", hash))
	}

	return attrs
}

// breakerOutcome maps an attempt's result to what the consume breaker counts: Permanent errors (bad input) say
// nothing about the handler's dependencies, so they don't count.
func breakerOutcome(err error) error {
	if err != nil && isPermanent(err) {
		return nil
	}

	return err
}
