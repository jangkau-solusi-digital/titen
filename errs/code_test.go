// Testify, table-driven.
package errs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/errs"
)

func TestCode_String(t *testing.T) {
	t.Parallel()

	type args struct {
		code errs.Code
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given NotFound when String called then returns NOT_FOUND", args: args{code: errs.NotFound}, want: "NOT_FOUND"},
		{name: "given Canceled when String called then returns the gRPC spelling CANCELLED", args: args{code: errs.Canceled}, want: "CANCELLED"},
		{name: "given Unauthenticated when String called then returns UNAUTHENTICATED", args: args{code: errs.Unauthenticated}, want: "UNAUTHENTICATED"},
		{name: "given the zero code when String called then returns CODE(0)", args: args{code: 0}, want: "CODE(0)"},
		{name: "given a code past the last when String called then returns CODE(n)", args: args{code: 99}, want: "CODE(99)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.code.String())
		})
	}
}

func TestCode_HTTPStatus(t *testing.T) {
	t.Parallel()

	type args struct {
		code errs.Code
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{name: "given InvalidArgument when HTTPStatus called then returns 400", args: args{code: errs.InvalidArgument}, want: 400},
		{name: "given FailedPrecondition when HTTPStatus called then returns 400", args: args{code: errs.FailedPrecondition}, want: 400},
		{name: "given OutOfRange when HTTPStatus called then returns 400", args: args{code: errs.OutOfRange}, want: 400},
		{name: "given Unauthenticated when HTTPStatus called then returns 401", args: args{code: errs.Unauthenticated}, want: 401},
		{name: "given PermissionDenied when HTTPStatus called then returns 403", args: args{code: errs.PermissionDenied}, want: 403},
		{name: "given NotFound when HTTPStatus called then returns 404", args: args{code: errs.NotFound}, want: 404},
		{name: "given AlreadyExists when HTTPStatus called then returns 409", args: args{code: errs.AlreadyExists}, want: 409},
		{name: "given Aborted when HTTPStatus called then returns 409", args: args{code: errs.Aborted}, want: 409},
		{name: "given ResourceExhausted when HTTPStatus called then returns 429", args: args{code: errs.ResourceExhausted}, want: 429},
		{name: "given Canceled when HTTPStatus called then returns 499", args: args{code: errs.Canceled}, want: 499},
		{name: "given Internal when HTTPStatus called then returns 500", args: args{code: errs.Internal}, want: 500},
		{name: "given Unknown when HTTPStatus called then returns 500", args: args{code: errs.Unknown}, want: 500},
		{name: "given DataLoss when HTTPStatus called then returns 500", args: args{code: errs.DataLoss}, want: 500},
		{name: "given Unimplemented when HTTPStatus called then returns 501", args: args{code: errs.Unimplemented}, want: 501},
		{name: "given Unavailable when HTTPStatus called then returns 503", args: args{code: errs.Unavailable}, want: 503},
		{name: "given DeadlineExceeded when HTTPStatus called then returns 504", args: args{code: errs.DeadlineExceeded}, want: 504},
		{name: "given an invalid code when HTTPStatus called then returns 500", args: args{code: 0}, want: 500},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.code.HTTPStatus())
		})
	}
}

func TestCode_IsServerError(t *testing.T) {
	t.Parallel()

	type args struct {
		code errs.Code
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given Internal when IsServerError called then returns true", args: args{code: errs.Internal}, want: true},
		{name: "given Unknown when IsServerError called then returns true", args: args{code: errs.Unknown}, want: true},
		{name: "given DataLoss when IsServerError called then returns true", args: args{code: errs.DataLoss}, want: true},
		{name: "given Unavailable when IsServerError called then returns true", args: args{code: errs.Unavailable}, want: true},
		{name: "given DeadlineExceeded when IsServerError called then returns true", args: args{code: errs.DeadlineExceeded}, want: true},
		{name: "given Unimplemented when IsServerError called then returns true", args: args{code: errs.Unimplemented}, want: true},
		{name: "given an invalid code when IsServerError called then counts it as Unknown", args: args{code: 0}, want: true},
		{name: "given NotFound when IsServerError called then returns false", args: args{code: errs.NotFound}},
		{name: "given FailedPrecondition when IsServerError called then returns false", args: args{code: errs.FailedPrecondition}},
		{name: "given Canceled when IsServerError called then returns false", args: args{code: errs.Canceled}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.code.IsServerError())
		})
	}
}

func TestCode_Code(t *testing.T) {
	t.Parallel()

	assert.Equal(t, errs.NotFound, errs.NotFound.Code())
}

func TestFromHTTPStatus(t *testing.T) {
	t.Parallel()

	type args struct {
		status int
	}
	tests := []struct {
		name string
		args args
		want errs.Code
	}{
		{name: "given 400 when FromHTTPStatus called then returns InvalidArgument", args: args{status: 400}, want: errs.InvalidArgument},
		{name: "given 422 when FromHTTPStatus called then returns InvalidArgument", args: args{status: 422}, want: errs.InvalidArgument},
		{name: "given 401 when FromHTTPStatus called then returns Unauthenticated", args: args{status: 401}, want: errs.Unauthenticated},
		{name: "given 403 when FromHTTPStatus called then returns PermissionDenied", args: args{status: 403}, want: errs.PermissionDenied},
		{name: "given 404 when FromHTTPStatus called then returns NotFound", args: args{status: 404}, want: errs.NotFound},
		{name: "given 408 when FromHTTPStatus called then returns DeadlineExceeded", args: args{status: 408}, want: errs.DeadlineExceeded},
		{name: "given 409 when FromHTTPStatus called then returns Aborted", args: args{status: 409}, want: errs.Aborted},
		{name: "given 412 when FromHTTPStatus called then returns FailedPrecondition", args: args{status: 412}, want: errs.FailedPrecondition},
		{name: "given 416 when FromHTTPStatus called then returns OutOfRange", args: args{status: 416}, want: errs.OutOfRange},
		{name: "given 429 when FromHTTPStatus called then returns ResourceExhausted", args: args{status: 429}, want: errs.ResourceExhausted},
		{name: "given 499 when FromHTTPStatus called then returns Canceled", args: args{status: 499}, want: errs.Canceled},
		{name: "given 500 when FromHTTPStatus called then returns Internal", args: args{status: 500}, want: errs.Internal},
		{name: "given 501 when FromHTTPStatus called then returns Unimplemented", args: args{status: 501}, want: errs.Unimplemented},
		{name: "given 502 when FromHTTPStatus called then returns Unavailable", args: args{status: 502}, want: errs.Unavailable},
		{name: "given 503 when FromHTTPStatus called then returns Unavailable", args: args{status: 503}, want: errs.Unavailable},
		{name: "given 504 when FromHTTPStatus called then returns DeadlineExceeded", args: args{status: 504}, want: errs.DeadlineExceeded},
		{name: "given 418 when FromHTTPStatus called then returns Unknown", args: args{status: 418}, want: errs.Unknown},
		{name: "given 200 when FromHTTPStatus called then returns Unknown", args: args{status: 200}, want: errs.Unknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, errs.FromHTTPStatus(tt.args.status))
		})
	}
}
