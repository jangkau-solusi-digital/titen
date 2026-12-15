package kafka

import (
	"context"
	"errors"
	"net"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

// permanentError marks a handler error that retrying cannot fix.
type permanentError struct{ err error }

// Permanent wraps err so Consume doesn't retry it: the record goes straight to the dead-letter topic (or is
// skipped, or stops Consume), and the failure doesn't count against the consume breaker. Use it for bad input,
// such as a record that doesn't decode.
func Permanent(err error) error {
	if err == nil {
		return nil
	}

	return &permanentError{err: err}
}

// Error implements error.
func (e *permanentError) Error() string { return e.err.Error() }

// Unwrap returns the wrapped error.
func (e *permanentError) Unwrap() error { return e.err }

// isPermanent reports whether err was wrapped with Permanent.
func isPermanent(err error) bool {
	var pe *permanentError

	return errors.As(err, &pe)
}

// retriableProduceError reports produce failures worth producing again: franz-go gave up on a record that may
// well succeed later (delivery timeout, retries exhausted, a retriable broker error, a network error). Cancelled
// records, a closed client and permanent broker errors (record too large, not authorized) are not retried.
func retriableProduceError(err error) bool {
	switch {
	case err == nil,
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, kgo.ErrClientClosed),
		errors.Is(err, ErrClientClosed),
		errors.Is(err, ErrCircuitOpen):
		return false
	case errors.Is(err, kgo.ErrRecordTimeout),
		errors.Is(err, kgo.ErrRecordRetries),
		kerr.IsRetriable(err):
		return true
	}

	var netErr net.Error

	return errors.As(err, &netErr)
}
