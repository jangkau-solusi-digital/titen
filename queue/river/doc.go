// Package titenriver makes River jobs feel like a continuation of the request that enqueued them: the job sees
// the same request ID, links to the same trace, and every attempt gets its own span, duration metric and one
// canonical log line. It's middleware only. River already retries, schedules and discards jobs, so titen doesn't
// touch any of that.
//
// # Quick start
//
// Pass your River config through [Config], after titen.Setup:
//
//	import (
//		"context"
//		"os"
//
//		"github.com/riverqueue/river"
//		"github.com/riverqueue/river/riverdriver/riverpgxv5"
//
//		"github.com/jangkau-solusi-digital/titen"
//		titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
//		titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
//	)
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx) // first: otelriver binds to its meter
//		if err != nil {
//			return err
//		}
//		defer tel.Shutdown(context.WithoutCancel(ctx))
//
//		pool, err := titenpgx.NewPool(ctx, os.Getenv("DATABASE_URL"))
//		if err != nil {
//			return err
//		}
//		defer titenpgx.Shutdown(context.WithoutCancel(ctx), pool)
//
//		workers := river.NewWorkers()
//		river.AddWorker(workers, &SendReceiptWorker{})
//
//		jobs, err := river.NewClient(riverpgxv5.New(pool), titenriver.Config(&river.Config{
//			Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 50}},
//			Workers: workers,
//		}))
//		if err != nil {
//			return err
//		}
//
//		if err := jobs.Start(ctx); err != nil {
//			return err
//		}
//
//		<-ctx.Done()
//
//		return jobs.Stop(context.WithoutCancel(ctx)) // before the pool and telemetry close
//	}
//
// Then insert from a handler as usual. Nothing else changes in your workers:
//
//	_, err := jobs.Insert(ctx, SendReceiptArgs{OrderID: o.ID}, nil) // ctx: the request's context
//
// In the worker, titen.RequestID(ctx) is the request's ID, log.Info(ctx, ...) lines carry request_id and job_id, and
// an outbound call through titen's http/client forwards X-Request-Id. Grep one ID, get the request and its jobs.
//
// # What happens on insert
//
// [Config] adds titen's middleware to river.Config.Plugins. River runs it for Insert, InsertTx, InsertMany,
// InsertManyTx and the InsertManyFast variants. When the insert happens inside a span, it starts a producer span
// "river.insert <kind>" (with messaging.batch.message_count for a batch) and writes into each job's metadata:
//
//   - traceparent and tracestate (and baggage), from the global propagator, at the top level: the same keys
//     otelriver uses, so the two interoperate;
//   - "titen": {"request_id": ..., "log": {...}}: titen.RequestID(ctx) and the [WithLogFields] fields.
//
// Your own metadata keys are kept.
//
// # What happens on work
//
// Each attempt runs as a titen.Run named "river.job <kind>" (span kind consumer):
//
//   - the request ID comes back on ctx (titen.WithRequestID) and on the logger as request_id; a job inserted
//     outside any request gets "river-job-<id>", the same for every attempt;
//   - the span links to the inserting span; attributes: messaging.system=river, messaging.operation.type=process,
//     messaging.destination.name (queue), messaging.message.id (job ID), river.job.kind, river.job.attempt,
//     river.job.max_attempts;
//   - titen.run.duration{titen.run.name="river.job <kind>", titen.run.outcome};
//   - one "run finished" line with run, outcome, duration_ms, request_id, job_id, job_kind, job_queue,
//     job_attempt, job_max_attempts and every log.Add field. Job args are never logged: log what you need by ID.
//
// The worker's error goes back to River untouched, so retries and discards work as before. An error marks the
// span and the run failed. river.JobCancel and river.JobSnooze are flow control, not failures: the span stays OK,
// gets river.job.cancelled or river.job.snoozed, and the line says job_outcome=cancelled or snoozed. A panic is
// recorded by titen (span exception with the stack, error line) and then re-raised, so River still sees a panic
// (ErrorHandler.HandlePanic, the attempt's stack trace). A failure on the last attempt calls titen.KeepTrace, so
// the tail sampler keeps the trace of every discarded job.
//
// # Links, not parents
//
// By default every attempt starts its own trace and links to the span that inserted the job. Jobs can run
// minutes or days later and retry 25 times; as children they would stretch the request's trace across all of it
// and tie their sampling to the request's. Tempo and Jaeger show the link on the job span. If your jobs are short
// and you'd rather see them inside the request's trace, use [WithParentSpan].
//
// # Transactional enqueue from sqlx
//
// To insert a job in the same transaction as a sqlx write, use River's database/sql driver on the same *sql.DB
// with an insert-only client (no Queues, never started). Give it Config too, or its jobs carry nothing:
//
//	inserter, err := river.NewClient(
//		riverdatabasesql.New(db.DB),
//		titenriver.Config(&river.Config{}),
//	)
//
// sqlx.Tx embeds *sql.Tx, so pass tx.Tx to InsertTx:
//
//	import (
//		"context"
//		"database/sql"
//
//		"github.com/jmoiron/sqlx"
//		"github.com/riverqueue/river"
//	)
//
//	func createOrder(ctx context.Context, db *sqlx.DB, inserter *river.Client[*sql.Tx], o Order) error {
//		tx, err := db.BeginTxx(ctx, nil)
//		if err != nil {
//			return err
//		}
//		defer tx.Rollback() // no-op after Commit
//
//		_, err = tx.NamedExecContext(ctx, "INSERT INTO orders (id, status) VALUES (:id, :status)", o)
//		if err != nil {
//			return err
//		}
//
//		_, err = inserter.InsertTx(ctx, tx.Tx, SendReceiptArgs{OrderID: o.ID}, nil)
//		if err != nil {
//			return err
//		}
//
//		return tx.Commit() // the job exists only if the order does
//	}
//
// The worker client (riverpgxv5 on titensqlx.Pool(db)) picks it up with the request ID and trace link intact.
//
// # Configuration
//
// [Config] and [Plugins] take [Option] values:
//
//   - [WithLogFields]: copy a few string fields (tenant, route, ...) from the inserting context into the job;
//     they land on every line the job logs. Bounded to [MaxLogFields] fields of [MaxLogFieldBytes] each. Metadata
//     is plain text in Postgres: no secrets, no personal data.
//   - [WithParentSpan]: job spans become children of the inserting span (see above).
//   - [WithoutRiverMetrics]: leave out otelriver.
//
// [Plugins] returns the same plugins without touching anything else, if you build river.Config yourself and want
// to keep River's fetch settings and logger.
//
// # Defaults
//
// Config only fills fields you left zero:
//
//   - FetchCooldown 5ms ([DefaultFetchCooldown]; River: 100ms). River fetches at most once per cooldown per
//     queue, so its default caps a client at about MaxWorkers / 100ms: 1k jobs/s with 100 workers. 5ms lifts that
//     cap twentyfold, at the cost of more frequent (cheap) fetch queries while the queue is busy.
//   - FetchPollInterval 100ms ([DefaultFetchPollInterval]; River: 1s), never below FetchCooldown. Polling is the
//     fallback when a LISTEN notification is missed or the driver has none; 100ms bounds that latency at ten idle
//     queries a second per queue.
//   - Logger: titen's logger (log.Slog), so River's own lines are JSON like the rest.
//   - otelriver on, with tracing off: River's queue and fetch metrics are worth having, and its spans would only
//     double titen's.
//
// The options' own defaults:
//
//   - Job spans link to the inserting span and start a new trace per attempt (see Links, not parents).
//   - No extra log fields: what goes into job metadata is your call, since it is stored in plain text.
//   - Job args never reach logs or spans: they often hold personal data. Log what you need by ID with log.Add.
//
// # Telemetry
//
// titen's spans and titen.run.duration cover tracing and per-kind latency, and titen.river.insert.jobs
// {river.job.kind, messaging.destination.name, outcome} counts inserted jobs by kind and queue, under [ScopeName].
// otelriver (github.com/riverqueue/rivercontrib/otelriver) adds River's own metrics: river.insert_count,
// river.insert_many_duration_histogram, river.work_count and river.work_duration_histogram by kind, queue and
// status (ok, error, panic, plus cancel and snooze), and river.job_get_available_* for fetch latency and batch
// size. Its spans are turned off, since titen's already cover inserts and attempts.
//
// otelriver also labels work metrics with the attempt, the priority and the job's tags. Plugins drops those (and
// anything else outside kind, queue, status, cancel, snooze and unique_skipped_as_duplicate) before they reach the
// MeterProvider: each retry and each tag combination would otherwise be a new series. They stay on the job span.
//
// # Shutdown
//
// titenriver starts nothing of its own, so there is nothing of it to stop. Stop River (jobs.Stop) before closing
// the pool and before titen's telemetry shuts down, so the last attempts still finish and report. With defers,
// that is the reverse of the order you built them in:
//
//	defer tel.Shutdown(context.WithoutCancel(ctx))
//	defer titenpgx.Shutdown(context.WithoutCancel(ctx), pool)
//	defer jobs.Stop(context.WithoutCancel(ctx)) // runs first
//
// # Gotchas
//
//   - Call Config (or Plugins) after titen.Setup: otelriver binds the MeterProvider when it's built.
//   - Give every client Config, insert-only ones included: metadata is written by the inserting client.
//   - Size the pool for River: busy workers hold connections, and River's LISTEN connection is hijacked from it.
//   - Job metadata is plain text in Postgres: keep secrets and personal data out of WithLogFields.
package titenriver
