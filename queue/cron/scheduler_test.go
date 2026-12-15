// Tests using titentest don't call t.Parallel: it swaps the global telemetry providers and logger.
package cron

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/queue/cron/internal/mocks/gocronmock"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// eventually is generous: the race detector on a small machine makes 20ms ticks irregular.
const eventually = 5 * time.Second

var errLocked = errors.New("held by another replica")

// setupSchedulerTest builds a scheduler, lets add register jobs, starts it and shuts it down at cleanup.
func setupSchedulerTest(t *testing.T, add func(*Scheduler) error, opts ...Option) *Scheduler {
	t.Helper()

	s, err := NewScheduler(opts...)
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })

	if !assert.NoError(t, add(s)) {
		t.FailNow()
	}
	s.Start()

	return s
}

func TestScheduler_Every(t *testing.T) {
	t.Run("given a 20ms job when it runs twice then each run is a root span with its own UUIDv7 request ID", func(t *testing.T) {
		tt := titentest.New(t)
		ids := make(chan string, 10)
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "orders.expire", func(ctx context.Context) error {
				ids <- titen.RequestID(ctx)
				return nil
			})
			return err
		})

		first, second := <-ids, <-ids
		assert.NoError(t, s.Shutdown(context.Background()))

		assert.NotEqual(t, first, second)
		for _, id := range []string{first, second} {
			u, err := uuid.FromString(id)
			assert.NoError(t, err)
			assert.Equal(t, uuid.V7, u.Version())
		}
		span := tt.Span("orders.expire").HasAttr(RequestIDAttr, first).HasAttr(ScheduleAttr, "@every 20ms").IsError(false)
		assert.False(t, span.Raw().Parent().IsValid())
		tt.Metric("titen.run.duration").Where("titen.run.name", "orders.expire").Where("titen.run.outcome", "success").Exists()
		tt.Metric("titen.cron.lag").Where("titen.run.name", "orders.expire").Where(ScheduleAttr, "@every 20ms").Exists()
		tt.Logs().Has("run", "orders.expire").Has("request_id", first).Has("level", "info")
	})

	t.Run("given a run slower than the interval when the next tick comes then it is skipped and counted, never overlapped", func(t *testing.T) {
		tt := titentest.New(t)
		var running, maxRunning, runs atomic.Int32
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "reports.build", func(context.Context) error {
				n := running.Add(1)
				defer running.Add(-1)
				if n > maxRunning.Load() {
					maxRunning.Store(n)
				}
				runs.Add(1)
				time.Sleep(150 * time.Millisecond)
				return nil
			})
			return err
		})

		skipped := tt.Metric("titen.cron.skipped")
		assert.Eventually(t, func() bool {
			skipped = tt.Metric("titen.cron.skipped").Where("titen.run.name", "reports.build").
				Where(ScheduleAttr, "@every 20ms").Where("titen.cron.reason", SkipOverlap)
			return skipped.Total() >= 2
		}, eventually, 10*time.Millisecond)
		assert.NoError(t, s.Shutdown(context.Background()))

		assert.Equal(t, int32(1), maxRunning.Load())
		assert.Positive(t, runs.Load())
		assert.Equal(t, 1, skipped.SeriesCount())
	})

	t.Run("given a job that panics when it runs then the panic is recovered and it keeps being scheduled", func(t *testing.T) {
		tt := titentest.New(t)
		var runs atomic.Int32
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "flaky", func(context.Context) error {
				runs.Add(1)
				panic("boom")
			})
			return err
		})

		assert.Eventually(t, func() bool { return runs.Load() >= 2 }, eventually, 5*time.Millisecond)
		assert.NoError(t, s.Shutdown(context.Background()))

		tt.Span("flaky").IsError(true)
		tt.Metric("titen.run.duration").Where("titen.run.name", "flaky").Where("titen.run.outcome", "error").Exists()
		tt.Logs().Has("run", "flaky").Has("level", "error").Has("error", "panic: boom")
	})
}

func TestScheduler_Cron(t *testing.T) {
	t.Run("given a 6-field expression when it fires then the expression is the schedule label", func(t *testing.T) {
		tt := titentest.New(t)
		ran := make(chan struct{}, 4)
		setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Cron("* * * * * *", "every.second", func(context.Context) error {
				ran <- struct{}{}
				return nil
			})
			return err
		})

		select {
		case <-ran:
		case <-time.After(eventually):
			assert.Fail(t, "a 6-field (seconds) expression never ran")
		}

		assert.Eventually(t, func() bool {
			return tt.Metric("titen.cron.lag").Where("titen.run.name", "every.second").Where(ScheduleAttr, "* * * * * *").Total() >= 1
		}, eventually, 10*time.Millisecond)
	})
}

func TestScheduler_Add(t *testing.T) {
	t.Parallel()

	noop := func(context.Context) error { return nil }

	type args struct {
		add func(s *Scheduler) (gocron.Job, error)
	}
	tests := []struct {
		name     string
		args     args
		wantName string
		wantErr  assert.ErrorAssertionFunc
	}{
		{
			name:    "given no name when adding a job then ErrNoName is returned",
			args:    args{add: func(s *Scheduler) (gocron.Job, error) { return s.Every(time.Minute, "", noop) }},
			wantErr: wantErrIs(ErrNoName),
		},
		{
			name:    "given no function when adding a job then ErrNilFunc is returned",
			args:    args{add: func(s *Scheduler) (gocron.Job, error) { return s.Every(time.Minute, "x", nil) }},
			wantErr: wantErrIs(ErrNilFunc),
		},
		{
			name:    "given a zero interval when adding a job then gocron rejects it",
			args:    args{add: func(s *Scheduler) (gocron.Job, error) { return s.Every(0, "x", noop) }},
			wantErr: assert.Error,
		},
		{
			name:     "given a 5-field expression when adding a job then it is accepted",
			args:     args{add: func(s *Scheduler) (gocron.Job, error) { return s.Cron("*/5 * * * *", "five.fields", noop) }},
			wantName: "five.fields",
			wantErr:  assert.NoError,
		},
		{
			name:     "given a descriptor when adding a job then it is accepted",
			args:     args{add: func(s *Scheduler) (gocron.Job, error) { return s.Cron("@every 90s", "descriptor", noop) }},
			wantName: "descriptor",
			wantErr:  assert.NoError,
		},
		{
			name:    "given an invalid expression when adding a job then the parse error is returned",
			args:    args{add: func(s *Scheduler) (gocron.Job, error) { return s.Cron("not a cron", "broken", noop) }},
			wantErr: wantErrIs(gocron.ErrCronJobParse),
		},
		{
			name: "given a gocron daily definition when adding a job then it is registered under its name",
			args: args{add: func(s *Scheduler) (gocron.Job, error) {
				return s.Add(gocron.DailyJob(1, gocron.NewAtTimes(gocron.NewAtTime(3, 0, 0))), "nightly", noop)
			}},
			wantName: "nightly",
			wantErr:  assert.NoError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, err := NewScheduler()
			assert.NoError(t, err)
			t.Cleanup(func() { _ = s.Shutdown(context.Background()) })

			job, err := tt.args.add(s)

			tt.wantErr(t, err)
			if job != nil {
				assert.Equal(t, tt.wantName, job.Name())
				assert.Len(t, s.Unwrap().Jobs(), 1)
			}
		})
	}
}

func TestScheduler_Shutdown(t *testing.T) {
	t.Run("given a running job when shutting down then its context is cancelled and Shutdown waits for it", func(t *testing.T) {
		titentest.New(t)
		started := make(chan struct{})
		var finished atomic.Bool
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "slow", func(ctx context.Context) error {
				if finished.Load() {
					return nil
				}
				close(started)
				<-ctx.Done()
				time.Sleep(100 * time.Millisecond)
				finished.Store(true)
				return nil
			})
			return err
		})
		<-started

		err := s.Shutdown(context.Background())

		assert.NoError(t, err)
		assert.True(t, finished.Load())
		assert.NoError(t, s.Shutdown(context.Background()))
	})

	t.Run("given a job that ignores cancellation when shutting down then it returns an error within the timeout", func(t *testing.T) {
		titentest.New(t)
		started := make(chan struct{})
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		var once sync.Once
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "stuck", func(context.Context) error {
				once.Do(func() { close(started) })
				<-release
				return nil
			})
			return err
		}, WithShutdownTimeout(100*time.Millisecond))
		<-started

		begin := time.Now()
		err := s.Shutdown(context.Background())

		assert.Error(t, err)
		assert.Less(t, time.Since(begin), 2*time.Second)
	})
}

func TestWithLocker(t *testing.T) {
	t.Run("given another replica holds the lock when the job is due then the run is skipped and counted", func(t *testing.T) {
		tt := titentest.New(t)
		locker := gocronmock.NewLocker(t)
		locker.EXPECT().Lock(mock.Anything, "billing.close").Return(nil, errLocked)
		var runs atomic.Int32
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "billing.close", func(context.Context) error {
				runs.Add(1)
				return nil
			})
			return err
		}, WithLocker(locker))

		assert.Eventually(t, func() bool {
			return tt.Metric("titen.cron.skipped").Where("titen.cron.reason", SkipLock).Total() >= 2
		}, eventually, 10*time.Millisecond)
		assert.NoError(t, s.Shutdown(context.Background()))

		assert.Zero(t, runs.Load())
		tt.NoSpan("billing.close")
	})

	t.Run("given the lock is granted when the job runs then the lock is released afterwards", func(t *testing.T) {
		titentest.New(t)
		var unlocked, runs atomic.Int32
		lock := gocronmock.NewLock(t)
		lock.EXPECT().Unlock(mock.Anything).RunAndReturn(func(context.Context) error {
			unlocked.Add(1)
			return nil
		})
		locker := gocronmock.NewLocker(t)
		locker.EXPECT().Lock(mock.Anything, "billing.close").Return(lock, nil)
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "billing.close", func(context.Context) error {
				runs.Add(1)
				return nil
			})
			return err
		}, WithLocker(locker))

		assert.Eventually(t, func() bool { return unlocked.Load() >= 1 }, eventually, 5*time.Millisecond)
		assert.NoError(t, s.Shutdown(context.Background()))

		assert.Positive(t, runs.Load())
	})
}

func TestWithElector(t *testing.T) {
	t.Run("given this replica is not the leader when the job is due then it is skipped", func(t *testing.T) {
		tt := titentest.New(t)
		elector := gocronmock.NewElector(t)
		elector.EXPECT().IsLeader(mock.Anything).Return(errLocked)
		s := setupSchedulerTest(t, func(s *Scheduler) error {
			_, err := s.Every(20*time.Millisecond, "leader.only", func(context.Context) error { return nil })
			return err
		}, WithElector(elector))

		assert.Eventually(t, func() bool {
			return tt.Metric("titen.cron.skipped").Where("titen.run.name", "leader.only").Total() >= 1
		}, eventually, 10*time.Millisecond)
		assert.NoError(t, s.Shutdown(context.Background()))

		tt.NoSpan("leader.only")
	})
}

func wantErrIs(target error) assert.ErrorAssertionFunc {
	return func(t assert.TestingT, err error, msgAndArgs ...any) bool {
		return assert.ErrorIs(t, err, target, msgAndArgs...)
	}
}
