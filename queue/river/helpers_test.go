package titenriver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/log"
	titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
	"github.com/jangkau-solusi-digital/titen/queue/river/internal/mocks/rivermock"
)

// testSchema keeps River's tables away from anything else in the test database.
const testSchema = "titen_river_test"

// jobKind is the kind of every test job; its span is "river.job titen_test".
const jobKind = "titen_test"

var (
	migrateOnce sync.Once
	errMigrate  error
	queueSeq    atomic.Int64
)

// testArgs tells the test worker what to do.
type testArgs struct {
	Mode string `json:"mode"`
}

// Kind implements river.JobArgs.
func (testArgs) Kind() string { return jobKind }

// harness is a started River worker client on its own queue, plus what the worker saw.
type harness struct {
	client *river.Client[pgx.Tx]
	pool   *pgxpool.Pool
	events <-chan *river.Event
	seen   chan context.Context
	panics atomic.Int64
	queue  string
}

// newPool opens a pool on the test database with River's schema migrated.
func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testenv.PostgresDSN(t, pgx.Connect))
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(pool.Close)

	migrateOnce.Do(func() { errMigrate = migrate(ctx, pool) })
	if !assert.NoError(t, errMigrate) {
		t.FailNow()
	}

	return pool
}

// migrate creates the test schema and runs River's migrations in it.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+testSchema); err != nil {
		return err
	}

	m, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Schema: testSchema})
	if err != nil {
		return err
	}

	_, err = m.Migrate(ctx, rivermigrate.DirectionUp, nil)

	return err
}

// startWorker starts a River client working a fresh queue with the test worker and titen's plugins.
func startWorker(t *testing.T, opts ...titenriver.Option) *harness {
	t.Helper()

	h := &harness{
		pool:  newPool(t),
		seen:  make(chan context.Context, 10),
		queue: fmt.Sprintf("titen_q%d_%d", time.Now().UnixNano(), queueSeq.Add(1)),
	}

	workers := river.NewWorkers()
	river.AddWorker(workers, river.WorkFunc(h.work))

	client, err := river.NewClient(riverpgxv5.New(h.pool), titenriver.Config(&river.Config{
		ErrorHandler: h.errorHandler(t),
		Queues:       map[string]river.QueueConfig{h.queue: {MaxWorkers: 2}},
		Schema:       testSchema,
		TestOnly:     true,
		Workers:      workers,
	}, opts...))
	if !assert.NoError(t, err) {
		t.FailNow()
	}

	events, cancel := client.Subscribe(river.EventKindJobCompleted, river.EventKindJobFailed,
		river.EventKindJobCancelled, river.EventKindJobSnoozed)
	if !assert.NoError(t, client.Start(context.Background())) {
		t.FailNow()
	}
	t.Cleanup(func() {
		cancel()

		ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = client.Stop(ctx)
	})

	h.client, h.events = client, events

	return h
}

// errorHandler is a River error handler that counts the panics River reports.
func (h *harness) errorHandler(t *testing.T) *rivermock.ErrorHandler {
	t.Helper()

	eh := rivermock.NewErrorHandler(t)
	eh.EXPECT().HandleError(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	eh.EXPECT().HandlePanic(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, *rivertype.JobRow, any, string) *river.ErrorHandlerResult {
			h.panics.Add(1)
			return nil
		}).Maybe()

	return eh
}

// opts returns insert options that put a job on the harness' queue.
func (h *harness) opts(maxAttempts int) *river.InsertOpts {
	return &river.InsertOpts{Queue: h.queue, MaxAttempts: maxAttempts}
}

// wait returns the event that settled job id.
func (h *harness) wait(t *testing.T, id int64) *river.Event {
	t.Helper()

	timeout := time.After(20 * time.Second)

	for {
		select {
		case ev := <-h.events:
			if ev.Job.ID == id {
				return ev
			}
		case <-timeout:
			t.Fatalf("job %d did not settle", id)

			return nil
		}
	}
}

// rawField returns one top-level field of a job's metadata.
func rawField(t *testing.T, metadata []byte, key string) json.RawMessage {
	t.Helper()

	var obj map[string]json.RawMessage
	assert.NoError(t, json.Unmarshal(metadata, &obj))

	return obj[key]
}

// work is the test worker: it records its context and does what the job's mode says.
func (h *harness) work(ctx context.Context, job *river.Job[testArgs]) error {
	h.seen <- ctx
	log.Info(ctx, "worker ran")

	switch job.Args.Mode {
	case "fail":
		return errors.New("smtp: connection refused")
	case "panic":
		panic("boom")
	case "cancel":
		return river.JobCancel(errors.New("order deleted"))
	case "snooze":
		return river.JobSnooze(time.Hour)
	default:
		return nil
	}
}
