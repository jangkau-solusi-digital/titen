package grpcclient_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen/errs"
	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
)

func setupErrorsTest(t *testing.T, serverErr error) *grpcclient.Conn {
	t.Helper()

	srv := &fakeServer{fn: func(context.Context, int64) error { return serverErr }}

	return dial(t, srv, grpcclient.WithoutRetry())
}

// soldOut builds a FAILED_PRECONDITION status carrying an ErrorInfo, as titen's gRPC server sends for a custom code.
func soldOut(t *testing.T) error {
	t.Helper()

	st, err := status.New(codes.FailedPrecondition, "this item is sold out").
		WithDetails(&errdetails.ErrorInfo{Reason: "ORDER_SOLD_OUT", Domain: "stock.v1.Stock"})
	assert.NoError(t, err)

	return st.Err()
}

func TestConn_Invoke(t *testing.T) {
	t.Parallel()

	codeSoldOut := errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition)

	type args struct {
		serverErr func(t *testing.T) error
	}
	tests := []struct {
		name        string
		args        args
		wantErr     assert.ErrorAssertionFunc
		wantStatus  codes.Code
		wantCode    errs.Code
		wantName    string
		wantHasCode bool
	}{
		{
			name:       "given a successful call when Invoke called then returns nil",
			args:       args{serverErr: func(*testing.T) error { return nil }},
			wantErr:    assert.NoError,
			wantStatus: codes.OK,
			wantCode:   errs.Unknown,
		},
		{
			name:       "given a NOT_FOUND status when Invoke called then errs reads its code",
			args:       args{serverErr: func(*testing.T) error { return status.Error(codes.NotFound, "no such order") }},
			wantErr:    assert.Error,
			wantStatus: codes.NotFound,
			wantCode:   errs.NotFound,
			wantName:   "NOT_FOUND",
		},
		{
			name:        "given a status with an ErrorInfo when Invoke called then errs reads the downstream's custom code",
			args:        args{serverErr: soldOut},
			wantErr:     assert.Error,
			wantStatus:  codes.FailedPrecondition,
			wantCode:    errs.FailedPrecondition,
			wantName:    "ORDER_SOLD_OUT",
			wantHasCode: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conn := setupErrorsTest(t, tt.args.serverErr(t))

			err := unary(context.Background(), conn)

			tt.wantErr(t, err)
			assert.Equal(t, tt.wantStatus, status.Code(err))
			assert.Equal(t, tt.wantCode, errs.CodeOf(err))
			assert.Equal(t, tt.wantName, errs.NameOf(err))
			assert.Equal(t, tt.wantHasCode, errs.HasCode(err, codeSoldOut))
		})
	}
}

func TestClassify(t *testing.T) {
	t.Parallel()

	t.Run("given a shut down connection when a call is made then the error reads as Canceled everywhere", func(t *testing.T) {
		t.Parallel()

		conn := setupErrorsTest(t, nil)
		assert.NoError(t, grpcclient.Shutdown(context.Background(), conn))

		err := unary(context.Background(), conn)

		assert.ErrorIs(t, err, grpcclient.ErrClientClosed)
		assert.Equal(t, codes.Canceled, status.Code(err))
		assert.Equal(t, errs.Canceled, errs.CodeOf(err))
	})
}
