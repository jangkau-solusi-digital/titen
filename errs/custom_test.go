// Testify, table-driven.
package errs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/errs"
)

func TestMustCode(t *testing.T) {
	t.Parallel()

	type args struct {
		name string
		opts []errs.CodeOption
		base errs.Code
	}
	tests := []struct {
		name      string
		args      args
		wantPanic assert.PanicAssertionFunc
		wantName  string
		wantBase  errs.Code
	}{
		{
			name:      "given a valid name and base when MustCode called then returns the code",
			args:      args{name: "ORDER_SOLD_OUT", base: errs.FailedPrecondition},
			wantPanic: assert.NotPanics,
			wantName:  "ORDER_SOLD_OUT",
			wantBase:  errs.FailedPrecondition,
		},
		{
			name:      "given digits in the name when MustCode called then accepts it",
			args:      args{name: "V2_LIMIT", base: errs.ResourceExhausted},
			wantPanic: assert.NotPanics,
			wantName:  "V2_LIMIT",
			wantBase:  errs.ResourceExhausted,
		},
		{
			name:      "given a valid HTTP override when MustCode called then returns the code",
			args:      args{name: "PAYMENT_REQUIRED", base: errs.FailedPrecondition, opts: []errs.CodeOption{errs.WithHTTPStatus(402)}},
			wantPanic: assert.NotPanics,
			wantName:  "PAYMENT_REQUIRED",
			wantBase:  errs.FailedPrecondition,
		},
		{name: "given a lowercase name when MustCode called then panics", args: args{name: "sold_out", base: errs.FailedPrecondition}, wantPanic: assert.Panics},
		{name: "given a leading digit when MustCode called then panics", args: args{name: "2FA_REQUIRED", base: errs.Unauthenticated}, wantPanic: assert.Panics},
		{name: "given a double underscore when MustCode called then panics", args: args{name: "SOLD__OUT", base: errs.FailedPrecondition}, wantPanic: assert.Panics},
		{name: "given a trailing underscore when MustCode called then panics", args: args{name: "SOLD_OUT_", base: errs.FailedPrecondition}, wantPanic: assert.Panics},
		{name: "given an empty name when MustCode called then panics", args: args{base: errs.FailedPrecondition}, wantPanic: assert.Panics},
		{name: "given a canonical name when MustCode called then panics", args: args{name: "NOT_FOUND", base: errs.NotFound}, wantPanic: assert.Panics},
		{name: "given OK as the name when MustCode called then panics", args: args{name: "OK", base: errs.NotFound}, wantPanic: assert.Panics},
		{name: "given an invalid base when MustCode called then panics", args: args{name: "SOLD_OUT"}, wantPanic: assert.Panics},
		{
			name:      "given a 2xx override when MustCode called then panics",
			args:      args{name: "SOLD_OUT", base: errs.FailedPrecondition, opts: []errs.CodeOption{errs.WithHTTPStatus(200)}},
			wantPanic: assert.Panics,
		},
		{
			name:      "given an override past 599 when MustCode called then panics",
			args:      args{name: "SOLD_OUT", base: errs.FailedPrecondition, opts: []errs.CodeOption{errs.WithHTTPStatus(600)}},
			wantPanic: assert.Panics,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got errs.CustomCode
			tt.wantPanic(t, func() { got = errs.MustCode(tt.args.name, tt.args.base, tt.args.opts...) })

			assert.Equal(t, tt.wantName, got.Name())
			assert.Equal(t, tt.wantName, got.String())
			assert.Equal(t, tt.wantBase, got.Code())
		})
	}
}

func TestCustomCode_HTTPStatus(t *testing.T) {
	t.Parallel()

	type args struct {
		code errs.CustomCode
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{
			name: "given no override when HTTPStatus called then returns the base code's status",
			args: args{code: errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition)},
			want: 400,
		},
		{
			name: "given an override when HTTPStatus called then returns the override",
			args: args{code: errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))},
			want: 409,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.code.HTTPStatus())
		})
	}
}
