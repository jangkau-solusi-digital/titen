package titenriver_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
)

// SendReceiptArgs are the args of an example job: IDs only, never the data itself.
type SendReceiptArgs struct {
	OrderID string `json:"order_id"`
}

// Kind implements river.JobArgs.
func (SendReceiptArgs) Kind() string { return "email.send_receipt" }

// SendReceiptWorker is an example worker.
type SendReceiptWorker struct {
	river.WorkerDefaults[SendReceiptArgs]
}

// Work implements river.Worker. ctx carries the enqueuing request's ID, and the job span is already started.
func (w *SendReceiptWorker) Work(ctx context.Context, job *river.Job[SendReceiptArgs]) error {
	log.Add(ctx, log.Str("order_id", job.Args.OrderID)) // on this attempt's canonical line
	log.Info(ctx, "sending receipt")                    // request_id and job_id included

	return nil
}

// A worker service: telemetry first, then the pool and the River client, then work until told to stop.
func Example() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "worker stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: otelriver binds to its meter
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	// titen/db/pgx's NewPool gives you a traced pool with safe limits.
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return errs.Wrap(err, "connect to postgres")
	}
	defer pool.Close()

	workers := river.NewWorkers()
	river.AddWorker(workers, &SendReceiptWorker{})

	jobs, err := river.NewClient(riverpgxv5.New(pool), titenriver.Config(&river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 50}},
		Workers: workers,
	}))
	if err != nil {
		return errs.Wrap(err, "create river client")
	}

	if err := jobs.Start(ctx); err != nil {
		return errs.Wrap(err, "start river")
	}
	// Deferred last, so River stops before the pool and telemetry close.
	defer func() {
		if err := jobs.Stop(context.WithoutCancel(ctx)); err != nil {
			log.Warn(ctx, "stop river", log.Err(err))
		}
	}()

	// In an HTTP handler, ctx is the request's: the job gets its request ID and a link to its span.
	if _, err := jobs.Insert(ctx, SendReceiptArgs{OrderID: "ord_42"}, nil); err != nil {
		return errs.Wrap(err, "enqueue receipt")
	}

	<-ctx.Done() // work jobs until SIGINT or SIGTERM

	return nil
}

// Config adds titen's plugins and fills River's fetch settings and logger where you left them zero.
func ExampleConfig() {
	cfg := titenriver.Config(&river.Config{
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 100}},
	})

	fmt.Println(cfg.FetchCooldown, cfg.FetchPollInterval, len(cfg.Plugins))
	// Output: 5ms 100ms 2
}

// Plugins is for a river.Config you build yourself: River keeps its own fetch settings and logger.
func ExamplePlugins() {
	cfg := &river.Config{
		Plugins: titenriver.Plugins(titenriver.WithoutRiverMetrics()),
	}

	_ = cfg
}

// WithLogFields copies a few string fields from the inserting context into the job, onto every line it logs.
// Job metadata is plain text in Postgres: no secrets, no personal data.
func ExampleWithLogFields() {
	type tenantKey struct{}

	tenantField := func(ctx context.Context) map[string]string {
		tenant, _ := ctx.Value(tenantKey{}).(string)
		if tenant == "" {
			return nil
		}

		return map[string]string{"tenant": tenant}
	}

	cfg := titenriver.Config(&river.Config{}, titenriver.WithLogFields(tenantField))

	_ = cfg
}

// WithParentSpan makes job spans children of the inserting span, for short jobs you want inside the request's
// trace. By default each attempt starts its own trace, linked to the inserting span.
func ExampleWithParentSpan() {
	cfg := titenriver.Config(&river.Config{}, titenriver.WithParentSpan())

	_ = cfg
}

// An insert-only client on database/sql enqueues a job in the same transaction as your write.
func Example_insertTx() {
	ctx := context.Background()

	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL")) // or the .DB of titensqlx.Open
	if err != nil {
		return
	}
	defer func() { _ = db.Close() }()

	inserter, err := river.NewClient(riverdatabasesql.New(db), titenriver.Config(&river.Config{}))
	if err != nil {
		return
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, "UPDATE orders SET status = 'paid' WHERE id = $1", "ord_42")
	if err != nil {
		return
	}

	if _, err := inserter.InsertTx(ctx, tx, SendReceiptArgs{OrderID: "ord_42"}, nil); err != nil {
		return
	}

	_ = tx.Commit() // the job exists only if the order update does
}
