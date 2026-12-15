package errs

import (
	"fmt"
	"runtime"
)

const (
	// maxStackDepth bounds how many frames a stack keeps, like titen's log package shows.
	maxStackDepth = 32

	// maxUnwrap bounds how deep a chain is walked (guards against cycles).
	maxUnwrap = 64
)

// Define declares a sentinel error: a code and a client-safe message, without a stack (it's created at startup,
// where a stack would point nowhere useful). Return it with Wrap to add context and a stack where it happens;
// errors.Is(err, sentinel) still matches.
//
//	var ErrOrderNotFound = errs.Define(errs.NotFound, "order not found")
func Define(c Coder, msg string, opts ...Option) *Error {
	return build(spec{coder: c, msg: msg}, opts)
}

// New returns an error with code c and the client-safe message msg, capturing the caller's stack. An empty msg
// uses the code's generic message ("not found").
func New(c Coder, msg string, opts ...Option) error {
	return build(spec{coder: c, msg: msg, pcs: callers()}, opts)
}

// Wrap adds internal context to err, formatted like fmt.Sprintf, and keeps err's code: the context shows in
// Error() and the logs, never to clients. It captures the stack only when nothing in the chain carries one yet.
// It returns nil for a nil err.
//
//	return errs.Wrap(err, "load order %s", id)
func Wrap(err error, format string, args ...any) error {
	if err == nil {
		return nil
	}

	msg := format
	if len(args) > 0 {
		msg = fmt.Sprintf(format, args...)
	}

	w := &wrapped{cause: err, msg: msg}
	if !hasStack(err) {
		w.pcs = callers()
	}

	return w
}

// WrapAs classifies err: the result has code c and the client-safe message msg, and err stays in the chain as the
// cause (errors.Is and errors.As still find it, and its text shows in Error() and the logs). It captures the stack
// only when nothing in the chain carries one yet. It returns nil for a nil err.
//
//	if errors.Is(err, pgx.ErrNoRows) {
//		return errs.WrapAs(err, errs.NotFound, "order not found")
//	}
func WrapAs(err error, c Coder, msg string, opts ...Option) error {
	if err == nil {
		return nil
	}

	var pcs []uintptr
	if !hasStack(err) {
		pcs = callers()
	}

	return build(spec{cause: err, coder: c, msg: msg, pcs: pcs}, opts)
}

// Field adds a problem with one input field, shown to clients next to the message (an HTTP body's errors list,
// gRPC's BadRequest field violations).
func Field(key, msg string) Option {
	return func(e *Error) { e.fields = append(e.fields, FieldError{Key: key, Message: msg}) }
}

// Error returns the full internal text: the message, then the cause's text ("order not found: no rows").
func (e *Error) Error() string {
	if e.cause == nil {
		return e.msg
	}

	return e.msg + ": " + e.cause.Error()
}

// Unwrap returns the cause given to WrapAs, or nil.
func (e *Error) Unwrap() error { return e.cause }

// Stack returns the program counters captured where the error was created (nil for Define's sentinels and when
// the cause already carried a stack). titen's log package prints it on error lines.
func (e *Error) Stack() []uintptr { return e.pcs }

// Code returns the canonical code, so an *Error is a Coder: New(ErrOrderNotFound, "...") reuses its code.
func (e *Error) Code() Code { return e.code }

// ErrorCode returns the code's name: the custom code's name or the canonical name.
func (e *Error) ErrorCode() string { return e.name }

// Name returns the code's name, like ErrorCode, so an *Error passed to New keeps a custom name.
func (e *Error) Name() string { return e.name }

// HTTPStatus returns the HTTP status for the error: the custom code's override, or the code's status.
func (e *Error) HTTPStatus() int { return e.httpStatus }

// Message returns the client-safe message given to Define, New or WrapAs.
func (e *Error) Message() string { return e.msg }

// Fields returns a copy of the per-field problems.
func (e *Error) Fields() []FieldError { return append([]FieldError(nil), e.fields...) }

// Error returns the context, then the wrapped error's text.
func (w *wrapped) Error() string { return w.msg + ": " + w.cause.Error() }

// Unwrap returns the wrapped error.
func (w *wrapped) Unwrap() error { return w.cause }

// Stack returns the program counters captured by Wrap, or nil when the chain already carried a stack.
func (w *wrapped) Stack() []uintptr { return w.pcs }

// build assembles an *Error from a code, taking the name and HTTP status from c when it carries them (a
// CustomCode or another *Error).
func build(s spec, opts []Option) *Error {
	c := s.coder
	code := Unknown
	if c != nil {
		code = c.Code().orUnknown()
	}

	e := &Error{cause: s.cause, code: code, name: code.String(), httpStatus: code.HTTPStatus(), msg: s.msg, pcs: s.pcs}

	if n, ok := c.(interface{ Name() string }); ok {
		e.name = n.Name()
	}

	if h, ok := c.(interface{ HTTPStatus() int }); ok {
		e.httpStatus = h.HTTPStatus()
	}

	if e.msg == "" {
		e.msg = code.info().message
	}

	for _, o := range opts {
		o(e)
	}

	return e
}

// callers captures the stack of the function that called New, Wrap or WrapAs.
func callers() []uintptr {
	pcs := make([]uintptr, maxStackDepth)

	return pcs[:runtime.Callers(3, pcs)] // skip runtime.Callers, callers and the errs function
}

// hasStack reports whether err or an error it wraps carries a stack: errs' own, titen log.WithStack's, or any
// error with a Stack() []uintptr or StackTrace() []uintptr method.
func hasStack(err error) bool {
	for range maxUnwrap {
		switch e := err.(type) { //nolint:errorlint // walking the chain link by link
		case nil:
			return false
		case interface{ Stack() []uintptr }:
			if len(e.Stack()) > 0 {
				return true
			}
		case interface{ StackTrace() []uintptr }:
			if len(e.StackTrace()) > 0 {
				return true
			}
		}

		joined, next := unwrap(err)
		if joined != nil {
			for _, j := range joined {
				if hasStack(j) {
					return true
				}
			}

			return false
		}

		err = next
	}

	return false
}

// unwrap returns the next link of the chain, or the joined errors of an errors.Join.
func unwrap(err error) (joined []error, next error) {
	switch u := err.(type) { //nolint:errorlint // walking the chain link by link
	case interface{ Unwrap() error }:
		return nil, u.Unwrap()
	case interface{ Unwrap() []error }:
		return u.Unwrap(), nil
	default:
		return nil, nil
	}
}
