// No t.Parallel: titentest swaps the global telemetry providers and logger.
package titengin_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/errs"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func setupErrorsTest(t *testing.T, behindServer bool, handler gin.HandlerFunc) (*titentest.T, http.Handler) {
	t.Helper()

	tel := titentest.New(t)
	r := titengin.New()
	r.GET("/orders/:id", handler)

	handlers := map[bool]http.Handler{true: server.New(r, server.WithoutAdmin()).Handler(), false: r}

	return tel, handlers[behindServer]
}

func TestMiddleware_HandlerErrors(t *testing.T) {
	errNotFound := errs.Define(errs.NotFound, "order not found")

	type args struct {
		handler      gin.HandlerFunc
		behindServer bool
	}
	tests := []struct {
		name         string
		args         args
		wantStatus   int
		wantMessage  string
		wantCode     any
		wantLineCode any
	}{
		{
			name:         "given a coded error behind http/server when the handler wrote nothing then answers from the error",
			args:         args{behindServer: true, handler: func(c *gin.Context) { _ = c.Error(errs.Wrap(errNotFound, "load order")) }},
			wantStatus:   404,
			wantMessage:  "order not found",
			wantCode:     "NOT_FOUND",
			wantLineCode: "NOT_FOUND",
		},
		{
			name:         "given a coded error standalone when the handler wrote nothing then answers from the error",
			args:         args{handler: func(c *gin.Context) { _ = c.Error(errs.Wrap(errNotFound, "load order")) }},
			wantStatus:   404,
			wantMessage:  "order not found",
			wantCode:     "NOT_FOUND",
			wantLineCode: "NOT_FOUND",
		},
		{
			name:        "given a plain error when the handler wrote nothing then answers 500 without its text",
			args:        args{behindServer: true, handler: func(c *gin.Context) { _ = c.Error(errors.New("db password rejected")) }},
			wantStatus:  500,
			wantMessage: "internal error",
		},
		{
			name: "given an error when the handler wrote its own response then keeps it",
			args: args{behindServer: true, handler: func(c *gin.Context) {
				_ = c.Error(errNotFound)
				c.JSON(http.StatusTeapot, server.Response{Message: "custom"})
			}},
			wantStatus:  http.StatusTeapot,
			wantMessage: "custom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel, h := setupErrorsTest(t, tt.args.behindServer, tt.args.handler)

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/orders/o_1", nil))

			var body struct {
				Data    map[string]any `json:"data"`
				Message string         `json:"message"`
			}
			assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantMessage, body.Message)
			assert.Equal(t, tt.wantCode, body.Data["code"])
			assert.Equal(t, tt.wantLineCode, tel.Logs().Line("request")["error_code"])
		})
	}
}
