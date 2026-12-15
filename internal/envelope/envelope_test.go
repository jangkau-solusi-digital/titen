// Testify, table-driven.
package envelope_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/envelope"
)

func TestMarshal(t *testing.T) {
	t.Parallel()

	type args struct {
		message string
		data    any
		errs    []envelope.Error
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "given nil data and errors when Marshal called then encodes them as an empty object and array",
			args:    args{message: "ok"},
			want:    `{"message":"ok","data":{},"errors":[]}`,
			wantErr: assert.NoError,
		},
		{
			name:    "given data and errors when Marshal called then encodes them as given",
			args:    args{message: "invalid", data: map[string]string{"id": "1"}, errs: []envelope.Error{{Key: "email", Message: "bad"}}},
			want:    `{"message":"invalid","data":{"id":"1"},"errors":[{"key":"email","message":"bad"}]}`,
			wantErr: assert.NoError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := envelope.Marshal(tt.args.message, tt.args.data, tt.args.errs)

			tt.wantErr(t, err)
			assert.JSONEq(t, tt.want, string(got))
			assert.Less(t, strings.Index(string(got), `"message"`), strings.Index(string(got), `"data"`))
			assert.Less(t, strings.Index(string(got), `"data"`), strings.Index(string(got), `"errors"`))
		})
	}
}

func TestWrite(t *testing.T) {
	t.Parallel()

	type args struct {
		code int
		body envelope.Body
	}
	tests := []struct {
		name     string
		args     args
		wantCode int
		wantBody string
	}{
		{
			name: "given a body with data and errors when Write called then writes JSON with the status and safe headers",
			args: args{
				code: http.StatusBadRequest,
				body: envelope.Body{Message: "invalid", Data: map[string]string{"id": "1"}, Errors: []envelope.Error{{Key: "email", Message: "bad"}}},
			},
			wantCode: http.StatusBadRequest,
			wantBody: `{"message":"invalid","data":{"id":"1"},"errors":[{"key":"email","message":"bad"}]}`,
		},
		{
			name:     "given an empty body when Write called then writes an empty object and array",
			args:     args{code: http.StatusOK, body: envelope.Body{Message: "ok"}},
			wantCode: http.StatusOK,
			wantBody: `{"message":"ok","data":{},"errors":[]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()

			envelope.Write(rec, tt.args.code, tt.args.body)

			assert.Equal(t, tt.wantCode, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			assert.JSONEq(t, tt.wantBody, rec.Body.String())
		})
	}
}
