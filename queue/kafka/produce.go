package kafka

import (
	"context"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// produceCall is one logical produce: the record, its caller, and what to report when it is finally done.
type produceCall struct {
	start   time.Time
	ctx     context.Context // the caller's context: franz-go's promise and titen's retry timer run without one
	c       *Client
	rec     *kgo.Record
	promise func(*kgo.Record, error)
	done    func(error) // reports the outcome to the topic's breaker; nil without one
	attempt int
}

// Produce sends r asynchronously and calls promise (which may be nil) exactly once with the final result.
//
// It sets r.Context to ctx, so the publish span is a child of the caller's span and the W3C trace context
// (traceparent, tracestate) lands in the record headers, and it adds titen.RequestID(ctx) as the X-Request-Id
// header unless r already has one. With WithProduceBreaker an open topic fails at once with ErrCircuitOpen; with
// WithProduceRetry a record that failed with a retriable error is produced again after a backoff.
func (c *Client) Produce(ctx context.Context, r *kgo.Record, promise func(*kgo.Record, error)) {
	if promise == nil {
		promise = func(*kgo.Record, error) {}
	}

	if c.closed.Load() {
		promise(r, ErrClientClosed)
		return
	}

	injectRequestID(ctx, r)

	pc := &produceCall{start: time.Now(), ctx: ctx, c: c, rec: r, promise: promise}
	if !pc.allow() {
		return
	}

	c.inflight.Add(1)
	if c.budget != nil {
		c.budget.Request()
	}

	pc.send()
}

// ProduceSync produces every record and waits for all of them, like kgo.Client.ProduceSync, with Produce's
// headers, retries and breaker. Results come in completion order.
func (c *Client) ProduceSync(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults {
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		results = make(kgo.ProduceResults, 0, len(rs))
	)

	wg.Add(len(rs))
	for _, r := range rs {
		c.Produce(ctx, r, func(r *kgo.Record, err error) {
			mu.Lock()
			results = append(results, kgo.ProduceResult{Record: r, Err: err})
			mu.Unlock()
			wg.Done()
		})
	}
	wg.Wait()

	return results
}

// allow asks the topic's breaker for permission; on rejection it fails the record and returns false.
func (pc *produceCall) allow() bool {
	if pc.c.breakers == nil {
		return true
	}

	b := pc.c.breakers.Get(pc.rec.Topic)
	if b == nil {
		return true
	}

	done, err := b.Allow()
	if err != nil {
		pc.reject(b)
		pc.promise(pc.rec, errs.Wrap(err, "kafka"))

		return false
	}

	pc.done = done

	return true
}

// send hands the record to franz-go. r.Context is reset on every attempt: kotel replaces it with the publish
// span's context, and a retry's span should be a sibling, not a child, of the failed attempt's.
func (pc *produceCall) send() {
	pc.rec.Context = pc.ctx
	pc.c.kc.Produce(pc.ctx, pc.rec, pc.onResult)
}

// onResult is franz-go's promise for one attempt.
func (pc *produceCall) onResult(_ *kgo.Record, err error) {
	if err != nil && pc.retry(err) {
		return
	}

	pc.finish(err)
}

// retry schedules another attempt when err is retriable and the attempts, deadline and budget allow it. The wait
// runs on a timer: franz-go's promises must not block.
func (pc *produceCall) retry(err error) bool {
	rc := pc.c.cfg.produceRetry
	if rc == nil || !retriableProduceError(err) || pc.attempt+1 >= rc.MaxAttempts || pc.ctx.Err() != nil {
		return false
	}

	wait := rc.Backoff(pc.attempt)
	if retry.PastDeadline(pc.ctx, wait) {
		pc.countRetry(outcomeDeadline)
		return false
	}
	if !pc.c.budget.AllowRetry() {
		pc.countRetry(outcomeBudgetExhausted)
		return false
	}

	pc.attempt++
	pc.recordRetry(wait, err)
	time.AfterFunc(wait, pc.send)

	return true
}

// finish reports the final outcome to the breaker, the duration metric and the caller.
func (pc *produceCall) finish(err error) {
	if pc.done != nil {
		pc.done(pc.breakerOutcome(err))
	}

	outcome := outcomeSuccess
	if err != nil {
		outcome = outcomeError
	}

	produceDuration.Get().Record(pc.ctx, time.Since(pc.start).Seconds(), metric.WithAttributes(
		semconv.MessagingDestinationName(pc.rec.Topic), attribute.String("outcome", outcome)))

	pc.promise(pc.rec, err)
	pc.c.inflight.Done()
}

// breakerOutcome maps the final result to what the breaker counts: only failures that say the cluster is in
// trouble (timeouts, retriable broker and network errors). A cancelled caller and permanent errors (record too
// large, not authorized) don't count.
func (pc *produceCall) breakerOutcome(err error) error {
	switch {
	case err == nil:
		return nil
	case pc.ctx.Err() != nil:
		return breaker.ErrExcluded
	case retriableProduceError(err):
		return err
	default:
		return nil
	}
}

// reject counts a breaker rejection and adds a span event to the caller's span.
func (pc *produceCall) reject(b *breaker.Breaker) {
	produceRejections.Get().Add(pc.ctx, 1, metric.WithAttributeSet(topicAttrs(pc.rec.Topic)))

	if span := trace.SpanFromContext(pc.ctx); span.IsRecording() {
		span.AddEvent(eventProduceRejected, trace.WithAttributes(
			semconv.MessagingDestinationName(pc.rec.Topic),
			attribute.String("titen.kafka.breaker.state", b.State().String())))
	}
}

// recordRetry counts a re-produce, adds a span event to the caller's span and logs a warning.
func (pc *produceCall) recordRetry(wait time.Duration, err error) {
	pc.countRetry(outcomeRetried)

	if span := trace.SpanFromContext(pc.ctx); span.IsRecording() {
		span.AddEvent(eventProduceRetry, trace.WithAttributes(
			semconv.MessagingDestinationName(pc.rec.Topic),
			attribute.Int("titen.kafka.retry.attempt", pc.attempt),
			attribute.Float64("titen.kafka.retry.delay", wait.Seconds())))
	}

	log.Warn(pc.ctx, "kafka produce retry", log.Str("topic", pc.rec.Topic), log.Int("attempt", pc.attempt),
		log.Dur("delay_ms", wait), log.Err(err))
}

// countRetry adds one retry decision to titen.kafka.produce.retry.attempts.
func (pc *produceCall) countRetry(outcome string) {
	produceRetries.Get().Add(pc.ctx, 1, metric.WithAttributes(
		semconv.MessagingDestinationName(pc.rec.Topic), attribute.String("outcome", outcome)))
}

// injectRequestID adds ctx's request ID as the X-Request-Id header, unless r already carries one.
func injectRequestID(ctx context.Context, r *kgo.Record) {
	id := titen.RequestID(ctx)
	if id == "" || headerValue(r, RequestIDHeader) != "" {
		return
	}

	r.Headers = append(r.Headers, kgo.RecordHeader{Key: RequestIDHeader, Value: []byte(id)})
}
