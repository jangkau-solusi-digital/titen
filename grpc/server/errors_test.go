// No t.Parallel: titentest swaps the global telemetry providers and logger.
package grpcserver_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func setupErrorsTest(t *testing.T, handlerErr error) (*titentest.T, error) {
	t.Helper()

	tel := titentest.New(t)
	conn := startBuf(t, newServer(), &echoService{unary: func(context.Context, *structpb.Struct) (*structpb.Struct, error) {
		return nil, handlerErr
	}})

	_, err := echo(testCtx(t), conn, nil)

	return tel, err
}

func TestToStatus(t *testing.T) {
	errNotFound := errs.Define(errs.NotFound, "order not found")
	codeSoldOut := errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))

	type args struct {
		err error
	}
	tests := []struct {
		name          string
		args          args
		wantCode      codes.Code
		wantMessage   string
		wantDetails   []proto.Message
		wantLineError any
		wantLineCode  any
	}{
		{
			name:          "given a plain error when the handler returns it then the caller gets INTERNAL without its text",
			args:          args{err: errors.New("dial tcp 10.0.0.7:5432: refused")},
			wantCode:      codes.Internal,
			wantMessage:   "internal error",
			wantLineError: "dial tcp 10.0.0.7:5432: refused",
		},
		{
			name:          "given a wrapped sentinel when the handler returns it then the caller gets its code and safe message",
			args:          args{err: errs.Wrap(errNotFound, "load order o_1")},
			wantCode:      codes.NotFound,
			wantMessage:   "order not found",
			wantLineError: "load order o_1: order not found",
			wantLineCode:  "NOT_FOUND",
		},
		{
			name:          "given a custom code when the handler returns it then the caller gets the base code and an ErrorInfo",
			args:          args{err: errs.New(codeSoldOut, "this item is sold out")},
			wantCode:      codes.FailedPrecondition,
			wantMessage:   "this item is sold out",
			wantDetails:   []proto.Message{&errdetails.ErrorInfo{Reason: "ORDER_SOLD_OUT", Domain: "titen.test.Echo"}},
			wantLineError: "this item is sold out",
			wantLineCode:  "ORDER_SOLD_OUT",
		},
		{
			name:        "given field problems when the handler returns them then the caller gets BadRequest violations",
			args:        args{err: errs.New(errs.InvalidArgument, "invalid order", errs.Field("sku", "required"))},
			wantCode:    codes.InvalidArgument,
			wantMessage: "invalid order",
			wantDetails: []proto.Message{&errdetails.BadRequest{FieldViolations: []*errdetails.BadRequest_FieldViolation{
				{Field: "sku", Description: "required"},
			}}},
			wantLineError: "invalid order",
			wantLineCode:  "INVALID_ARGUMENT",
		},
		{
			name:          "given a wrapped status error when the handler returns it then the caller gets the wrapped status only",
			args:          args{err: fmt.Errorf("charge via psp-internal.svc: %w", status.Error(codes.NotFound, "no such card"))},
			wantCode:      codes.NotFound,
			wantMessage:   "no such card",
			wantLineError: "charge via psp-internal.svc: rpc error: code = NotFound desc = no such card",
		},
		{
			name:          "given a status error when the handler returns it as is then it passes through",
			args:          args{err: status.Error(codes.AlreadyExists, "order exists")},
			wantCode:      codes.AlreadyExists,
			wantMessage:   "order exists",
			wantLineError: "order exists",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel, err := setupErrorsTest(t, tt.args.err)

			st := status.Convert(err)
			assert.Equal(t, tt.wantCode, st.Code())
			assert.Equal(t, tt.wantMessage, st.Message())
			assertDetails(t, tt.wantDetails, st.Details())
			line := tel.Logs().Line("rpc")
			assert.Equal(t, tt.wantLineError, line["error"])
			assert.Equal(t, tt.wantLineCode, line["error_code"])
		})
	}
}

// assertDetails compares status details with proto.Equal (their internal state makes assert.Equal unreliable).
func assertDetails(t *testing.T, want []proto.Message, got []any) {
	t.Helper()

	assert.Len(t, got, len(want))

	for i := range min(len(want), len(got)) {
		msg, _ := got[i].(proto.Message)
		assert.True(t, proto.Equal(want[i], msg), "detail %d: want %v, got %v", i, want[i], got[i])
	}
}
