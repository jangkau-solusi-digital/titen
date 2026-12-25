// No t.Parallel: titentest swaps the global telemetry providers and logger, gin's mode and
// validator are process globals, and one case binds fixed ports (18820–18821).
package titengin_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/jangkau-solusi-digital/titen"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/gin/internal/mocks/ratelimitmock"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

func TestNew(t *testing.T) {
	for _, mode := range engineModes {
		t.Run("given an engine "+mode+" when an order is fetched then one span, metric and log line are recorded", func(t *testing.T) {
			tt, h := setupEngineTest(t, mode)

			rec := serve(h, httptest.NewRequest(http.MethodGet, "/orders/o_7", nil))

			id, err := uuid.FromString(rec.Header().Get("X-Request-Id"))
			assert.NoError(t, err)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			assert.Equal(t, byte(7), id.Version())
			assert.Len(t, tt.Spans(), 1)
			span := tt.Span("GET /orders/:id").HasAttr("http.route", "/orders/:id").HasAttr("http.response.status_code", 200)
			span.HasAttr(server.RequestIDAttr, id.String())
			tt.Metric("http.server.request.duration").Where("http.route", "/orders/:id").HasCount(1)
			assert.Len(t, tt.Logs().Lines(), 1)
			line := tt.Logs().Line("request")
			assert.Equal(t, "/orders/:id", line["route"])
			assert.Equal(t, "o_7", line["order_id"])
			assert.Equal(t, span.Raw().SpanContext().TraceID().String(), line["trace_id"])
		})

		t.Run("given an engine "+mode+" when a handler sets a status without a body then it is written and logged", func(t *testing.T) {
			tt, h := setupEngineTest(t, mode)

			deleted := serve(h, httptest.NewRequest(http.MethodDelete, "/orders/1", nil))
			failed := serve(h, httptest.NewRequest(http.MethodGet, "/fail", nil))

			assert.Equal(t, http.StatusNoContent, deleted.Code)
			assert.EqualValues(t, 204, tt.Logs().Lines()[0]["status"])
			assert.Equal(t, http.StatusBadGateway, failed.Code)
			assert.Equal(t, "1", failed.Header().Get(titen.KeepHeader))
			tt.Span("GET /fail").IsError(true)
		})

		t.Run("given an engine "+mode+" when a handler panics then answers 500 without the panic value", func(t *testing.T) {
			tt, h := setupEngineTest(t, mode)

			rec := serve(h, httptest.NewRequest(http.MethodGet, "/boom", nil))

			assert.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.NotContains(t, rec.Body.String(), "secret panic value")
			assert.JSONEq(t, `"internal server error"`, jsonField(t, rec, "message"))
			tt.Span("GET /boom").IsError(true).HasEvent("exception")
		})

		t.Run("given an engine "+mode+" with limits when requests exceed them then 413, 503 and 404 answer", func(t *testing.T) {
			_, h := setupEngineTest(t, mode, server.WithRequestTimeout(100*time.Millisecond), server.WithMaxBodyBytes(16))
			start := time.Now()

			big := serve(h, httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(`{"email":"a@b.co","amount":1000000}`)))
			slow := serve(h, httptest.NewRequest(http.MethodGet, "/slow", nil))
			missing := serve(h, httptest.NewRequest(http.MethodGet, "/nope", nil))

			assert.Equal(t, http.StatusRequestEntityTooLarge, big.Code)
			assert.Equal(t, http.StatusServiceUnavailable, slow.Code)
			assert.Equal(t, "{\"message\":\"request timed out\",\"data\":{},\"errors\":[]}\n", slow.Body.String())
			assert.Less(t, time.Since(start), time.Second)
			assert.Equal(t, http.StatusNotFound, missing.Code)
		})

		t.Run("given an engine "+mode+" with an error writer when a handler times out then the writer answers once", func(t *testing.T) {
			calls := 0
			tt, h := setupEngineTest(t, mode, server.WithRequestTimeout(100*time.Millisecond), server.WithErrorWriter(
				func(w http.ResponseWriter, r *http.Request, status int, reason string) {
					calls++
					assert.ErrorIs(t, r.Context().Err(), context.DeadlineExceeded)
					assert.NotEmpty(t, titen.RequestID(r.Context()))
					assert.Equal(t, http.StatusServiceUnavailable, status)
					assert.Equal(t, server.ReasonTimeout, reason)
					w.WriteHeader(status)
					_, err := w.Write([]byte(reason))
					assert.NoError(t, err)
				},
			))

			rec := serve(h, httptest.NewRequest(http.MethodGet, "/slow", nil))

			assert.Equal(t, 1, calls)
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Equal(t, server.ReasonTimeout, rec.Body.String())
			tt.Metric("titen.http.server.rejected").Where("titen.reason", server.ReasonTimeout).HasCount(1)
		})

		t.Run("given an engine "+mode+" when bodies are bound then both tags apply and unknown fields fail", func(t *testing.T) {
			_, h := setupEngineTest(t, mode)

			valid := serve(h, jsonPost("/orders", `{"email":"a@b.co","amount":5}`))
			invalid := serve(h, jsonPost("/orders", `{"email":"not-an-email","amount":0}`))
			unknown := serve(h, jsonPost("/orders", `{"email":"a@b.co","amount":5,"is_admin":true}`))

			assert.Equal(t, http.StatusCreated, valid.Code)
			assert.Equal(t, http.StatusUnprocessableEntity, invalid.Code)
			assert.JSONEq(t, `{"fields":["amount:gt","email:email"]}`, invalid.Body.String())
			assert.Equal(t, http.StatusBadRequest, unknown.Code)
			assert.Contains(t, unknown.Body.String(), "unknown field")
		})

		t.Run("given an engine "+mode+" without trusted proxies when X-Forwarded-For is spoofed then gin sees the peer", func(t *testing.T) {
			_, h := setupEngineTest(t, mode)

			rec := serve(h, spoofedRequest())

			assert.Equal(t, "10.0.0.9", rec.Header().Get("X-Client-Ip-Seen"))
		})

		t.Run("given an engine "+mode+" behind a trusted proxy when X-Forwarded-For is sent then gin sees the client", func(t *testing.T) {
			_, h := setupEngineTest(t, mode, server.WithTrustedProxies("10.0.0.0/8"))

			rec := serve(h, spoofedRequest())

			assert.Equal(t, "6.6.6.6", rec.Header().Get("X-Client-Ip-Seen"))
		})

		t.Run("given an engine "+mode+" with body logging when a login is served then secrets are redacted", func(t *testing.T) {
			tt, h := setupEngineTest(t, mode, server.WithBodyLogging(server.BodyLogConfig{}))

			rec := serve(h, jsonPost("/login", `{"email":"a@b.co","password":"hunter2"}`))

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), "tok-123")
			line := tt.Logs().Line("request")
			assert.Equal(t, map[string]any{"email": "a@b.co", "password": "[REDACTED]"}, line["request_body"])
			assert.Equal(t, map[string]any{"email": "a@b.co", "token": "[REDACTED]"}, line["response_body"])
			tt.Logs().Lacks("hunter2").Lacks("tok-123")
		})

		t.Run("given an engine "+mode+" with a rate limit when the burst is spent then answers 429", func(t *testing.T) {
			_, h := setupEngineTest(t, mode, server.WithRateLimit(1, 1))

			first := serve(h, httptest.NewRequest(http.MethodGet, "/orders/1", nil))
			second := serve(h, httptest.NewRequest(http.MethodGet, "/orders/1", nil))

			assert.Equal(t, http.StatusOK, first.Code)
			assert.Equal(t, http.StatusTooManyRequests, second.Code)
			assert.Equal(t, "1", second.Header().Get("Retry-After"))
		})

		t.Run("given an engine "+mode+" with a failing limiter and fail closed when a request arrives then answers 503", func(t *testing.T) {
			limiter := ratelimitmock.NewLimiter(t)
			limiter.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, assert.AnError)
			_, h := setupEngineTest(t, mode, server.WithRateLimiter(limiter), server.WithRateLimitFailClosed())

			rec := serve(h, httptest.NewRequest(http.MethodGet, "/orders/1", nil))

			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		})

		t.Run("given an engine "+mode+" with body logging when a stream is served then flushes pass and the start is logged", func(t *testing.T) {
			tt, h := setupEngineTest(t, mode, server.WithBodyLogging(server.BodyLogConfig{MaxBytes: 8}))

			rec := serve(h, httptest.NewRequest(http.MethodGet, "/stream", nil))

			assert.True(t, rec.Flushed)
			assert.Equal(t, "data: tick\n\ndata: tick\n\n", rec.Body.String())
			assert.Equal(t, "data: ti", tt.Logs().Line("request")["response_body"])
		})
	}

	t.Run("given no options when New is called then the engine falls back to contexts and trusts titen's client IP", func(t *testing.T) {
		r := titengin.New()

		assert.True(t, r.ContextWithFallback)
		assert.Equal(t, server.ClientIPHeader, r.TrustedPlatform)
		assert.Equal(t, gin.ReleaseMode, gin.Mode())
	})

	t.Run("given a huma API on the engine when an operation is called then it gets the same telemetry and validation", func(t *testing.T) {
		tt, _ := setupEngineTest(t, "standalone")
		r := titengin.New()
		registerGreet(humagin.New(r, huma.DefaultConfig("Orders API", "1.0.0")))
		h := server.New(r, server.WithoutAdmin()).Handler()

		ok := serve(h, httptest.NewRequest(http.MethodGet, "/greet/Sekar", nil))
		tooLong := serve(h, httptest.NewRequest(http.MethodGet, "/greet/"+strings.Repeat("x", 30), nil))

		assert.Equal(t, http.StatusOK, ok.Code)
		assert.Equal(t, "nosniff", ok.Header().Get("X-Content-Type-Options"))
		assert.NotEmpty(t, ok.Header().Get("X-Request-Id"))
		tt.Span("GET /greet/:name").HasAttr("http.route", "/greet/:name")
		tt.Metric("http.server.request.duration").Where("http.route", "/greet/:name").Where("http.response.status_code", 200).HasCount(1)
		line := tt.Logs().Line("request")
		assert.Equal(t, "/greet/:name", line["route"])
		assert.Equal(t, "Sekar", line["greeted"])
		assert.Equal(t, http.StatusUnprocessableEntity, tooLong.Code)
		assert.EqualValues(t, 422, tt.Logs().Lines()[1]["status"])
	})

	t.Run("given an engine served by http/server on a real listener when a request is sent then the full stack answers", func(t *testing.T) {
		setupEngineTest(t, "standalone")
		const addr = "127.0.0.1:18820"
		r := titengin.New()
		routes(r)
		s := server.New(r, server.WithAddr(addr), server.WithAdminAddr("127.0.0.1:18821"), server.WithDrain(time.Millisecond, time.Second))
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		defer func() {
			cancel()
			assert.NoError(t, <-done)
		}()
		assert.Eventually(t, func() bool {
			c, err := net.Dial("tcp", addr)
			if err == nil {
				_ = c.Close()
			}
			return err == nil
		}, 5*time.Second, 20*time.Millisecond)
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+addr+"/orders/9", nil)

		resp, err := http.DefaultClient.Do(req)

		if !assert.NoError(t, err) {
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.JSONEq(t, `{"id":"9"}`, string(body))
		assert.Equal(t, "DENY", resp.Header.Get("X-Frame-Options"))
		assert.Equal(t, "127.0.0.1", resp.Header.Get("X-Client-Ip-Seen"))
	})
}

func TestRegisterValidation(t *testing.T) {
	t.Run("given a custom rule when bound through both tags then both fields fail it", func(t *testing.T) {
		titengin.New()
		type req struct {
			A string `binding:"titen_upper"`
			B string `validate:"titen_upper"`
		}
		gin.SetMode(gin.ReleaseMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"A":"x","B":"y"}`))

		err := titengin.RegisterValidation("titen_upper", func(fl validator.FieldLevel) bool {
			return strings.ToUpper(fl.Field().String()) == fl.Field().String()
		})

		var verrs validator.ValidationErrors
		assert.NoError(t, err)
		assert.ErrorAs(t, c.ShouldBindJSON(&req{}), &verrs)
		assert.Len(t, verrs, 2)
	})
}

func TestDualValidator_ValidateStruct(t *testing.T) {
	type item struct {
		Name string `binding:"required" json:"name"`
		Skip string `json:"-"         validate:"omitempty"`
	}

	type args struct {
		obj any
	}
	tests := []struct {
		name          string
		args          args
		wantErr       assert.ErrorAssertionFunc
		wantSliceErrs int
	}{
		{name: "given nil when validated then there is no error", args: args{obj: nil}, wantErr: assert.NoError},
		{name: "given a nil struct pointer when validated then there is no error", args: args{obj: (*item)(nil)}, wantErr: assert.NoError},
		{name: "given a non-struct value when validated then it is not validated", args: args{obj: 42}, wantErr: assert.NoError},
		{name: "given a slice of valid structs when validated then there is no error", args: args{obj: []item{{Name: "a"}}}, wantErr: assert.NoError},
		{
			name:          "given a pointer to a slice with one invalid element when validated then each element is checked",
			args:          args{obj: &[]item{{Name: "a"}, {}}},
			wantErr:       assert.Error,
			wantSliceErrs: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			titengin.New()

			err := binding.Validator.ValidateStruct(tt.args.obj)

			var sliceErr binding.SliceValidationError
			_ = errors.As(err, &sliceErr)
			tt.wantErr(t, err)
			assert.Len(t, sliceErr, tt.wantSliceErrs)
			assert.NotNil(t, binding.Validator.Engine())
		})
	}
}

// spoofedRequest comes from 10.0.0.9 with a forged X-Forwarded-For and a forged titen client IP header.
func spoofedRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/orders/1", nil)
	req.RemoteAddr = "10.0.0.9:1234"
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	req.Header.Set(server.ClientIPHeader, "7.7.7.7")

	return req
}

func jsonPost(path, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	return req
}

// jsonField returns the raw JSON of one top-level field of the response body.
func jsonField(t *testing.T, rec *httptest.ResponseRecorder, key string) string {
	t.Helper()

	var body map[string]json.RawMessage
	assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))

	return string(body[key])
}
