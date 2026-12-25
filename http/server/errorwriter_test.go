// No t.Parallel: titentest swaps the global telemetry providers and logger.
package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/http/server/internal/mocks/ratelimitmock"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestStack_ErrorWriter(t *testing.T) {
	type args struct {
		handler http.HandlerFunc
		options func(*testing.T) []server.Option
	}
	type want struct {
		reason    string
		message   string
		header    string
		value     string
		status    int
		outer     bool
		saturated bool
	}
	tests := []struct {
		name string
		args args
		want want
	}{
		{
			name: "given an oversized body when served then the writer sees the body limit",
			args: args{options: func(*testing.T) []server.Option {
				return []server.Option{server.WithMaxBodyBytes(1)}
			}},
			want: want{reason: server.ReasonBodyTooLarge, message: "request body too large", status: 413, header: "Connection", value: "close"},
		},
		{
			name: "given an expired deadline when the handler returns then the writer sees the timeout",
			args: args{handler: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, options: func(*testing.T) []server.Option {
				return []server.Option{server.WithRequestTimeout(time.Millisecond)}
			}},
			want: want{reason: server.ReasonTimeout, message: "request timed out", status: 503},
		},
		{
			name: "given a full server when another request arrives then the writer sees the overload",
			args: args{options: func(*testing.T) []server.Option {
				return []server.Option{server.WithMaxInFlight(1)}
			}},
			want: want{reason: server.ReasonOverloaded, message: "server overloaded", status: 503, header: "Retry-After", value: "1", saturated: true},
		},
		{
			name: "given a denied request when served then the writer sees the rate limit",
			args: args{options: func(t *testing.T) []server.Option {
				t.Helper()

				limiter := ratelimitmock.NewLimiter(t)
				limiter.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{RetryAfter: time.Second}, nil).Once()

				return []server.Option{server.WithRateLimiter(limiter)}
			}},
			want: want{reason: server.ReasonRateLimit, message: "rate limit exceeded", status: 429, header: "Retry-After", value: "1"},
		},
		{
			name: "given a failed closed limiter when served then the writer sees the outage",
			args: args{options: func(t *testing.T) []server.Option {
				t.Helper()

				limiter := ratelimitmock.NewLimiter(t)
				limiter.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, assert.AnError).Once()

				return []server.Option{server.WithRateLimiter(limiter), server.WithRateLimitFailClosed()}
			}},
			want: want{reason: server.ReasonRateLimitUnavailable, message: "rate limiter unavailable", status: 503, header: "Retry-After", value: "1"},
		},
		{
			name: "given a handler panic when recovered then the writer sees the panic",
			args: args{handler: func(http.ResponseWriter, *http.Request) { panic("handler") }},
			want: want{reason: server.ReasonPanic, message: "internal server error", status: 500},
		},
		{
			name: "given an early panic when recovered then the writer sees the panic without request telemetry",
			args: args{options: func(*testing.T) []server.Option {
				return []server.Option{server.WithRequestIDGenerator(func() string { panic("request ID") })}
			}},
			want: want{reason: server.ReasonPanic, message: "internal server error", status: 500, outer: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			for _, custom := range []bool{false, true} {
				var opts []server.Option
				if tt.args.options != nil {
					opts = tt.args.options(t)
				}

				calls := 0
				if custom {
					opts = append(opts, server.WithErrorWriter(func(w http.ResponseWriter, r *http.Request, status int, reason string) {
						calls++
						assert.Equal(t, tt.want.reason, reason)
						assert.Equal(t, tt.want.status, status)
						if tt.want.header != "" {
							assert.Equal(t, tt.want.value, w.Header().Get(tt.want.header))
						}
						assert.Equal(t, !tt.want.outer, trace.SpanContextFromContext(r.Context()).IsValid())
						assert.Equal(t, tt.want.outer, titen.RequestID(r.Context()) == "")
						w.WriteHeader(status)
						_, err := w.Write([]byte(reason))
						assert.NoError(t, err)
					}))
				}

				h := setupErrorWriterTest(tt.args.handler, tt.want.saturated, opts...)
				rec := serve(t, h, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("abc")))
				assert.Equal(t, tt.want.status, rec.Code)
				if tt.want.header != "" {
					assert.Equal(t, tt.want.value, rec.Header().Get(tt.want.header))
				}
				if custom {
					assert.Equal(t, 1, calls)
					assert.Equal(t, tt.want.reason, rec.Body.String())
				} else {
					body := fmt.Sprintf("{\"message\":%q,\"data\":{},\"errors\":[]}\n", tt.want.message)
					assert.Equal(t, body, rec.Body.String())
				}
			}
			if tt.want.reason != server.ReasonPanic {
				tel.Metric("titen.http.server.rejected").Where("titen.reason", tt.want.reason).HasCount(2)
			}
		})
	}
}

func setupErrorWriterTest(handler http.HandlerFunc, saturated bool, opts ...server.Option) http.Handler {
	if saturated {
		var h http.Handler
		h = newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, r)
		}), opts...)

		return h
	}
	if handler == nil {
		handler = ok
	}

	return newHandler(handler, opts...)
}

func TestStack_ErrorWriterFallback(t *testing.T) {
	t.Parallel()

	for _, action := range []string{"return before committing", "panic before committing", "panic after committing"} {
		t.Run("given a custom writer when it can "+action+" then only one response is sent", func(t *testing.T) {
			t.Parallel()

			h := newHandler(http.HandlerFunc(ok), server.WithMaxBodyBytes(1), server.WithErrorWriter(
				func(w http.ResponseWriter, _ *http.Request, status int, _ string) {
					switch action {
					case "return before committing":
						return
					case "panic after committing":
						w.WriteHeader(status)
						_, err := w.Write([]byte("custom"))
						assert.NoError(t, err)
					default:
						w.Header().Set("Content-Length", "1")
					}
					panic("writer")
				},
			))

			rec := serve(t, h, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("abc")))
			assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
			assert.Equal(t, "close", rec.Header().Get("Connection"))
			assert.Empty(t, rec.Header().Get("Content-Length"))
			if action == "panic after committing" {
				assert.Equal(t, "custom", rec.Body.String())
			} else {
				assert.JSONEq(t, `{"message":"request body too large","data":{},"errors":[]}`, rec.Body.String())
			}
		})
	}
}
