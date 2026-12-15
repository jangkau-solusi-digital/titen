package runtimemetrics

import (
	"context"

	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// containerInstruments are the titen.container.* instruments. They live under titen.* rather than semconv's
// container.* so they never mix with cAdvisor's container_* series in the same Prometheus.
type containerInstruments struct {
	memoryLimit      metric.Int64ObservableUpDownCounter
	memoryUsage      metric.Int64ObservableUpDownCounter
	memoryWorkingSet metric.Int64ObservableUpDownCounter
	cpuLimit         metric.Float64ObservableGauge
	cpuPeriods       metric.Int64ObservableCounter
	cpuThrottled     metric.Int64ObservableCounter
	cpuThrottledTime metric.Float64ObservableCounter
	cgroup           cgroupStats
}

// registerContainerMetrics reports the container's memory and CPU limits, memory usage and CPU throttling from
// cgroup, so dashboards can show how close a pod is to being OOM-killed or throttled. It registers nothing when
// cg is nil (no cgroup to read), and skips any reading whose file is missing or whose resource is unlimited.
func registerContainerMetrics(mp metric.MeterProvider, cg cgroupStats) error {
	if cg == nil {
		return nil
	}

	meter := mp.Meter(otelx.CoreScope)

	in, err := newContainerInstruments(meter, cg)
	if err != nil {
		return err
	}

	_, err = meter.RegisterCallback(in.observe, in.memoryLimit, in.memoryUsage, in.memoryWorkingSet,
		in.cpuLimit, in.cpuPeriods, in.cpuThrottled, in.cpuThrottledTime)

	return err
}

// newContainerInstruments creates the titen.container.* instruments.
func newContainerInstruments(meter metric.Meter, cg cgroupStats) (*containerInstruments, error) {
	in := &containerInstruments{cgroup: cg}

	var err error
	if in.memoryLimit, err = meter.Int64ObservableUpDownCounter("titen.container.memory.limit",
		metric.WithDescription("The container's memory limit; above it the kernel OOM-kills the process."),
		metric.WithUnit("By")); err != nil {
		return nil, err
	}

	if in.memoryUsage, err = meter.Int64ObservableUpDownCounter("titen.container.memory.usage",
		metric.WithDescription("Memory charged to the container, page cache included."),
		metric.WithUnit("By")); err != nil {
		return nil, err
	}

	if in.memoryWorkingSet, err = meter.Int64ObservableUpDownCounter("titen.container.memory.working_set",
		metric.WithDescription("Memory usage minus inactive page cache: what the OOM killer and kubelet eviction compare with the limit."),
		metric.WithUnit("By")); err != nil {
		return nil, err
	}

	if in.cpuLimit, err = meter.Float64ObservableGauge("titen.container.cpu.limit",
		metric.WithDescription("The container's CPU limit in cores (CFS quota divided by period)."),
		metric.WithUnit("{cpu}")); err != nil {
		return nil, err
	}

	return in, in.newThrottlingInstruments(meter)
}

// newThrottlingInstruments creates the CPU throttling counters.
func (in *containerInstruments) newThrottlingInstruments(meter metric.Meter) error {
	var err error
	if in.cpuPeriods, err = meter.Int64ObservableCounter("titen.container.cpu.periods",
		metric.WithDescription("CFS enforcement periods in which the container had runnable work."),
		metric.WithUnit("{period}")); err != nil {
		return err
	}

	if in.cpuThrottled, err = meter.Int64ObservableCounter("titen.container.cpu.throttled.periods",
		metric.WithDescription("CFS periods in which the container used up its CPU quota and was paused."),
		metric.WithUnit("{period}")); err != nil {
		return err
	}

	in.cpuThrottledTime, err = meter.Float64ObservableCounter("titen.container.cpu.throttled.time",
		metric.WithDescription("Total time the container was paused because it used up its CPU quota."),
		metric.WithUnit("s"))

	return err
}

// observe records every reading the cgroup offers.
func (in *containerInstruments) observe(_ context.Context, o metric.Observer) error {
	if v, ok := in.cgroup.memoryLimit(); ok {
		o.ObserveInt64(in.memoryLimit, v)
	}

	if usage, ok := in.cgroup.memoryUsage(); ok {
		o.ObserveInt64(in.memoryUsage, usage)
		o.ObserveInt64(in.memoryWorkingSet, workingSet(usage, in.cgroup))
	}

	if v, ok := in.cgroup.cpuLimit(); ok {
		o.ObserveFloat64(in.cpuLimit, v)
	}

	if t, ok := in.cgroup.cpuThrottling(); ok {
		o.ObserveInt64(in.cpuPeriods, t.periods)
		o.ObserveInt64(in.cpuThrottled, t.throttled)
		o.ObserveFloat64(in.cpuThrottledTime, t.time.Seconds())
	}

	return nil
}

// workingSet is usage minus inactive page cache, never below zero (the same formula as cAdvisor).
func workingSet(usage int64, cg cgroupStats) int64 {
	inactive, ok := cg.memoryInactiveFile()

	switch {
	case !ok:
		return usage
	case inactive > usage:
		return 0
	default:
		return usage - inactive
	}
}
