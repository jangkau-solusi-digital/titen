package runtimemetrics

import (
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// Start registers the Go runtime, process and container metrics on mp. Container metrics are skipped when the
// process has no cgroup to read (macOS, cgroups unmounted).
func Start(mp metric.MeterProvider) error {
	if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
		return errs.Wrap(err, "runtime metrics: go runtime")
	}

	if err := registerProcessMetrics(mp); err != nil {
		return errs.Wrap(err, "runtime metrics: process")
	}

	if err := registerGoMetrics(mp); err != nil {
		return errs.Wrap(err, "runtime metrics: titen.go")
	}

	if err := registerContainerMetrics(mp, detectCgroup(procCgroupFile, cgroupRoot)); err != nil {
		return errs.Wrap(err, "runtime metrics: container")
	}

	return nil
}
