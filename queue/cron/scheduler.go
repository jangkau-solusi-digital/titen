package cron

import (
	"context"
	"errors"
	"time"

	"github.com/go-co-op/gocron/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

// Errors returned when a job is added.
var (
	// ErrNoName is returned for a job without a name: the name is the span name, the metric label and the lock key.
	ErrNoName = errors.New("cron: job name must not be empty")

	// ErrNilFunc is returned for a job without a function.
	ErrNilFunc = errors.New("cron: job function must not be nil")
)

// NewScheduler builds a scheduler with titen's defaults: UTC, no overlapping runs of the same job, panics
// recovered, a 5s bounded Shutdown and titen.cron.* metrics. Add jobs, then call Start.
func NewScheduler(opts ...Option) (*Scheduler, error) {
	cfg := newConfig(opts)

	s, err := gocron.NewScheduler(cfg.schedulerOptions()...)
	if err != nil {
		return nil, errs.Wrap(err, "cron: new scheduler")
	}

	return &Scheduler{s: s, cfg: cfg}, nil
}

// Add registers fn under name with any gocron job definition (DailyJob, WeeklyJob, OneTimeJob...). Each run is a
// titen.Run named name with a fresh request ID. opts are gocron job options (WithStartAt, WithTags...); they can
// change the singleton mode (gocron.WithSingletonMode(gocron.LimitModeWait) queues instead of skipping), but not
// the name. Its titen.cron.schedule label is "custom": use Cron or Every for one that shows the schedule.
func (s *Scheduler) Add(def gocron.JobDefinition, name string, fn func(context.Context) error,
	opts ...gocron.JobOption,
) (gocron.Job, error) {
	return s.add(jobSpec{def: def, schedule: scheduleCustom, name: name, fn: fn, opts: opts})
}

// Cron runs fn on a cron expression: 5 fields ("*/5 * * * *"), 6 fields with seconds first ("*/30 * * * * *"),
// or a descriptor ("@hourly", "@every 90s"). It is evaluated in the scheduler's location unless the expression
// starts with "CRON_TZ=".
func (s *Scheduler) Cron(expr, name string, fn func(context.Context) error, opts ...gocron.JobOption) (gocron.Job, error) {
	// withSeconds makes gocron's parser accept an optional seconds field, so both forms work.
	return s.add(jobSpec{def: gocron.CronJob(expr, true), schedule: expr, name: name, fn: fn, opts: opts})
}

// Every runs fn every d, the first time d after Start (gocron.WithStartAt(gocron.WithStartImmediately()) runs it
// right away).
func (s *Scheduler) Every(d time.Duration, name string, fn func(context.Context) error,
	opts ...gocron.JobOption,
) (gocron.Job, error) {
	return s.add(jobSpec{def: gocron.DurationJob(d), schedule: "@every " + d.String(), name: name, fn: fn, opts: opts})
}

// Shutdown stops scheduling, cancels the context of running jobs and waits for them to finish, for at most the
// shutdown timeout (default 5s) or until ctx is done. Later calls return the first call's result.
func (s *Scheduler) Shutdown(ctx context.Context) error {
	s.shutdown.Do(func() {
		ctx, cancel := context.WithTimeout(ctx, s.cfg.shutdownTimeout)
		defer cancel()

		if err := s.s.ShutdownWithContext(ctx); err != nil {
			s.shutdownErr = errs.Wrap(err, "cron: shutdown")
		}
	})

	return s.shutdownErr
}

// Start begins running jobs. It doesn't block.
func (s *Scheduler) Start() { s.s.Start() }

// Unwrap returns the underlying gocron scheduler, for anything titen has no method for (Jobs, RemoveJob, Update).
// Jobs added to it directly are not wrapped in titen.Run.
func (s *Scheduler) Unwrap() gocron.Scheduler { return s.s }

// add registers the job, labelling its metrics and spans with its schedule.
func (s *Scheduler) add(job jobSpec) (gocron.Job, error) {
	if job.name == "" {
		return nil, ErrNoName
	}

	if job.fn == nil {
		return nil, ErrNilFunc
	}

	jobOpts := make([]gocron.JobOption, 0, len(job.opts)+2)
	jobOpts = append(jobOpts, gocron.WithSingletonMode(gocron.LimitModeReschedule))
	jobOpts = append(jobOpts, job.opts...)
	jobOpts = append(jobOpts, gocron.WithName(job.name))

	s.cfg.schedules.set(job.name, job.schedule)

	j, err := s.s.NewJob(job.def, gocron.NewTask(observed(job.name, job.schedule, job.fn)), jobOpts...)
	if err != nil {
		return nil, errs.Wrap(err, "cron: add job %q", job.name)
	}

	return j, nil
}

// observed wraps fn so each run is a titen.Run: a local root span, a fresh request ID, one canonical log line,
// titen.run.duration, and a panic turned into an error. gocron passes the job's context, cancelled on Shutdown.
func observed(name, schedule string, fn func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		ctx, id := startRun(ctx)

		return titen.Run(ctx, name, fn, titen.RunAttrs(
			attribute.String(RequestIDAttr, id), attribute.String(ScheduleAttr, schedule)))
	}
}

// startRun detaches ctx from any span (so the run's span is a local root and the tail sampler decides per run)
// and gives it a new request ID, forwarded downstream by titen's http/client and added to every log line.
func startRun(ctx context.Context) (context.Context, string) {
	id := titen.NewRequestID()

	ctx = trace.ContextWithSpanContext(ctx, trace.SpanContext{})
	ctx = titen.WithRequestID(ctx, id)
	ctx = log.With(ctx, log.Str("request_id", id))

	return ctx, id
}
