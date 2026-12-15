package kafka

import (
	"context"
	"errors"
	"strings"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/plugin/kotel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// errNoKey tells kotel to leave record keys out of spans.
var errNoKey = errors.New("record keys are not recorded")

var (
	_ kgo.HookProduceRecordBuffered   = produceTracer{}
	_ kgo.HookProduceRecordUnbuffered = produceTracer{}
	_ kgo.Logger                      = kgoLogger{}
)

// produceTracer exposes only kotel's produce hooks: consumer spans come from Consume (titen.Run), so a fetch-time
// "receive" span can't decide the trace's sampling before the record is even handled.
type produceTracer struct {
	t *kotel.Tracer
}

// kgoLogger writes franz-go's warnings and errors through titen's logger.
type kgoLogger struct{}

// NewClient builds a franz-go client with production defaults (see the package docs) and checks that a broker
// answers a metadata request, so a wrong address fails at startup. Call it after titen.Setup: kotel binds the
// tracer and meter providers when the client is built.
func NewClient(ctx context.Context, opts ...Option) (*Client, error) {
	cfg := newConfig(opts)

	kc, err := kgo.NewClient(kgoOptions(ctx, cfg)...)
	if err != nil {
		return nil, errs.Wrap(err, "kafka: new client")
	}

	if err := ping(ctx, kc); err != nil {
		kc.Close()
		return nil, errs.Wrap(err, "kafka: ping %s", strings.Join(cfg.brokers, ","))
	}

	c := &Client{kc: kc, cfg: cfg}
	if cfg.produceRetry != nil {
		c.budget = retry.NewBudget(*cfg.produceRetry)
	}
	if cfg.produceBreaker != nil {
		c.breakers = newTopicBreakers(ctx, *cfg.produceBreaker)
	}

	return c, nil
}

// Check returns a readiness check (for server.WithReadinessCheck) that asks a broker for metadata.
func Check(c *Client) func(context.Context) error {
	return func(ctx context.Context) error { return c.kc.Ping(ctx) }
}

// Shutdown stops the client cleanly: new records are rejected with ErrClientClosed, records in flight (titen
// retries included) are delivered, marked consumer offsets are committed, and the client leaves its group and
// closes. It is bounded by the shutdown timeout (WithShutdownTimeout, default 5s) or ctx, whichever is sooner.
// Stop Consume first (cancel its context) so in-flight records finish before the final commit. Calling it again is
// harmless.
func Shutdown(ctx context.Context, c *Client) error {
	if c == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, c.cfg.shutdownTimeout)
	defer cancel()

	var err error
	c.once.Do(func() { err = c.shutdown(ctx) })

	return err
}

// Unwrap returns the underlying franz-go client.
func (c *Client) Unwrap() *kgo.Client { return c.kc }

// shutdown drains producers, commits and closes, collecting every error.
func (c *Client) shutdown(ctx context.Context) error {
	c.closed.Store(true)

	var failures []error
	if err := c.drain(ctx); err != nil {
		failures = append(failures, err)
	}
	if c.cfg.group != "" {
		failures = append(failures, c.commitMarked(ctx))
	}

	failures = append(failures, c.close(ctx))

	return errors.Join(failures...)
}

// drain waits for logical produces still in flight, then flushes what franz-go buffered.
func (c *Client) drain(ctx context.Context) error {
	done := make(chan struct{})
	// Ends once the last produce settles, which the delivery timeout bounds even when ctx gives up first.
	go func() {
		c.inflight.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		return errs.Wrap(ctx.Err(), "kafka: shutdown: records still in flight")
	}

	if err := c.kc.Flush(ctx); err != nil {
		return errs.Wrap(err, "kafka: flush")
	}

	return nil
}

// commitMarked commits the offsets of every record Consume finished.
func (c *Client) commitMarked(ctx context.Context) error {
	if len(c.kc.MarkedOffsets()) == 0 {
		return nil
	}

	err := c.kc.CommitMarkedOffsets(ctx)
	countCommit(ctx, c.cfg.group, err)

	if err != nil {
		return errs.Wrap(err, "kafka: commit")
	}

	return nil
}

// close leaves the group and closes the client in the background, waiting at most until ctx ends.
func (c *Client) close(ctx context.Context) error {
	done := make(chan struct{})
	// Ends when franz-go finishes closing; ctx only bounds how long Shutdown waits for it.
	go func() {
		c.kc.CloseAllowingRebalance()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errs.Wrap(ctx.Err(), "kafka: close")
	}
}

// OnProduceRecordBuffered implements kgo.HookProduceRecordBuffered: it starts the publish span and injects the
// trace context into the record headers.
func (p produceTracer) OnProduceRecordBuffered(r *kgo.Record) { p.t.OnProduceRecordBuffered(r) }

// OnProduceRecordUnbuffered implements kgo.HookProduceRecordUnbuffered: it ends the publish span.
func (p produceTracer) OnProduceRecordUnbuffered(r *kgo.Record, err error) {
	p.t.OnProduceRecordUnbuffered(r, err)
}

// Level implements kgo.Logger: warnings and errors only.
func (kgoLogger) Level() kgo.LogLevel { return kgo.LogLevelWarn }

// Log implements kgo.Logger.
func (kgoLogger) Log(level kgo.LogLevel, msg string, keyvals ...any) {
	lvl := log.WarnLevel
	if level == kgo.LogLevelError {
		lvl = log.ErrorLevel
	}

	fields := make([]log.Field, 0, 1+len(keyvals)/2)
	fields = append(fields, log.Str("component", "franz-go"))
	for i := 0; i+1 < len(keyvals); i += 2 {
		key, _ := keyvals[i].(string)
		fields = append(fields, kgoField(key, keyvals[i+1]))
	}

	log.Level(context.Background(), lvl, msg, fields...)
}

// kgoField types a franz-go log value: errors and strings as such, anything else through reflection (warn and
// error lines are rare).
func kgoField(key string, v any) log.Field {
	switch v := v.(type) {
	case error:
		return log.NamedErr(key, v)
	case string:
		return log.Str(key, v)
	default:
		return log.Any(key, v)
	}
}

// kgoOptions turns the config into franz-go options: titen's defaults first, then WithKgoOptions.
func kgoOptions(ctx context.Context, cfg config) []kgo.Opt {
	opts := []kgo.Opt{
		kgo.SeedBrokers(cfg.brokers...),
		kgo.ClientID(cfg.clientID),
		kgo.DialTimeout(cfg.dialTimeout),
		kgo.RequiredAcks(kgo.AllISRAcks()), // idempotent writes (franz-go's default) need acks=all
		kgo.ProducerBatchCompression(kgo.Lz4Compression(), kgo.NoCompression()),
		kgo.RecordDeliveryTimeout(cfg.deliveryTimeout),
		kgo.WithLogger(kgoLogger{}),
		kgo.WithHooks(hooks(cfg)...),
	}

	if cfg.group != "" {
		opts = append(opts,
			kgo.ConsumerGroup(cfg.group),
			kgo.ConsumeTopics(cfg.topics...),
			kgo.AutoCommitMarks(),      // commit only what a handler finished: at-least-once
			kgo.BlockRebalanceOnPoll(), // never commit a partition after it moved to another member
			kgo.AutoCommitCallback(commitCallback(ctx, cfg.group)),
		)
	}

	return append(opts, cfg.kgoOpts...)
}

// hooks are kotel's metrics plus its produce tracing, with record keys kept out of spans.
func hooks(cfg config) []kgo.Hook {
	tracer := kotel.NewTracer(
		kotel.ClientID(cfg.clientID),
		kotel.KeyFormatter(func(*kgo.Record) (string, error) { return "", errNoKey }),
	)

	return []kgo.Hook{
		kotel.NewMeter(kotel.WithMergedConnectsMeter()),
		produceTracer{t: tracer},
	}
}

// ping checks that a broker answers, bounded by DefaultPingTimeout when ctx has no sooner deadline.
func ping(ctx context.Context, kc *kgo.Client) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultPingTimeout)
	defer cancel()

	return kc.Ping(ctx)
}

// commitCallback counts franz-go's automatic commits. ctx is NewClient's, detached: commits outlive it.
func commitCallback(ctx context.Context, group string) func(*kgo.Client, *kmsg.OffsetCommitRequest, *kmsg.OffsetCommitResponse, error) {
	ctx = context.WithoutCancel(ctx)

	return func(_ *kgo.Client, _ *kmsg.OffsetCommitRequest, resp *kmsg.OffsetCommitResponse, err error) {
		if err == nil {
			err = commitResponseError(resp)
		}

		countCommit(ctx, group, err)
		if err != nil {
			log.Warn(ctx, "kafka offset commit failed", log.Str("consumer_group", group), log.Err(err))
		}
	}
}

// commitResponseError returns the first partition error of a commit response.
func commitResponseError(resp *kmsg.OffsetCommitResponse) error {
	if resp == nil {
		return nil
	}

	for _, t := range resp.Topics {
		for _, p := range t.Partitions {
			if err := kerr.ErrorForCode(p.ErrorCode); err != nil {
				return err
			}
		}
	}

	return nil
}

// countCommit adds one commit to titen.kafka.consume.commits.
func countCommit(ctx context.Context, group string, err error) {
	outcome := outcomeSuccess
	if err != nil {
		outcome = outcomeError
	}

	consumeCommits.Get().Add(ctx, 1, metric.WithAttributes(
		semconv.MessagingConsumerGroupName(group), attribute.String("outcome", outcome)))
}
