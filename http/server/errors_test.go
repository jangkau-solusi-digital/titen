// No t.Parallel: titentest swaps the global telemetry providers and logger.
package server_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

type errorBody struct {
	Data    map[string]string      `json:"data"`
	Message string                 `json:"message"`
	Errors  []server.ResponseError `json:"errors"`
}

func setupWriteErrTest(t *testing.T, handler http.HandlerFunc) (*titentest.T, http.Handler) {
	t.Helper()

	tt := titentest.New(t)

	return tt, newHandler(handler)
}

func TestWriteErr(t *testing.T) {
	errNotFound := errs.Define(errs.NotFound, "order not found")
	codeSoldOut := errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))

	type args struct {
		err        error
		lineFields []log.Field
	}
	tests := []struct {
		name          string
		args          args
		wantStatus    int
		wantMessage   string
		wantCode      string
		wantErrors    []server.ResponseError
		wantLineError any
		wantLineCode  any
	}{
		{
			name:          "given a plain error when WriteErr called then answers 500 without its text",
			args:          args{err: errors.New("dial tcp 10.0.0.7:5432: refused")},
			wantStatus:    500,
			wantMessage:   "internal error",
			wantErrors:    []server.ResponseError{},
			wantLineError: "dial tcp 10.0.0.7:5432: refused",
		},
		{
			name:          "given a wrapped sentinel when WriteErr called then answers its status, message and code",
			args:          args{err: errs.Wrap(errNotFound, "load order o_1")},
			wantStatus:    404,
			wantMessage:   "order not found",
			wantCode:      "NOT_FOUND",
			wantErrors:    []server.ResponseError{},
			wantLineError: "load order o_1: order not found",
			wantLineCode:  "NOT_FOUND",
		},
		{
			name:          "given a custom code with an override when WriteErr called then answers the override and the custom name",
			args:          args{err: errs.New(codeSoldOut, "this item is sold out")},
			wantStatus:    409,
			wantMessage:   "this item is sold out",
			wantCode:      "ORDER_SOLD_OUT",
			wantErrors:    []server.ResponseError{},
			wantLineError: "this item is sold out",
			wantLineCode:  "ORDER_SOLD_OUT",
		},
		{
			name:          "given field problems when WriteErr called then lists them in errors",
			args:          args{err: errs.New(errs.InvalidArgument, "invalid order", errs.Field("sku", "required"))},
			wantStatus:    400,
			wantMessage:   "invalid order",
			wantCode:      "INVALID_ARGUMENT",
			wantErrors:    []server.ResponseError{{Key: "sku", Message: "required"}},
			wantLineError: "invalid order",
			wantLineCode:  "INVALID_ARGUMENT",
		},
		{
			name:          "given an error already on the line when WriteErr called then keeps the handler's error",
			args:          args{err: errNotFound, lineFields: []log.Field{log.Err(errors.New("logged by the handler"))}},
			wantStatus:    404,
			wantMessage:   "order not found",
			wantCode:      "NOT_FOUND",
			wantErrors:    []server.ResponseError{},
			wantLineError: "logged by the handler",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel, h := setupWriteErrTest(t, func(w http.ResponseWriter, r *http.Request) {
				log.Add(r.Context(), tt.args.lineFields...)
				server.WriteErr(w, r, tt.args.err)
			})

			rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/orders/o_1", nil))

			var body errorBody
			assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantMessage, body.Message)
			assert.Equal(t, tt.wantCode, body.Data["code"])
			assert.NotContains(t, body.Data, "request_id", "the ID travels in X-Request-Id, not the body")
			assert.Equal(t, tt.wantErrors, body.Errors)
			line := tel.Logs().Line("request")
			assert.Equal(t, tt.wantLineError, line["error"])
			assert.Equal(t, tt.wantLineCode, line["error_code"])
		})
	}
}
