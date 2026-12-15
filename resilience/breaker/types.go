package breaker

import (
	"errors"
	"time"
)

// Defaults for every zero field of Config. Each one is covered by a test that fails if it changes.
const (
	DefaultFailureRatio     = 0.5
	DefaultMinRequests      = 20
	DefaultWindow           = 10 * time.Second
	DefaultOpenTimeout      = 30 * time.Second
	DefaultHalfOpenRequests = 3
)

// States of a breaker. The numeric values are what titen's *.breaker.state gauges report.
const (
	Closed   State = 0 // requests flow; failures are counted
	HalfOpen State = 1 // a few probes are let through to test the dependency
	Open     State = 2 // requests fail fast with ErrOpen
)

// bucketPeriod is the granularity of the rolling window.
const bucketPeriod = time.Second

var (
	// ErrOpen is returned (wrapped) by Breaker.Allow when the breaker is open, or half-open with every probe
	// slot taken. titen modules alias it (client.ErrCircuitOpen, kafka.ErrCircuitOpen), so errors.Is works
	// with either name.
	ErrOpen = errors.New("breaker: open")

	// ErrExcluded leaves an outcome out of the counts when reported to an Allow done func (wrapped or not): use
	// it when the result says nothing about the dependency, such as a caller that gave up.
	ErrExcluded = errors.New("breaker: outcome excluded from counts")
)

// State is a breaker's state.
type State int64

// Config configures a circuit breaker. Zero fields keep the defaults documented on each field.
type Config struct {
	// FailureRatio opens the breaker when failures/requests reaches it. Default 0.5.
	FailureRatio float64

	// MinRequests is the minimum number of requests in the window before the breaker may open. Default 20.
	MinRequests int

	// Window is the rolling window over which requests and failures are counted (1 s buckets). Default 10s.
	Window time.Duration

	// OpenTimeout is how long the breaker stays open (failing fast) before going half-open. Default 30s. For
	// Kafka consumers keep it well under the group's rebalance timeout (60s by default): a consumer waiting on an
	// open breaker holds up rebalances.
	OpenTimeout time.Duration

	// HalfOpenRequests is how many probe requests are let through when half-open; that many consecutive
	// successes close the breaker, any failure opens it again. Default 3.
	HalfOpenRequests int
}
