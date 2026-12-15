// Package runtimemetrics reports the Go runtime (contrib runtime instrumentation plus titen.go.*), process
// (process.*) and container (titen.container.*, from cgroup v1 or v2) metrics that titen.Setup turns on. It is
// not public API: titen.Setup calls Start, and titen.RuntimeHistograms wraps Histograms.
package runtimemetrics
