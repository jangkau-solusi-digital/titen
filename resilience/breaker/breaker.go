package breaker

import (
	"fmt"

	"github.com/sony/gobreaker/v2"
)

// Breaker is a two-step circuit breaker: ask Allow before calling the dependency, then report the outcome. It is
// safe for concurrent use.
type Breaker struct {
	cb   *gobreaker.TwoStepCircuitBreaker[struct{}]
	name string
}

// New returns a closed breaker named name (it shows up in Allow's error). Zero fields of cfg take their
// defaults. onChange, which may be nil, runs on every state change, inside the call that observed it: record
// your state gauge and log there, and keep it quick.
func New(name string, cfg Config, onChange func(from, to State)) *Breaker {
	settings := cfg.WithDefaults().settings(name, onChange)

	return &Breaker{name: name, cb: gobreaker.NewTwoStepCircuitBreaker[struct{}](settings)}
}

// Allow asks for permission to call the dependency. When the breaker is open (or half-open with every probe slot
// taken) it returns an error wrapping ErrOpen and the call must not be made. Otherwise call done exactly once
// with the outcome: nil is a success, an error wrapping ErrExcluded is not counted, any other error is a failure.
func (b *Breaker) Allow() (done func(err error), err error) {
	done, err = b.cb.Allow()
	if err != nil {
		return nil, fmt.Errorf("%w for %s (%s)", ErrOpen, b.name, b.State())
	}

	return done, nil
}

// Name returns the name the breaker was built with.
func (b *Breaker) Name() string { return b.name }

// State returns the current state.
func (b *Breaker) State() State { return stateOf(b.cb.State()) }
