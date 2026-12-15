package cron

import (
	"context"
	"sync"
	"time"

	"github.com/go-co-op/gocron/v2"

	"github.com/jangkau-solusi-digital/titen/internal/reqid"
)

// ScopeName is the instrumentation scope of the scheduler's own metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/queue/cron"

// RequestIDAttr is the span attribute holding a run's request ID (the same key titen's HTTP server uses), so a log
// line and its trace share the same ID.
const RequestIDAttr = reqid.Attr

// Defaults.
const (
	// DefaultShutdownTimeout bounds Shutdown: how long running jobs get to finish.
	DefaultShutdownTimeout = 5 * time.Second
)

// ScheduleAttr is the metric and span attribute holding a job's schedule: the cron expression, "@every <d>" for
// Every, or "custom" for other gocron job definitions added with Add.
const ScheduleAttr = "titen.cron.schedule"

// scheduleCustom is the schedule label of jobs added with Add, whose gocron definition can't be described.
const scheduleCustom = "custom"

// Reasons recorded on titen.cron.skipped.
const (
	// SkipOverlap means the previous run of the same job was still running.
	SkipOverlap = "overlap"

	// SkipLock means the distributed locker or elector said no: another replica runs this one.
	SkipLock = "lock"
)

// Scheduler runs named jobs on a schedule, each run observed as a titen.Run. Create it with NewScheduler, add
// jobs, then Start it; Shutdown stops it.
type Scheduler struct {
	s           gocron.Scheduler
	shutdownErr error
	cfg         config
	shutdown    sync.Once
}

// schedules maps a job name to its schedule label, for the monitor's metrics.
type schedules struct {
	byName sync.Map // name -> string
}

// jobSpec is one job to register: its gocron definition, the schedule label for metrics and spans, its name and
// function, and the caller's gocron job options.
type jobSpec struct {
	def      gocron.JobDefinition
	fn       func(context.Context) error
	schedule string
	name     string
	opts     []gocron.JobOption
}

// Option configures NewScheduler.
type Option func(*config)

// config collects NewScheduler's settings.
type config struct {
	schedules       *schedules
	locker          gocron.Locker
	elector         gocron.Elector
	location        *time.Location
	extra           []gocron.SchedulerOption
	shutdownTimeout time.Duration
}
