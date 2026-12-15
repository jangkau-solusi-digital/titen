package errs

import (
	"fmt"
	"net/http"
)

// MustCode declares your own code on top of base, which decides the HTTP status and the gRPC code (WithHTTPStatus
// overrides the HTTP status). Declare it once, as a package variable:
//
//	var CodeSoldOut = errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))
//
// It panics when name isn't UPPER_SNAKE_CASE or is a canonical name ("NOT_FOUND"), when base isn't a valid code,
// or when an option is invalid: a typo fails the service at startup, like regexp.MustCompile.
func MustCode(name string, base Code, opts ...CodeOption) CustomCode {
	if !upperSnake(name) {
		panic(fmt.Sprintf("errs: custom code %q is not UPPER_SNAKE_CASE", name))
	}

	if builtinName(name) {
		panic(fmt.Sprintf("errs: custom code %q reuses a canonical code's name", name))
	}

	if !base.valid() {
		panic(fmt.Sprintf("errs: custom code %q has an invalid base code %d", name, base))
	}

	c := CustomCode{name: name, base: base}
	for _, o := range opts {
		o(&c)
	}

	return c
}

// WithHTTPStatus answers HTTP requests failing with the custom code with status instead of the base code's
// (gRPC has a fixed set of codes, so gRPC callers still get the base code). status must be 4xx or 5xx; MustCode
// panics otherwise.
func WithHTTPStatus(status int) CodeOption {
	return func(c *CustomCode) {
		if status < http.StatusBadRequest || status > 599 {
			panic(fmt.Sprintf("errs: custom code %q: HTTP status %d is not 4xx or 5xx", c.name, status))
		}

		c.httpStatus = status
	}
}

// Code returns the base code.
func (c CustomCode) Code() Code { return c.base }

// Name returns the code's name ("ORDER_SOLD_OUT").
func (c CustomCode) Name() string { return c.name }

// String returns the code's name, like Name.
func (c CustomCode) String() string { return c.name }

// HTTPStatus returns the WithHTTPStatus override, or the base code's status.
func (c CustomCode) HTTPStatus() int {
	if c.httpStatus != 0 {
		return c.httpStatus
	}

	return c.base.HTTPStatus()
}

// upperSnake reports whether s is UPPER_SNAKE_CASE: an uppercase letter, then uppercase letters, digits and
// single underscores, not ending in one.
func upperSnake(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' || s[len(s)-1] == '_' {
		return false
	}

	for i := 1; i < len(s); i++ {
		switch b := s[i]; {
		case b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		case b == '_' && s[i-1] != '_':
		default:
			return false
		}
	}

	return true
}
