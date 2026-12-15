package main

// series is one Prometheus result: its labels and value.
type series struct {
	labels map[string]string
	value  float64
}

// span is the part of a Tempo span the checks need.
type span struct {
	attrs  map[string]string
	name   string
	kind   string
	events []string
	error  bool
}

// logLine is one Loki line, parsed from titen's JSON.
type logLine map[string]any
