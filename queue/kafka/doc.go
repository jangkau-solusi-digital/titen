// Package kafka gives you a Kafka producer and consumer (franz-go) that are traced, measured and safe by
// default: trace context and request IDs travel in record headers, every consumed record runs as a
// [github.com/jangkau-solusi-digital/titen.Run] with its own span and canonical log line, and retries, a circuit breaker and a
// dead-letter topic are one option away.
//
// # Quick start
//
// Call titen.Setup first, then build the client. One client can produce and consume:
//
//	import (
//		"context"
//
//		"github.com/twmb/franz-go/pkg/kgo"
//
//		"github.com/jangkau-solusi-digital/titen"
//		"github.com/jangkau-solusi-digital/titen/queue/kafka"
//		"github.com/jangkau-solusi-digital/titen/resilience/retry"
//	)
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx) // first: kotel binds to its tracer and meter
//		if err != nil {
//			return err
//		}
//		defer tel.Shutdown(context.WithoutCancel(ctx))
//
//		// KAFKA_BROKERS, or 127.0.0.1:9092
//		c, err := kafka.NewClient(ctx, kafka.WithConsumerGroup("billing", "orders.created"))
//		if err != nil {
//			return err
//		}
//		defer kafka.Shutdown(context.WithoutCancel(ctx), c)
//
//		// The publish span is a child of ctx's span; traceparent and X-Request-Id go in the headers.
//		err = c.ProduceSync(ctx, &kgo.Record{
//			Topic: "orders.created",
//			Key:   []byte("ord_42"),
//			Value: []byte(`{"id":"ord_42"}`),
//		}).FirstErr()
//		if err != nil {
//			return err
//		}
//
//		// Blocks until ctx is cancelled, then finishes the records in flight and commits them.
//		return kafka.Consume(ctx, c, func(ctx context.Context, r *kgo.Record) error {
//			return charge(ctx, r.Value) // ctx carries the producer's trace and request ID
//		},
//			kafka.WithConsumeRetry(retry.Config{}),     // 3 attempts, 100ms→2s full jitter
//			kafka.WithDeadLetter("orders.created.dlq"), // then park the record and move on
//		)
//	}
//
// [NewClient] asks a broker for metadata once, so a wrong address fails at startup. [Client.Unwrap] returns the
// *kgo.Client for everything else (admin requests, transactions, manual commits).
//
// # Configuration
//
// [NewClient] takes [Option] values:
//
//   - [WithBrokers] and [WithClientID] say where to connect and who you are.
//   - [WithConsumerGroup] makes the client a group member; [Consume] needs it.
//   - [WithDialTimeout], [WithDeliveryTimeout] and [WithShutdownTimeout] bound the slow paths.
//   - [WithProduceRetry] and [WithProduceBreaker] add the opt-in produce layers (see Producing).
//   - [WithKgoOptions] appends raw franz-go options after titen's, so they win: SASL, TLS, a transactional ID,
//     kgo.ConsumeResetOffset, or anything titen has no option for.
//
// [Consume] takes [ConsumeOption] values: [WithConcurrency], [WithMaxPollRecords], [WithHandlerTimeout],
// [WithConsumeRetry], [WithConsumeBreaker], [WithDeadLetter], [WithSkipFailed] and [WithLinkedTrace].
//
// The retry and breaker options take the shared [retry.Config] and [breaker.Config], the same types and defaults
// [github.com/jangkau-solusi-digital/titen/http/client] uses. Zero fields keep their defaults; MaxRetryAfter is HTTP-only and
// ignored here.
//
// # Defaults
//
// Zero options give you a client that is safe to run in production:
//
//   - Brokers: KAFKA_BROKERS (comma-separated), else 127.0.0.1:9092 ([DefaultBrokers]), so the same binary works
//     on a laptop and in a cluster.
//   - Client ID: the service name, OTEL_SERVICE_NAME or the binary name, so broker logs and quotas name your
//     service.
//   - Dial timeout 5s ([DefaultDialTimeout]), half franz-go's 10s: a dead broker is skipped sooner.
//   - Startup ping, 10s at most ([DefaultPingTimeout]): NewClient asks a broker for metadata, so a wrong address
//     fails at startup instead of on the first record.
//   - Idempotent producer with acks=all and lz4 compression: no duplicates from franz-go's own retries, no record
//     lost when a leader dies, and smaller batches on the wire.
//   - Delivery timeout 30s ([DefaultDeliveryTimeout]), franz-go's own retries included. franz-go's default is
//     unlimited, which makes ProduceSync hang forever while the cluster is down.
//   - Produce retry: off. Turned on, 3 attempts with 100ms→2s full-jitter backoff and a retry budget of 20% of
//     records plus 10 per 10s, so retries can't multiply an outage.
//   - Produce breaker: off. Turned on, one per topic; it opens at 50% failures over at least 20 records in 10s,
//     stays open 30s, then lets 3 probes through.
//   - Commits: only records your handler finished (AutoCommitMarks), every 5s, on revoke and on stop:
//     at-least-once delivery, never a skipped record.
//   - Rebalances wait for the current poll's records (BlockRebalanceOnPoll), so an offset is never committed for a
//     partition that already moved to another member.
//   - A new group starts at the earliest offset, so a new consumer doesn't silently miss records produced before
//     it first joined. Change it with WithKgoOptions(kgo.ConsumeResetOffset(...)).
//   - Concurrency 1 partition at a time ([DefaultConcurrency]); records of one partition are always in order.
//   - 500 records per poll ([DefaultMaxPollRecords]), so one poll can't hold a rebalance for long.
//   - Handler timeout 30s per attempt ([DefaultHandlerTimeout]): a hung handler would otherwise block its
//     partition and the group's rebalances.
//   - Consume retry and consume breaker: off, with the same shapes as the produce ones when turned on.
//   - A record that still fails stops Consume and stays uncommitted (see Consuming): a crash loop is loud, a
//     silently skipped payment is not.
//   - The consumer span is a child of the producer's span (one trace end to end); [WithLinkedTrace] links instead.
//   - Shutdown timeout 5s ([DefaultShutdownTimeout]), so a stuck broker can't hold up a deploy.
//
// # Producing
//
// [Client.Produce] and [Client.ProduceSync] wrap franz-go's. They set the record's context to yours (kotel then
// starts the "<topic> publish" span as its child and writes traceparent/tracestate headers), and add
// titen.RequestID(ctx) as the X-Request-Id header ([RequestIDHeader]) unless the record already has one. That is
// the header the HTTP modules use, so one ID follows a request from the edge through every topic.
//
// A produce goes like this: add X-Request-Id and the trace context; ask the topic's breaker (an open one fails the
// record with [ErrCircuitOpen] at once); hand the record to franz-go, which retries leader moves and broker
// timeouts inside the delivery timeout; when franz-go gives up, produce it again after a backoff while retries are
// left; then call your promise with the final result.
//
// The two opt-in layers:
//
//   - [WithProduceRetry]: titen's retry is the second line, for records franz-go gave up on with an error that may
//     pass (delivery timeout, retries exhausted, retriable broker or network error). A record that timed out may
//     already be written, so a retry can duplicate it: consumers must be idempotent anyway.
//   - [WithProduceBreaker]: one breaker per topic (a client talks to one cluster). It counts each logical produce
//     once, after retries; only timeouts and retriable broker or network errors are failures. While it is open,
//     records fail at once with [ErrCircuitOpen] instead of filling the producer buffer. ErrCircuitOpen is
//     [breaker.ErrOpen], so errors.Is works with either name.
//
// # Consuming
//
// [Consume] polls the group, splits each poll by partition and runs every record through titen.Run, so each one
// gets:
//
//   - A consumer span "process <topic>", a child of the producer's span (one trace end to end, and the tail
//     sampler keeps or drops the whole flow together). [WithLinkedTrace] starts a new trace linked to the producer
//     instead, for fan-outs where one request produces thousands of records.
//   - The request ID from X-Request-Id in ctx (titen.RequestID) and on every log line as request_id.
//   - One canonical log line with topic, partition, offset, consumer_group, key_hash (a short SHA-256 of the key)
//     and kafka_outcome, plus any log.Add field from your handler. Never the value, never the raw key.
//   - Panic recovery, and a handler ctx that is not cancelled when Consume stops: in-flight records finish.
//
// Offsets are committed only for records that are done (success, dead-lettered or skipped): at-least-once
// delivery, so make handlers idempotent. Records of one partition are handled in order; WithConcurrency(n) handles
// n partitions at once.
//
// When a handler fails:
//
//  1. [WithConsumeRetry] retries it with full-jitter backoff (within a retry budget). Wrap an error with
//     [Permanent] to skip the retries for input that will never work.
//  2. Then WithDeadLetter(topic) produces the record (key, value, headers, plus the [HeaderDLQTopic],
//     [HeaderDLQPartition], [HeaderDLQOffset], [HeaderDLQError] and [HeaderDLQAttempts] headers) to the
//     dead-letter topic, commits it and moves on.
//  3. Without a dead-letter topic, Consume stops and returns the error, leaving the record uncommitted: the next
//     member (or your restarted pod) gets it again. [WithSkipFailed] logs, counts and commits the record instead.
//
// [WithConsumeBreaker] puts a breaker around handler attempts. When it opens (your database is down), Consume
// pauses fetching and waits for the breaker instead of burning through records and filling the dead-letter topic;
// it resumes once the breaker lets probes through. Keep its OpenTimeout well under the group's rebalance timeout
// (60s): a consumer waiting on an open breaker holds up rebalances.
//
// # Telemetry
//
// kotel provides the "<topic> publish" producer spans (no key, no value) and the messaging.kafka.* metrics:
// records and bytes produced and fetched, broker connects, read and write errors. titen adds, under [ScopeName]:
//
//   - "process <topic>" consumer spans with semconv messaging.* attributes, titen.request.id, the key hash and a
//     span event per retry.
//   - titen.kafka.produce.duration{messaging.destination.name, outcome}: Produce to acknowledgement, in seconds.
//   - titen.kafka.produce.retry.attempts and titen.kafka.consume.retry.attempts{outcome}: retries made, or
//     skipped because of the budget or the deadline.
//   - titen.kafka.produce.breaker.state (per topic), titen.kafka.produce.breaker.rejections and
//     titen.kafka.consume.breaker.state (per group): 0 closed, 1 half-open, 2 open (fetching paused).
//   - titen.kafka.consume.records{outcome}: success, dead_lettered, skipped or failed.
//   - titen.kafka.consume.commits{outcome}: automatic and final commits.
//   - titen.kafka.consume.lag{messaging.destination.partition.id}: records behind the high watermark.
//   - titen.run.duration{titen.run.name="process <topic>"} from titen.Run.
//
// # Shutdown
//
// Cancel Consume's context first: it finishes the records in flight, commits them and returns. Then call
// Shutdown(ctx, c): it rejects new records with [ErrClientClosed], waits for records in flight (titen retries
// included), commits marked offsets, leaves the group and closes the client, all within the shutdown timeout
// ([WithShutdownTimeout], default 5s) or ctx's deadline, whichever is sooner.
//
// [Check] is a readiness check: pass it to server.WithReadinessCheck (github.com/jangkau-solusi-digital/titen/http/server) and
// /readyz reports the server not ready while no broker answers.
//
// # Gotchas
//
//   - Build the client after titen.Setup: kotel binds the tracer and meter providers when the client is built.
//   - The handler's ctx is built from scratch for each record: it keeps the logger of Consume's ctx (and its
//     log.With fields) but not other values, so each record gets its own span and canonical line even when
//     Consume runs inside a titen.Run or a group task.
//   - Spans and logs never carry record values. The key appears only as key_hash, which correlates records with
//     the same key; it is not a secret (short keys can be guessed from it).
//   - Retries, titen's or franz-go's, can write a record twice: Kafka is at-least-once, so consumers must be
//     idempotent.
package kafka
