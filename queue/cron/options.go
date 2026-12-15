package cron

import (
	"time"

	"github.com/go-co-op/gocron/v2"
)

// WithElector makes the scheduler run jobs only while elector says this replica is the leader. A job skipped
// because this replica isn't the leader counts as titen.cron.skipped{reason="lock"}.
func WithElector(e gocron.Elector) Option {
	return func(c *config) { c.elector = e }
}

// WithLocation sets the time zone cron expressions and daily/weekly jobs are evaluated in (default UTC). A
// "CRON_TZ=" prefix on one expression still wins for that job.
func WithLocation(loc *time.Location) Option {
	return func(c *config) { c.location = loc }
}

// WithLocker makes each run take a distributed lock named after the job first, so only one replica runs it. When
// the lock is taken elsewhere the run is skipped and counted as titen.cron.skipped{reason="lock"}. Off by default:
// a single replica needs no lock.
func WithLocker(l gocron.Locker) Option {
	return func(c *config) { c.locker = l }
}

// WithSchedulerOptions passes extra gocron options (a logger, a concurrency limit, a clock for tests...) to the
// underlying scheduler. They are applied after titen's, so they win; gocron.WithMonitor or
// gocron.WithSchedulerMonitor replace titen's titen.cron.* metrics.
func WithSchedulerOptions(opts ...gocron.SchedulerOption) Option {
	return func(c *config) { c.extra = append(c.extra, opts...) }
}

// WithShutdownTimeout bounds Shutdown (default 5s): how long running jobs get to finish after their context is
// cancelled. A sooner ctx deadline wins.
func WithShutdownTimeout(d time.Duration) Option {
	return func(c *config) { c.shutdownTimeout = d }
}

// newConfig applies opts on top of the defaults.
func newConfig(opts []Option) config {
	c := config{schedules: &schedules{}}
	for _, o := range opts {
		o(&c)
	}

	if c.location == nil {
		c.location = time.UTC
	}

	if c.shutdownTimeout <= 0 {
		c.shutdownTimeout = DefaultShutdownTimeout
	}

	return c
}

// schedulerOptions turns the config into gocron options: titen's first, the caller's extras last.
func (c config) schedulerOptions() []gocron.SchedulerOption {
	opts := []gocron.SchedulerOption{
		gocron.WithLocation(c.location),
		gocron.WithStopTimeout(c.shutdownTimeout),
		gocron.WithMonitor(monitor{schedules: c.schedules}),
		gocron.WithSchedulerMonitor(monitor{schedules: c.schedules}),
	}

	if c.locker != nil {
		opts = append(opts, gocron.WithDistributedLocker(c.locker))
	}

	if c.elector != nil {
		opts = append(opts, gocron.WithDistributedElector(c.elector))
	}

	return append(opts, c.extra...)
}
