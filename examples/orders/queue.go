package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jmoiron/sqlx"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/twmb/franz-go/pkg/kgo"

	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/queue/cron"
	"github.com/jangkau-solusi-digital/titen/queue/kafka"
	titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
)

// Background work in this example, all observed by titen:
//
//	POST /orders ──(same tx)──▶ River job order.confirm ──▶ Kafka orders.confirmed ──▶ consumer marks the order
//	cron: orders.reconcile every 5s (fails every 5th run), pricing.warmup every 10s (calls the pricing API)
const (
	confirmedTopic = "orders.confirmed"
	consumerGroup  = "orders-example"
)

// errLedgerMismatch is the failure orders.reconcile reports on every fifth run, so dashboards have errors to show.
var errLedgerMismatch = errs.Define(errs.Internal, "ledger mismatch")

// confirmArgs is the River job inserted with every order.
type confirmArgs struct {
	OrderID string `json:"order_id"`
}

// confirmedEvent is the Kafka message value.
type confirmedEvent struct {
	OrderID string `json:"order_id"`
}

// confirmWorker publishes the order to Kafka; River retries it if Kafka is down.
type confirmWorker struct {
	river.WorkerDefaults[confirmArgs]
	kc *kafka.Client
}

// queues holds the River clients: workers on the shared pgx pool, and an insert-only client on database/sql so
// handlers can enqueue inside their sqlx transaction.
type queues struct {
	workers  *river.Client[pgx.Tx]
	inserter *river.Client[*sql.Tx]
}

// startQueues migrates River's tables, builds both clients and starts the workers. The workers run on a context
// that outlives ctx, so a shutdown signal doesn't abandon a job halfway: workers.Stop drains them.
func startQueues(ctx context.Context, db *sqlx.DB, kc *kafka.Client) (*queues, error) {
	pool := titensqlx.Pool(db)

	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return nil, errs.Wrap(err, "build river migrator")
	}

	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return nil, errs.Wrap(err, "migrate river")
	}

	workers := river.NewWorkers()
	river.AddWorker(workers, &confirmWorker{kc: kc})

	workerClient, err := river.NewClient(riverpgxv5.New(pool), titenriver.Config(&river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 10}},
		Workers: workers,
	}))
	if err != nil {
		return nil, errs.Wrap(err, "build river workers")
	}

	inserter, err := river.NewClient(riverdatabasesql.New(db.DB), titenriver.Config(&river.Config{}))
	if err != nil {
		return nil, errs.Wrap(err, "build river inserter")
	}

	if err := workerClient.Start(context.WithoutCancel(ctx)); err != nil {
		return nil, errs.Wrap(err, "start river workers")
	}

	return &queues{workers: workerClient, inserter: inserter}, nil
}

// Kind implements river.JobArgs.
func (confirmArgs) Kind() string { return "order.confirm" }

// Work implements river.Worker.
func (w *confirmWorker) Work(ctx context.Context, job *river.Job[confirmArgs]) error {
	value, err := json.Marshal(confirmedEvent{OrderID: job.Args.OrderID})
	if err != nil {
		return errs.Wrap(err, "encode confirmed event")
	}

	log.Add(ctx, log.Str("order_id", job.Args.OrderID))

	rec := &kgo.Record{Topic: confirmedTopic, Key: []byte(job.Args.OrderID), Value: value}

	return errs.Wrap(w.kc.ProduceSync(ctx, rec).FirstErr(), "produce %s", confirmedTopic)
}

// consumeConfirmed marks orders as confirmed when their event arrives. Each record runs as a titen.Run with the
// request ID of the HTTP request that created the order.
func consumeConfirmed(ctx context.Context, db *sqlx.DB, kc *kafka.Client) {
	err := kafka.Consume(ctx, kc, func(ctx context.Context, r *kgo.Record) error {
		var ev confirmedEvent
		if err := json.Unmarshal(r.Value, &ev); err != nil {
			return kafka.Permanent(err)
		}

		log.Add(ctx, log.Str("order_id", ev.OrderID))
		_, err := db.ExecContext(ctx, `-- name: Order/Confirm
			UPDATE example_orders SET confirmed_at = now() WHERE id = $1`, ev.OrderID)

		return errs.Wrap(err, "confirm order %s", ev.OrderID)
	}, kafka.WithSkipFailed())
	if err != nil && ctx.Err() == nil {
		log.Error(ctx, "consumer stopped", log.Err(err))
	}
}

// schedule registers the cron jobs.
func schedule(db *sqlx.DB, a *api) (*cron.Scheduler, error) {
	s, err := cron.NewScheduler()
	if err != nil {
		return nil, errs.Wrap(err, "build scheduler")
	}

	run := 0
	if _, err := s.Every(5*time.Second, "orders.reconcile", func(ctx context.Context) error {
		run++
		return reconcile(ctx, db, run)
	}); err != nil {
		return nil, errs.Wrap(err, "schedule orders.reconcile")
	}

	if _, err := s.Every(10*time.Second, "pricing.warmup", func(ctx context.Context) error {
		_, err := a.fetchPrice(ctx, "sku-1") // X-Request-Id: this run's ID
		return err
	}); err != nil {
		return nil, errs.Wrap(err, "schedule pricing.warmup")
	}

	return s, nil
}

// reconcile counts the orders and fails on purpose every fifth run.
func reconcile(ctx context.Context, db *sqlx.DB, run int) error {
	var total, confirmed int
	if err := db.GetContext(ctx, &total, `-- name: Order/CountAll
		SELECT count(*) FROM example_orders`); err != nil {
		return errs.Wrap(err, "count orders")
	}

	if err := db.GetContext(ctx, &confirmed, `-- name: Order/CountConfirmed
		SELECT count(*) FROM example_orders WHERE confirmed_at IS NOT NULL`); err != nil {
		return errs.Wrap(err, "count confirmed orders")
	}

	log.Add(ctx, log.Int("orders", total), log.Int("confirmed", confirmed), log.Int("tick", run))

	if run%5 == 0 {
		return log.WithStack(errLedgerMismatch)
	}

	return nil
}
