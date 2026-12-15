package otelx

import (
	"context"
	"errors"
	"net"
)

// ContextErrorType is the error.type of a client call that timed out ("timeout": a context deadline or a network
// timeout) or was canceled ("canceled"). ok is false for any other error, which the caller classifies itself.
func ContextErrorType(err error) (string, bool) {
	var netErr net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return "timeout", true
	case errors.Is(err, context.Canceled):
		return "canceled", true
	default:
		return "", false
	}
}
