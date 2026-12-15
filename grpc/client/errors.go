package grpcclient

import (
	"errors"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/grpcx"
)

var (
	_ errs.Coded                               = (*statusError)(nil)
	_ interface{ GRPCStatus() *status.Status } = (*callError)(nil)
)

// classify wraps a failed call's error so titen's errs package reads it: errs.CodeOf maps the gRPC code, and
// errs.NameOf and errs.HasCode see the downstream's custom code from its ErrorInfo reason. status.Code,
// status.FromError and errors.Is (ErrCircuitOpen, ...) keep working: the original error is still in the chain.
func classify(err error) error {
	if err == nil {
		return nil
	}

	var already errs.Coded
	if errors.As(err, &already) {
		return err
	}

	st, ok := status.FromError(err)
	if !ok {
		return err
	}

	code := grpcx.FromGRPC(st.Code())

	return &statusError{err: err, code: code, name: reasonOr(st, code.String())}
}

// Error returns the original error's text.
func (e *statusError) Error() string { return e.err.Error() }

// Unwrap returns the original error.
func (e *statusError) Unwrap() error { return e.err }

// GRPCStatus returns the original error's status, for status.Code and status.FromError.
func (e *statusError) GRPCStatus() *status.Status { return status.Convert(e.err) }

// Code returns the errs code of the call's gRPC code.
func (e *statusError) Code() errs.Code { return e.code }

// ErrorCode returns the downstream's custom code (its ErrorInfo reason) or the canonical code's name.
func (e *statusError) ErrorCode() string { return e.name }

// reasonOr returns the reason of the status's ErrorInfo detail, or fallback when it has none.
func reasonOr(st *status.Status, fallback string) string {
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok && info.GetReason() != "" {
			return info.GetReason()
		}
	}

	return fallback
}

// Error implements error.
func (e *callError) Error() string { return e.err.Error() }

// Unwrap returns the wrapped sentinel and cause.
func (e *callError) Unwrap() error { return e.err }

// GRPCStatus lets status.FromError and status.Code read the error's code.
func (e *callError) GRPCStatus() *status.Status { return status.New(e.code, e.err.Error()) }
