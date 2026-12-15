// Testify, table-driven.
package grpcx_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/grpcx"
)

func TestCodeName(t *testing.T) {
	t.Parallel()

	type args struct {
		code codes.Code
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given OK when CodeName called then returns OK", args: args{code: codes.OK}, want: "OK"},
		{name: "given Canceled when CodeName called then returns the gRPC spelling CANCELLED", args: args{code: codes.Canceled}, want: "CANCELLED"},
		{name: "given FailedPrecondition when CodeName called then returns FAILED_PRECONDITION", args: args{code: codes.FailedPrecondition}, want: "FAILED_PRECONDITION"},
		{name: "given Unauthenticated when CodeName called then returns UNAUTHENTICATED", args: args{code: codes.Unauthenticated}, want: "UNAUTHENTICATED"},
		{name: "given a code outside the spec when CodeName called then returns its number", args: args{code: codes.Code(42)}, want: "42"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, grpcx.CodeName(tt.args.code))
		})
	}
}

func TestToGRPC(t *testing.T) {
	t.Parallel()

	type args struct {
		code errs.Code
	}
	tests := []struct {
		name string
		args args
		want codes.Code
	}{
		{name: "given NotFound when ToGRPC called then returns codes.NotFound", args: args{code: errs.NotFound}, want: codes.NotFound},
		{name: "given Canceled when ToGRPC called then returns codes.Canceled", args: args{code: errs.Canceled}, want: codes.Canceled},
		{name: "given Unauthenticated when ToGRPC called then returns codes.Unauthenticated", args: args{code: errs.Unauthenticated}, want: codes.Unauthenticated},
		{name: "given an invalid code when ToGRPC called then returns codes.Unknown", args: args{code: 0}, want: codes.Unknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, grpcx.ToGRPC(tt.args.code))
		})
	}
}

func TestFromGRPC(t *testing.T) {
	t.Parallel()

	type args struct {
		code codes.Code
	}
	tests := []struct {
		name string
		args args
		want errs.Code
	}{
		{name: "given codes.FailedPrecondition when FromGRPC called then returns FailedPrecondition", args: args{code: codes.FailedPrecondition}, want: errs.FailedPrecondition},
		{name: "given codes.DataLoss when FromGRPC called then returns DataLoss", args: args{code: codes.DataLoss}, want: errs.DataLoss},
		{name: "given codes.OK when FromGRPC called then returns Unknown", args: args{code: codes.OK}, want: errs.Unknown},
		{name: "given a code outside the spec when FromGRPC called then returns Unknown", args: args{code: codes.Code(42)}, want: errs.Unknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, grpcx.FromGRPC(tt.args.code))
		})
	}
}
