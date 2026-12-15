package runtimemetrics

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// processStart approximates when the process started: package initialisation runs before main.
var processStart = time.Now()

// cpu.mode attribute sets for process.cpu.time, built once.
var (
	cpuModeUser   = metric.WithAttributeSet(attribute.NewSet(attribute.String("cpu.mode", "user")))
	cpuModeSystem = metric.WithAttributeSet(attribute.NewSet(attribute.String("cpu.mode", "system")))
)

// processInstruments are the semconv process.* instruments.
type processInstruments struct {
	uptime metric.Float64ObservableGauge
	cpu    metric.Float64ObservableCounter
	memory metric.Int64ObservableUpDownCounter
}

// registerProcessMetrics reports, as semconv names:
//   - process.uptime: seconds since the process started, for per-pod uptime and to spot restarts (it drops to zero);
//   - process.cpu.time{cpu.mode=user|system}: CPU seconds used, so rate() is cores in use (Linux only);
//   - process.memory.usage: resident set size in bytes, the memory the OOM killer looks at (Linux only).
func registerProcessMetrics(mp metric.MeterProvider) error {
	in, err := newProcessInstruments(mp.Meter(otelx.CoreScope))
	if err != nil {
		return err
	}

	_, err = mp.Meter(otelx.CoreScope).RegisterCallback(in.observe, in.uptime, in.cpu, in.memory)

	return err
}

// newProcessInstruments creates the process.* instruments.
func newProcessInstruments(meter metric.Meter) (processInstruments, error) {
	var (
		in  processInstruments
		err error
	)

	in.uptime, err = meter.Float64ObservableGauge("process.uptime",
		metric.WithDescription("The time the process has been running."),
		metric.WithUnit("s"))
	if err != nil {
		return in, err
	}

	in.cpu, err = meter.Float64ObservableCounter("process.cpu.time",
		metric.WithDescription("Total CPU seconds broken down by different CPU modes."),
		metric.WithUnit("s"))
	if err != nil {
		return in, err
	}

	in.memory, err = meter.Int64ObservableUpDownCounter("process.memory.usage",
		metric.WithDescription("The amount of physical memory in use."),
		metric.WithUnit("By"))

	return in, err
}

// observe records the current process readings; readings the platform doesn't offer are skipped.
func (in processInstruments) observe(_ context.Context, o metric.Observer) error {
	o.ObserveFloat64(in.uptime, time.Since(processStart).Seconds())

	if user, system, ok := processCPUTime(); ok {
		o.ObserveFloat64(in.cpu, user.Seconds(), cpuModeUser)
		o.ObserveFloat64(in.cpu, system.Seconds(), cpuModeSystem)
	}

	if rss, ok := processRSS(); ok {
		o.ObserveInt64(in.memory, rss)
	}

	return nil
}
