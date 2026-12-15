// Testify, table-driven.
package errs_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// foreignCodedError is another package's error carrying a code, like the gRPC client's.
type foreignCodedError struct{ name string }

func (e foreignCodedError) Error() string     { return "rpc error" }
func (e foreignCodedError) Code() errs.Code   { return errs.FailedPrecondition }
func (e foreignCodedError) ErrorCode() string { return e.name }

func TestCodeOf(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want errs.Code
	}{
		{name: "given nil when CodeOf called then returns Unknown", want: errs.Unknown},
		{name: "given a plain error when CodeOf called then returns Unknown", args: args{err: errNoRows}, want: errs.Unknown},
		{name: "given a wrapped sentinel when CodeOf called then returns its code", args: args{err: fmt.Errorf("x: %w", errs.Wrap(errOrderNotFound, "load"))}, want: errs.NotFound},
		{name: "given a custom code when CodeOf called then returns the base code", args: args{err: errs.New(codeSoldOut, "sold out")}, want: errs.FailedPrecondition},
		{name: "given a reclassified error when CodeOf called then returns the outer code", args: args{err: errs.WrapAs(errOrderNotFound, errs.Internal, "bad")}, want: errs.Internal},
		{name: "given context.Canceled when CodeOf called then returns Canceled", args: args{err: fmt.Errorf("query: %w", context.Canceled)}, want: errs.Canceled},
		{name: "given context.DeadlineExceeded when CodeOf called then returns DeadlineExceeded", args: args{err: context.DeadlineExceeded}, want: errs.DeadlineExceeded},
		{name: "given a joined error when CodeOf called then the first coded one wins", args: args{err: errors.Join(errNoRows, errOrderNotFound)}, want: errs.NotFound},
		{name: "given a foreign coded error when CodeOf called then reads its code", args: args{err: foreignCodedError{name: "ORDER_SOLD_OUT"}}, want: errs.FailedPrecondition},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, errs.CodeOf(tt.args.err))
		})
	}
}

func TestNameOf(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given nil when NameOf called then returns empty"},
		{name: "given a plain error when NameOf called then returns empty", args: args{err: errNoRows}},
		{name: "given a bare context error when NameOf called then returns empty", args: args{err: context.Canceled}},
		{name: "given a canonical code when NameOf called then returns its name", args: args{err: errs.Wrap(errOrderNotFound, "load")}, want: "NOT_FOUND"},
		{name: "given a custom code when NameOf called then returns the custom name", args: args{err: errs.New(codeSoldOut, "sold out")}, want: "ORDER_SOLD_OUT"},
		{name: "given a foreign coded error when NameOf called then reads its name", args: args{err: foreignCodedError{name: "ORDER_SOLD_OUT"}}, want: "ORDER_SOLD_OUT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, errs.NameOf(tt.args.err))
		})
	}
}

func TestHasCode(t *testing.T) {
	t.Parallel()

	type args struct {
		err  error
		code errs.Coder
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given the same canonical code when HasCode called then returns true", args: args{err: errs.Wrap(errOrderNotFound, "load"), code: errs.NotFound}, want: true},
		{name: "given another canonical code when HasCode called then returns false", args: args{err: errOrderNotFound, code: errs.Internal}},
		{name: "given a custom code's base when HasCode called then returns true", args: args{err: errs.New(codeSoldOut, "sold out"), code: errs.FailedPrecondition}, want: true},
		{name: "given the custom code when HasCode called then returns true", args: args{err: errs.New(codeSoldOut, "sold out"), code: codeSoldOut}, want: true},
		{
			name: "given the same name declared elsewhere when HasCode called then returns true",
			args: args{err: foreignCodedError{name: "ORDER_SOLD_OUT"}, code: errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition)},
			want: true,
		},
		{name: "given a canonical error and a custom code when HasCode called then returns false", args: args{err: errs.New(errs.FailedPrecondition, "no"), code: codeSoldOut}},
		{name: "given a context error when HasCode called then matches its code", args: args{err: context.DeadlineExceeded, code: errs.DeadlineExceeded}, want: true},
		{name: "given nil when HasCode called then returns false", args: args{code: errs.Unknown}},
		{name: "given a nil coder when HasCode called then returns false", args: args{err: errOrderNotFound}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, errs.HasCode(tt.args.err, tt.args.code))
		})
	}
}

func TestPublic(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want errs.PublicError
	}{
		{
			name: "given a plain error when Public called then hides its text",
			args: args{err: errors.New("dial tcp 10.0.0.7:5432: refused")},
			want: errs.PublicError{Code: errs.Unknown, Message: "internal error", HTTPStatus: 500},
		},
		{
			name: "given a coded error wrapped with context when Public called then shows only the coded message",
			args: args{err: errs.Wrap(errs.WrapAs(errNoRows, errs.NotFound, "order not found"), "load order o_1")},
			want: errs.PublicError{Code: errs.NotFound, Name: "NOT_FOUND", Message: "order not found", HTTPStatus: 404},
		},
		{
			name: "given fields when Public called then returns them",
			args: args{err: errs.New(errs.InvalidArgument, "invalid order", errs.Field("sku", "required"))},
			want: errs.PublicError{Code: errs.InvalidArgument, Name: "INVALID_ARGUMENT", Message: "invalid order", HTTPStatus: 400, Fields: []errs.FieldError{{Key: "sku", Message: "required"}}},
		},
		{
			name: "given an internal error with fields when Public called then hides message and fields",
			args: args{err: errs.New(errs.Internal, "ledger out of balance for tenant 42", errs.Field("tenant", "42"))},
			want: errs.PublicError{Code: errs.Internal, Name: "INTERNAL", Message: "internal error", HTTPStatus: 500},
		},
		{
			name: "given a custom code with an override when Public called then returns its name and status",
			args: args{err: errs.New(codeSoldOut, "this item is sold out")},
			want: errs.PublicError{Code: errs.FailedPrecondition, Name: "ORDER_SOLD_OUT", Message: "this item is sold out", HTTPStatus: 409},
		},
		{
			name: "given a foreign coded error when Public called then uses the code's generic message",
			args: args{err: foreignCodedError{name: "ORDER_SOLD_OUT"}},
			want: errs.PublicError{Code: errs.FailedPrecondition, Name: "ORDER_SOLD_OUT", Message: "failed precondition", HTTPStatus: 400},
		},
		{
			name: "given a deadline when Public called then returns 504",
			args: args{err: context.DeadlineExceeded},
			want: errs.PublicError{Code: errs.DeadlineExceeded, Message: "deadline exceeded", HTTPStatus: 504},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, errs.Public(tt.args.err))
		})
	}
}

func TestHTTPStatusOf(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{name: "given a plain error when HTTPStatusOf called then returns 500", args: args{err: errNoRows}, want: 500},
		{name: "given a not found error when HTTPStatusOf called then returns 404", args: args{err: errOrderNotFound}, want: 404},
		{name: "given a custom override when HTTPStatusOf called then returns the override", args: args{err: errs.New(codeSoldOut, "sold out")}, want: 409},
		{name: "given a canceled request when HTTPStatusOf called then returns 499", args: args{err: context.Canceled}, want: 499},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, errs.HTTPStatusOf(tt.args.err))
		})
	}
}
