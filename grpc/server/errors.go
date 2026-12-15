package grpcserver

import (
	"context"
	"errors"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/grpcx"
)

// internalMessage is what callers see for a plain error: its text may name hosts, queries or other internals.
const internalMessage = "internal error"

// toStatus turns what a handler returned into the status the caller gets, never leaking internal text:
//
//   - a status error the handler returned as is passes through (it chose the code and message);
//   - an error with an errs code becomes its code, its client-safe message, BadRequest field violations and,
//     for custom codes, an ErrorInfo whose reason is the code's name and whose domain is the gRPC service;
//   - a bare context error becomes DEADLINE_EXCEEDED or CANCELLED;
//   - a wrapped status error keeps the wrapped status (not the wrapper's text);
//   - anything else becomes INTERNAL "internal error".
func toStatus(err error, domain string) error {
	if err == nil {
		return nil
	}

	if _, direct := err.(grpcStatuser); direct && errs.NameOf(err) == "" {
		return err
	}

	if errs.NameOf(err) != "" {
		return codedStatus(err, domain)
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return status.FromContextError(err).Err()
	}

	var wrapped grpcStatuser
	if errors.As(err, &wrapped) {
		return wrapped.GRPCStatus().Err()
	}

	return status.Error(codes.Internal, internalMessage)
}

// codedStatus builds the status for an error with an errs code (see toStatus).
func codedStatus(err error, domain string) error {
	p := errs.Public(err)
	st := status.New(grpcx.ToGRPC(p.Code), p.Message)

	var details []protoadapt.MessageV1
	if len(p.Fields) > 0 {
		details = append(details, fieldViolations(p.Fields))
	}

	if p.Name != p.Code.String() {
		details = append(details, &errdetails.ErrorInfo{Reason: p.Name, Domain: domain})
	}

	if len(details) == 0 {
		return st.Err()
	}

	if withDetails, derr := st.WithDetails(details...); derr == nil {
		st = withDetails
	}

	return st.Err()
}

// fieldViolations turns field problems into a BadRequest detail.
func fieldViolations(fields []errs.FieldError) *errdetails.BadRequest {
	br := &errdetails.BadRequest{FieldViolations: make([]*errdetails.BadRequest_FieldViolation, 0, len(fields))}
	for _, f := range fields {
		br.FieldViolations = append(br.FieldViolations, &errdetails.BadRequest_FieldViolation{Field: f.Key, Description: f.Message})
	}

	return br
}
