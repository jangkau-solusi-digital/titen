package cron_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-co-op/gocron/v2"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/queue/cron"
)

// A service sets up telemetry first, then the scheduler, and runs jobs until it is told to stop.
func Example() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "scheduler stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx) // first: job spans and metrics bind to its providers
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	s, err := cron.NewScheduler()
	if err != nil {
		return errs.Wrap(err, "create scheduler")
	}
	defer func() { _ = s.Shutdown(context.WithoutCancel(ctx)) }() // waits up to 5s for running jobs

	// Every run: a span "orders.expire", one log line, titen.run.duration, a fresh request ID.
	_, err = s.Every(time.Minute, "orders.expire", func(ctx context.Context) error {
		log.Add(ctx, log.Int("orders_expired", 12)) // lands on the run's canonical line

		return nil
	})
	if err != nil {
		return errs.Wrap(err, "schedule orders.expire")
	}

	s.Start()
	<-ctx.Done() // run jobs until SIGINT or SIGTERM

	return nil
}

// NewScheduler runs in UTC and waits 5s for running jobs on Shutdown; both can change.
func ExampleNewScheduler() {
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		return
	}

	s, err := cron.NewScheduler(
		cron.WithLocation(jakarta),               // default UTC
		cron.WithShutdownTimeout(30*time.Second), // default 5s
	)
	if err != nil {
		return
	}

	defer func() { _ = s.Shutdown(context.Background()) }()
}

// Cron takes 5 fields, 6 with seconds first, a descriptor ("@hourly") or a "CRON_TZ=" prefix.
func ExampleScheduler_Cron() {
	s, err := cron.NewScheduler()
	if err != nil {
		return
	}
	defer func() { _ = s.Shutdown(context.Background()) }()

	// 5 fields: minute hour day month weekday.
	_, _ = s.Cron("0 2 * * *", "reports.nightly", buildReports)

	// 6 fields: seconds first.
	_, err = s.Cron("*/30 * * * * *", "cache.refresh", refreshCache)
	fmt.Println(err)
	// Output: <nil>
}

// Add takes any gocron job definition, for schedules Every and Cron don't cover.
func ExampleScheduler_Add() {
	s, err := cron.NewScheduler()
	if err != nil {
		return
	}
	defer func() { _ = s.Shutdown(context.Background()) }()

	// Any gocron job definition works; gocron job options too.
	monday9am := gocron.WeeklyJob(1,
		gocron.NewWeekdays(time.Monday),
		gocron.NewAtTimes(gocron.NewAtTime(9, 0, 0)),
	)

	_, err = s.Add(monday9am, "digest.weekly", sendDigest, gocron.WithTags("email"))
	fmt.Println(err)
	// Output: <nil>
}

// errLockHeld means another replica runs the job right now.
var errLockHeld = errors.New("lock held by another replica")

// pgLocker is a gocron.Locker on Postgres session advisory locks: one replica runs each job, the others skip it.
// It holds a dedicated connection per lock, because advisory locks belong to the session that took them.
type pgLocker struct{ db *sql.DB }

// pgLock is a held advisory lock and the connection that holds it.
type pgLock struct {
	conn *sql.Conn
	key  int64
}

// Lock tries the job's lock without waiting.
func (l pgLocker) Lock(ctx context.Context, job string) (gocron.Lock, error) {
	conn, err := l.db.Conn(ctx)
	if err != nil {
		return nil, err
	}

	key := lockKey(job)

	var ok bool

	err = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&ok)
	if err != nil || !ok {
		_ = conn.Close()

		return nil, errors.Join(errLockHeld, err)
	}

	return pgLock{conn: conn, key: key}, nil
}

// Unlock releases the lock and returns the connection to the pool.
func (k pgLock) Unlock(ctx context.Context) error {
	defer func() { _ = k.conn.Close() }()

	_, err := k.conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", k.key)

	return err
}

// WithLocker runs each job on one replica at a time. pgLocker above is a Postgres advisory-lock Locker.
func ExampleWithLocker() {
	var db *sql.DB // your pool, e.g. the .DB of titensqlx.Open

	s, err := cron.NewScheduler(cron.WithLocker(pgLocker{db: db}))
	if err != nil {
		return
	}
	defer func() { _ = s.Shutdown(context.Background()) }()

	_, _ = s.Every(5*time.Minute, "invoices.close", closeInvoices)
}

// Every runs at a fixed interval; the first run is one interval after Start unless you ask for it right away.
func ExampleScheduler_Every() {
	s, err := cron.NewScheduler()
	if err != nil {
		return
	}
	defer func() { _ = s.Shutdown(context.Background()) }()

	_, err = s.Every(5*time.Minute, "cache.refresh", refreshCache,
		gocron.WithStartAt(gocron.WithStartImmediately()),
	)
	fmt.Println(err)
	// Output: <nil>
}

// WithSchedulerOptions passes raw gocron options, applied after titen's so they win.
func ExampleWithSchedulerOptions() {
	s, err := cron.NewScheduler(
		cron.WithSchedulerOptions(gocron.WithLimitConcurrentJobs(2, gocron.LimitModeReschedule)),
	)
	if err != nil {
		return
	}
	defer func() { _ = s.Shutdown(context.Background()) }()
}

func lockKey(job string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("cron:" + job))

	return int64(h.Sum64())
}

func buildReports(context.Context) error  { return nil }
func refreshCache(context.Context) error  { return nil }
func sendDigest(context.Context) error    { return nil }
func closeInvoices(context.Context) error { return nil }
