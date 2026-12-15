package main

import "github.com/jangkau-solusi-digital/titen/errs"

var (
	// errOrderNotFound is the sentinel for a missing order: 404 over HTTP, NOT_FOUND over gRPC.
	errOrderNotFound = errs.Define(errs.NotFound, "order not found")

	// codeSoldOut is the example's own code. The stock service returns it over gRPC (FAILED_PRECONDITION plus an
	// ErrorInfo); the HTTP API recognises it by name and answers 409 instead of the base code's 400.
	codeSoldOut = errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))
)
