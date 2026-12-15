package errs

import (
	"context"
	"errors"
)

// CodeOf returns the code of the outermost error in err's chain that carries one (see Coded). A bare
// context.Canceled or context.DeadlineExceeded counts as Canceled or DeadlineExceeded; anything else, including
// nil, is Unknown.
func CodeOf(err error) Code {
	if c := codedOf(err); c != nil {
		return c.Code().orUnknown()
	}

	switch {
	case errors.Is(err, context.Canceled):
		return Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return DeadlineExceeded
	default:
		return Unknown
	}
}

// NameOf returns the name of the outermost code in err's chain ("ORDER_SOLD_OUT", "NOT_FOUND"), or "" when nothing
// in the chain carries a code.
func NameOf(err error) string {
	if c := codedOf(err); c != nil {
		return c.ErrorCode()
	}

	return ""
}

// HasCode reports whether err's outermost code is c. A canonical code also matches the custom codes built on it
// (HasCode(err, errs.FailedPrecondition) is true for ORDER_SOLD_OUT); a custom code matches by name, so it matches
// the same code declared by another service, after a gRPC hop.
func HasCode(err error, c Coder) bool {
	if c == nil || err == nil {
		return false
	}

	if n, ok := c.(interface{ Name() string }); ok {
		return NameOf(err) == n.Name()
	}

	return CodeOf(err) == c.Code()
}

// Public returns what a client may see of err. The message, fields and status come from the outermost coded error
// in the chain; for server-side failures that hide details (Unknown, Internal, DataLoss) and for plain errors the
// message is the generic "internal error" and there are no fields, so internal text never leaks.
func Public(err error) PublicError {
	c := codedOf(err)
	if c == nil {
		code := CodeOf(err)

		return PublicError{Code: code, Message: code.info().message, HTTPStatus: code.HTTPStatus()}
	}

	code := c.Code().orUnknown()
	p := PublicError{Code: code, Name: c.ErrorCode(), Message: code.info().message, HTTPStatus: code.HTTPStatus()}

	if h, ok := c.(interface{ HTTPStatus() int }); ok && h.HTTPStatus() != 0 {
		p.HTTPStatus = h.HTTPStatus()
	}

	if e, ok := c.(*Error); ok && !code.hidesDetails() {
		p.Message = e.msg
		p.Fields = e.Fields()
	}

	return p
}

// HTTPStatusOf returns the HTTP status to answer err with: its code's status, or its custom code's override.
func HTTPStatusOf(err error) int { return Public(err).HTTPStatus }

// codedOf returns the outermost error in err's chain that carries a code, or nil. For an errors.Join, the first
// joined error with a code wins.
func codedOf(err error) Coded {
	for range maxUnwrap {
		if err == nil {
			return nil
		}

		if c, ok := err.(Coded); ok { //nolint:errorlint // walking the chain link by link
			return c
		}

		joined, next := unwrap(err)
		if joined != nil {
			for _, j := range joined {
				if c := codedOf(j); c != nil {
					return c
				}
			}

			return nil
		}

		err = next
	}

	return nil
}
