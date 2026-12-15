package breaker

import (
	"errors"

	"github.com/sony/gobreaker/v2"
)

// WithDefaults returns c with every zero (or negative) field set to its default.
func (c Config) WithDefaults() Config {
	if c.FailureRatio <= 0 {
		c.FailureRatio = DefaultFailureRatio
	}
	if c.MinRequests <= 0 {
		c.MinRequests = DefaultMinRequests
	}
	if c.Window <= 0 {
		c.Window = DefaultWindow
	}
	if c.OpenTimeout <= 0 {
		c.OpenTimeout = DefaultOpenTimeout
	}
	if c.HalfOpenRequests <= 0 {
		c.HalfOpenRequests = DefaultHalfOpenRequests
	}

	return c
}

// settings builds the gobreaker settings: open at FailureRatio over at least MinRequests in the rolling window.
// c must have its defaults applied.
func (c Config) settings(name string, onChange func(from, to State)) gobreaker.Settings {
	minReq := uint32(c.MinRequests) //nolint:gosec // G115: positive after WithDefaults

	return gobreaker.Settings{
		Name:         name,
		MaxRequests:  uint32(c.HalfOpenRequests), //nolint:gosec // G115: positive after WithDefaults
		Interval:     c.Window,
		BucketPeriod: min(bucketPeriod, c.Window),
		Timeout:      c.OpenTimeout,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			return counts.Requests >= minReq && float64(counts.TotalFailures) >= c.FailureRatio*float64(counts.Requests)
		},
		IsExcluded: func(err error) bool {
			return errors.Is(err, ErrExcluded)
		},
		OnStateChange: func(_ string, from, to gobreaker.State) {
			if onChange != nil {
				onChange(stateOf(from), stateOf(to))
			}
		},
	}
}

// String returns "closed", "half-open" or "open".
func (s State) String() string {
	switch s {
	case HalfOpen:
		return "half-open"
	case Open:
		return "open"
	default:
		return "closed"
	}
}

// stateOf maps a gobreaker state to State.
func stateOf(s gobreaker.State) State {
	switch s {
	case gobreaker.StateHalfOpen:
		return HalfOpen
	case gobreaker.StateOpen:
		return Open
	default:
		return Closed
	}
}
