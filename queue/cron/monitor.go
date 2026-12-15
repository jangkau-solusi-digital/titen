package cron

import (
	"context"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

var (
	skippedRuns = otelx.Int64Counter(ScopeName, "titen.cron.skipped",
		metric.WithDescription("Scheduled runs that did not start: the previous run was still going (overlap) or "+
			"another replica holds the job (lock)."),
		metric.WithUnit("{run}"))

	startLag = otelx.Float64Histogram(ScopeName, "titen.cron.lag",
		metric.WithDescription("Delay between a run's scheduled time and when it actually started."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(otelx.DurationBuckets()...))
)

var (
	_ gocron.Monitor          = monitor{}
	_ gocron.SchedulerMonitor = monitor{}
)

// monitor turns gocron's monitor callbacks into titen.cron.* metrics. Every attribute is bounded: the job name and
// its schedule (one each per job you register) and a fixed reason.
type monitor struct {
	schedules *schedules
}

// IncrementJob counts runs gocron skipped. Successes and failures are already on titen.run.duration.
func (m monitor) IncrementJob(_ uuid.UUID, name string, _ []string, status gocron.JobStatus) {
	switch status {
	case gocron.SingletonRescheduled:
		m.countSkip(name, SkipOverlap)
	case gocron.Skip:
		m.countSkip(name, SkipLock)
	case gocron.Success, gocron.Fail:
	}
}

// RecordJobTiming is a no-op: titen.Run records titen.run.duration.
func (monitor) RecordJobTiming(_, _ time.Time, _ uuid.UUID, _ string, _ []string) {}

// JobSchedulingDelay records titen.cron.lag: how late a run started compared to its schedule.
func (m monitor) JobSchedulingDelay(job gocron.Job, scheduled, started time.Time) {
	lag := max(started.Sub(scheduled), 0)

	startLag.Get().Record(context.Background(), lag.Seconds(), m.jobAttrs(job.Name()))
}

// SchedulerStarted is a no-op.
func (monitor) SchedulerStarted() {}

// SchedulerStopped is a no-op.
func (monitor) SchedulerStopped() {}

// SchedulerShutdown is a no-op.
func (monitor) SchedulerShutdown() {}

// JobRegistered is a no-op.
func (monitor) JobRegistered(gocron.Job) {}

// JobUnregistered is a no-op.
func (monitor) JobUnregistered(gocron.Job) {}

// JobStarted is a no-op: the run's span starts in titen.Run.
func (monitor) JobStarted(gocron.Job) {}

// JobRunning is a no-op.
func (monitor) JobRunning(gocron.Job) {}

// JobFailed is a no-op: titen.Run records the error on the span, the metric and the log line.
func (monitor) JobFailed(gocron.Job, error) {}

// JobCompleted is a no-op.
func (monitor) JobCompleted(gocron.Job) {}

// JobExecutionTime is a no-op: titen.Run records titen.run.duration.
func (monitor) JobExecutionTime(gocron.Job, time.Duration) {}

// ConcurrencyLimitReached is a no-op: IncrementJob already counts the skipped run.
func (monitor) ConcurrencyLimitReached(string, gocron.Job) {}

// countSkip adds one to titen.cron.skipped{titen.run.name, titen.cron.schedule, titen.cron.reason}.
func (m monitor) countSkip(name, reason string) {
	skippedRuns.Get().Add(context.Background(), 1, m.jobAttrs(name, attribute.String("titen.cron.reason", reason)))
}

// jobAttrs are the job's name and schedule, plus extra.
func (m monitor) jobAttrs(name string, extra ...attribute.KeyValue) metric.MeasurementOption {
	attrs := make([]attribute.KeyValue, 0, 2+len(extra))
	attrs = append(attrs, attribute.String("titen.run.name", name), attribute.String(ScheduleAttr, m.schedules.get(name)))

	return metric.WithAttributes(append(attrs, extra...)...)
}

// get returns the schedule label of the named job ("custom" when unknown).
func (s *schedules) get(name string) string {
	if v, ok := s.byName.Load(name); ok {
		return v.(string) //nolint:forcetypeassert // only set stores strings
	}

	return scheduleCustom
}

// set records the schedule label of the named job.
func (s *schedules) set(name, schedule string) { s.byName.Store(name, schedule) }
