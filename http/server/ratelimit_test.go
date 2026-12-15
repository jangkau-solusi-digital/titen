// No t.Parallel: titentest swaps the global telemetry providers and logger.
package server_test

import (
	"cmp"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/http/server/internal/mocks/ratelimitmock"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func setupRateLimitTest(t *testing.T, opts ...server.Option) (*titentest.T, *ratelimitmock.Limiter, http.Handler) {
	t.Helper()

	tt := titentest.New(t)
	limiter := ratelimitmock.NewLimiter(t)

	return tt, limiter, newHandler(http.HandlerFunc(ok), append([]server.Option{server.WithRateLimiter(limiter)}, opts...)...)
}

func TestStack_RateLimit(t *testing.T) {
	noopMock := func(*ratelimitmock.Limiter) {}
	apiKey := server.WithRateLimitKey(func(r *http.Request) string { return r.Header.Get("X-Api-Key") })

	type args struct {
		opts       []server.Option
		remoteAddr string
		apiKey     string
	}
	tests := []struct {
		name              string
		args              args
		mockFunc          func(l *ratelimitmock.Limiter)
		wantStatus        int
		wantRetryAfter    string
		wantMessage       string
		wantFailMode      string
		wantReason        string
		wantLineError     bool
		wantLimiterErrors float64
		wantRejected      float64
	}{
		{
			name: "given a limiter that refuses when a keyed request arrives then answers 429 with its delay rounded up",
			args: args{opts: []server.Option{apiKey}, apiKey: "tenant-a"},
			mockFunc: func(l *ratelimitmock.Limiter) {
				l.EXPECT().Allow(mock.Anything, "tenant-a").Return(ratelimit.Result{RetryAfter: 2500 * time.Millisecond}, nil).Once()
			},
			wantStatus: http.StatusTooManyRequests, wantRetryAfter: "3", wantMessage: "rate limit exceeded", wantReason: "rate_limit",
			wantRejected: 1,
		},
		{
			name:       "given a key func returning empty when a request arrives then the limiter is not asked",
			args:       args{opts: []server.Option{apiKey}},
			mockFunc:   noopMock,
			wantStatus: http.StatusOK,
		},
		{
			name: "given the default key when a request arrives then the limiter is asked for the client IP",
			args: args{remoteAddr: "203.0.113.7:1234"},
			mockFunc: func(l *ratelimitmock.Limiter) {
				l.EXPECT().Allow(mock.Anything, "203.0.113.7").Return(ratelimit.Result{Allowed: true}, nil).Once()
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "given a failing limiter when a request arrives then it goes through and the error rides on the line",
			mockFunc: func(l *ratelimitmock.Limiter) {
				l.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, assert.AnError).Once()
			},
			wantStatus: http.StatusOK, wantFailMode: "open", wantLineError: true, wantLimiterErrors: 1,
		},
		{
			name: "given a failing limiter and fail closed when a request arrives then answers 503 without the error",
			args: args{opts: []server.Option{server.WithRateLimitFailClosed()}},
			mockFunc: func(l *ratelimitmock.Limiter) {
				l.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, assert.AnError).Once()
			},
			wantStatus: http.StatusServiceUnavailable, wantRetryAfter: "1", wantMessage: "rate limiter unavailable",
			wantFailMode: "closed", wantReason: "rate_limit_unavailable", wantLineError: true, wantLimiterErrors: 1, wantRejected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel, limiter, h := setupRateLimitTest(t, tt.args.opts...)
			tt.mockFunc(limiter)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = cmp.Or(tt.args.remoteAddr, req.RemoteAddr)
			req.Header.Set("X-Api-Key", tt.args.apiKey)

			rec := serve(t, h, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantRetryAfter, rec.Header().Get("Retry-After"))
			assert.NotContains(t, rec.Body.String(), assert.AnError.Error())
			assert.Equal(t, tt.wantMessage, messageOf(rec))
			assert.Equal(t, tt.wantLineError, tel.Logs().Line("request")["rate_limit_error"] != nil)
			assert.Len(t, tel.Logs().Lines(), 1)
			tel.Metric("titen.ratelimit.errors").Where("titen.fail_mode", tt.wantFailMode).HasCount(tt.wantLimiterErrors)
			tel.Metric("titen.http.server.rejected").Where("titen.reason", tt.wantReason).HasCount(tt.wantRejected)
		})
	}
}

func TestWithRateLimit(t *testing.T) {
	t.Run("given a burst of 2 when ten requests spoof X-Forwarded-For then two pass and eight are limited", func(t *testing.T) {
		tt := titentest.New(t)
		h := newHandler(http.HandlerFunc(ok), server.WithRateLimit(1, 2))
		codes := map[int]int{}
		retryAfter := map[string]int{}

		for i := range 10 {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = "198.51.100.1:1000"
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("1.1.1.%d", i))
			rec := serve(t, h, req)
			codes[rec.Code]++
			retryAfter[rec.Header().Get("Retry-After")]++
		}

		assert.Equal(t, map[int]int{http.StatusOK: 2, http.StatusTooManyRequests: 8}, codes)
		assert.Equal(t, map[string]int{"": 2, "1": 8}, retryAfter)
		tt.Metric("titen.http.server.rejected").Where("titen.reason", "rate_limit").HasCount(8)
	})

	t.Run("given one client limited when another client asks then it is served", func(t *testing.T) {
		titentest.New(t)
		h := newHandler(http.HandlerFunc(ok), server.WithRateLimit(1, 1))
		first := httptest.NewRequest(http.MethodGet, "/", nil)
		first.RemoteAddr = "198.51.100.1:1000"
		serve(t, h, first)
		other := httptest.NewRequest(http.MethodGet, "/", nil)
		other.RemoteAddr = "198.51.100.2:1000"

		rec := serve(t, h, other)

		assert.Equal(t, http.StatusOK, rec.Code)
	})
}
