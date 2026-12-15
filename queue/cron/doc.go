// Package cron runs scheduled jobs that you can actually see: every run gets its own span, its own request
// ID, one canonical log line and a duration metric, a slow run never piles up on top of itself, a panic never takes
// the process down, and shutdown waits for the job that's running.
//
// It's a thin layer on github.com/go-co-op/gocron/v2: each job runs inside [github.com/jangkau-solusi-digital/titen.Run], and
// the scheduler starts with defaults that are safe in production.
//
// # Quick start
//
// Call titen.Setup first, then build the scheduler and add jobs:
//
//	import (
//		"context"
//		"time"
//
//		"github.com/jangkau-solusi-digital/titen"
//		"github.com/jangkau-solusi-digital/titen/log"
//		"github.com/jangkau-solusi-digital/titen/queue/cron"
//	)
//
//	func run(ctx context.Context) error {
//		tel, err := titen.Setup(ctx) // first: job spans and metrics bind to its providers
//		if err != nil {
//			return err
//		}
//		defer tel.Shutdown(context.WithoutCancel(ctx))
//
//		s, err := cron.NewScheduler()
//		if err != nil {
//			return err
//		}
//		defer s.Shutdown(context.WithoutCancel(ctx)) // waits for running jobs, up to 5s
//
//		_, err = s.Every(time.Minute, "orders.expire", func(ctx context.Context) error {
//			n, err := expireStaleOrders(ctx) // ctx carries a fresh request ID
//			log.Add(ctx, log.Int("orders_expired", n))
//
//			return err
//		})
//		if err != nil {
//			return err
//		}
//
//		// 5 fields: minute hour day month weekday.
//		if _, err := s.Cron("0 2 * * *", "reports.nightly", buildReports); err != nil {
//			return err
//		}
//
//		// 6 fields: seconds first.
//		if _, err := s.Cron("*/30 * * * * *", "cache.refresh", refreshCache); err != nil {
//			return err
//		}
//
//		s.Start()
//		<-ctx.Done()
//
//		return nil
//	}
//
// [Scheduler.Cron] takes 5 fields, 6 fields with seconds first, a descriptor ("@hourly", "@every 90s") and a
// "CRON_TZ=" prefix. [Scheduler.Every] runs at a fixed interval. [Scheduler.Add] takes any gocron job definition
// (DailyJob, WeeklyJob, MonthlyJob, OneTimeJob...) and any gocron job option. [Scheduler.Unwrap] hands you the
// gocron.Scheduler for everything else (Jobs, RemoveJob, Update).
//
// # Configuration
//
// [NewScheduler] takes [Option] values:
//
//   - [WithLocation]: the time zone cron expressions and daily or weekly jobs are evaluated in.
//   - [WithShutdownTimeout]: how long [Scheduler.Shutdown] waits for running jobs.
//   - [WithLocker] and [WithElector]: run each job on one replica only (see Running on several replicas).
//   - [WithSchedulerOptions]: raw gocron scheduler options (a logger, a concurrency limit, a clock for tests),
//     applied after titen's, so they win.
//
// Per job, pass gocron job options to Cron, Every or Add: gocron.WithStartAt, gocron.WithTags, or
// gocron.WithSingletonMode(gocron.LimitModeWait) to queue a run behind a slow one instead of skipping it.
//
// # What each run gets
//
//   - A span named after the job. It's always a local root, so titen's tail sampler decides per run: failed and
//     slow runs are kept, a random 10% of the rest.
//   - A fresh request ID (a UUIDv7) via titen.WithRequestID: on the span as titen.request.id ([RequestIDAttr]), on
//     every log line as request_id, and sent downstream as X-Request-Id by titen/http/client. Grep one ID, get the
//     whole run.
//   - One "run finished" log line with run, outcome, duration_ms, request_id, trace_id and every log.Add field:
//     info on success, error on failure.
//   - titen.run.duration{titen.run.name, titen.run.outcome}.
//   - Panic recovery: a panic becomes an error (stack on the span and the log line) and the job keeps its schedule.
//
// When a schedule fires, a run whose previous run is still going is skipped as an overlap; with a locker or
// elector, a run another replica holds is skipped as a lock; anything else runs as a titen.Run with a new request
// ID, and the lock is released when it returns.
//
// # Defaults
//
//   - No overlapping runs: if the previous run of a job is still going, the next one is skipped and counted, not
//     queued, so a job slower than its interval can't build an ever-growing backlog.
//   - UTC, not the host's time zone: a schedule means the same thing on a laptop, in a container and after a DST
//     change. A "CRON_TZ=Asia/Jakarta " prefix overrides it per job.
//   - Shutdown waits 5s for running jobs ([DefaultShutdownTimeout]; a sooner ctx deadline wins), so a stuck job
//     can't hold up a deploy.
//   - No distributed locking: every replica runs every job. A single replica needs no lock, and titen doesn't pick
//     your lock storage for you.
//   - Panics are recovered into errors, always: one bad run must not kill the scheduler and every other job.
//   - Anything else keeps gocron's defaults (change it with WithSchedulerOptions).
//
// # Telemetry
//
// On top of what titen.Run records, the scheduler adds two bounded metrics under [ScopeName]. Both carry the job
// name and its schedule ([ScheduleAttr], titen.cron.schedule: the cron expression, "@every 1m0s" for Every,
// "custom" for Add), so a dashboard can show "orders.expire (*/5 * * * *)":
//
//   - titen.cron.skipped{titen.run.name, titen.cron.schedule, titen.cron.reason}: runs that didn't start. reason
//     is [SkipOverlap] (the previous run was still going: the job is slower than its interval) or [SkipLock]
//     (another replica has it).
//   - titen.cron.lag{titen.run.name, titen.cron.schedule}: seconds between a run's scheduled time and its start.
//     A growing lag means the scheduler or the machine is overloaded.
//
// Each run's span carries titen.cron.schedule too, and error status with the exception on a failure or a panic.
// Successes and failures per job are on titen.run.duration{titen.run.name, titen.run.outcome}.
//
// # Running on several replicas
//
// By default each replica runs every job. To run a job once across the fleet, give the scheduler a
// gocron.Locker ([WithLocker]: a lock named after the job around each run, other replicas skip it) or a
// gocron.Elector ([WithElector]: only the leader runs anything). titen stays out of your storage choice: use
// github.com/go-co-op/gocron-redis-lock, an etcd locker, or a Postgres advisory lock, which is a few lines (see
// the WithLocker example):
//
//	s, err := cron.NewScheduler(cron.WithLocker(pgLocker{db: db}))
//
// The lock key is the job name, so keep names stable and unique. Replicas whose clocks drift apart can still both
// run a short job (one after the other); an Elector avoids that.
//
// # Shutdown
//
// [Scheduler.Shutdown] stops scheduling, cancels the context of running jobs and waits for them to return, up to
// the shutdown timeout or ctx's deadline, whichever comes first. Check ctx in long jobs so they stop promptly.
// Call it before titen's own shutdown so the last runs are exported: deferred after titen.Setup, it runs first.
//
// # Testing
//
// Use titentest to assert on what a job records. Shutdown waits for the run, so its span has ended by the time
// you assert:
//
//	import (
//		"context"
//		"testing"
//		"time"
//
//		"github.com/go-co-op/gocron/v2"
//
//		"github.com/jangkau-solusi-digital/titen/queue/cron"
//		"github.com/jangkau-solusi-digital/titen/titentest"
//	)
//
//	func TestExpireJob(t *testing.T) {
//		tt := titentest.New(t)
//
//		s, err := cron.NewScheduler()
//		if err != nil {
//			t.Fatal(err)
//		}
//
//		ran := make(chan struct{})
//		_, err = s.Every(time.Hour, "orders.expire", func(context.Context) error {
//			close(ran)
//
//			return nil
//		}, gocron.WithStartAt(gocron.WithStartImmediately()))
//		if err != nil {
//			t.Fatal(err)
//		}
//
//		s.Start()
//		<-ran
//		_ = s.Shutdown(context.Background())
//
//		tt.Span("orders.expire").IsError(false)
//		tt.Metric("titen.run.duration").Where("titen.run.name", "orders.expire").Exists()
//	}
//
// # Gotchas
//
//   - Job names are metric labels and lock keys: use a fixed name per job ("orders.expire"), never one with IDs.
//   - Jobs added straight to Unwrap() aren't wrapped in titen.Run.
//   - gocron.WithMonitor or gocron.WithSchedulerMonitor passed through WithSchedulerOptions replace the
//     titen.cron.* metrics.
//   - Every's first run is one interval after Start; use gocron.WithStartAt(gocron.WithStartImmediately()) to run
//     right away.
package cron
