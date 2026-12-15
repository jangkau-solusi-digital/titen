// Groups that use titentest don't run in parallel: it swaps the global telemetry providers and logger.
package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/http/client/internal/mocks/ratelimitmock"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

var errStoreDown = errors.New("store down")

// denyThenAllow expects denials refusals with retryAfter for key, then one allowed call.
func denyThenAllow(l *ratelimitmock.Limiter, key any, denials int, retryAfter time.Duration) {
	if denials > 0 {
		l.EXPECT().Allow(mock.Anything, key).Return(ratelimit.Result{RetryAfter: retryAfter}, nil).Times(denials)
	}
	l.EXPECT().Allow(mock.Anything, key).Return(ratelimit.Result{Allowed: true, Remaining: -1}, nil).Once()
}

// doCtx sends a GET with ctx, closes any response and returns the error.
func doCtx(t *testing.T, ctx context.Context, c *http.Client, rawURL string) error {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	assert.NoError(t, err)

	resp, err := c.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}

	return err
}

func TestWithRateLimit(t *testing.T) {
	t.Run("given 20 rps with a burst of 1 when five requests are sent then they wait their turn", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		c := client.New(client.WithRateLimit(20, 1))
		start := time.Now()
		for range 5 {
			get(t, c, s.URL)
		}
		assert.GreaterOrEqual(t, time.Since(start), 190*time.Millisecond, "4 waits of 50ms at 20 rps")
		m := tt.Metric("titen.http.client.ratelimit.wait").Where("outcome", "ok")
		m.HasCount(5)
		assert.Greater(t, m.Points()[0].Value, 0.15, "summed wait in seconds")
	})

	t.Run("given an empty bucket when the caller's deadline is near then it fails with ErrRateLimited instead of waiting", func(t *testing.T) {
		s := statusServer(t, http.StatusOK)
		c := client.New(client.WithRateLimit(0.5, 1))
		get(t, c, s.URL)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
		assert.NoError(t, err)
		start := time.Now()
		resp, err := c.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, client.ErrRateLimited)
		assert.Less(t, time.Since(start), 500*time.Millisecond, "does not wait past the context")
		assert.Equal(t, int64(1), s.hits.Load())
	})

	t.Run("given no rate limit option when 100 requests are sent then none waits", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		c := client.New()
		start := time.Now()
		for range 100 {
			get(t, c, s.URL)
		}
		assert.Less(t, time.Since(start), 2*time.Second)
		assert.Empty(t, tt.Metric("titen.http.client.ratelimit.wait").Points())
	})
}

func TestWithRateLimiter(t *testing.T) {
	t.Run("given a limiter refusing twice when a request is sent then it waits RetryAfter each time, then sends", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		u, err := url.Parse(s.URL)
		assert.NoError(t, err)
		l := ratelimitmock.NewLimiter(t)
		denyThenAllow(l, u.Host, 2, 30*time.Millisecond)
		c := client.New(client.WithRateLimiter(l))

		start := time.Now()
		assert.Equal(t, http.StatusOK, get(t, c, s.URL+"/orders?id=1"))

		assert.GreaterOrEqual(t, time.Since(start), 60*time.Millisecond)
		assert.Equal(t, int64(1), s.hits.Load())
		tt.Metric("titen.http.client.ratelimit.wait").Where("outcome", "ok").HasCount(1)
	})

	t.Run("given a slot past the deadline when a request is sent then it fails at once without sending", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		l := ratelimitmock.NewLimiter(t)
		l.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{RetryAfter: 10 * time.Second}, nil).Once()
		c := client.New(client.WithRateLimiter(l), client.WithTimeout(0, time.Second))

		start := time.Now()
		err := doCtx(t, context.Background(), c, s.URL)

		assert.ErrorIs(t, err, client.ErrRateLimited)
		assert.Less(t, time.Since(start), 200*time.Millisecond, "does not sleep just to fail")
		assert.Zero(t, s.hits.Load(), "not sent")
		tt.Metric("titen.http.client.ratelimit.wait").Where("outcome", "error").HasCount(1)
	})

	t.Run("given a caller cancelling while it waits when the limiter refuses then ErrRateLimited wraps Canceled", func(t *testing.T) {
		s := statusServer(t, http.StatusOK)
		l := ratelimitmock.NewLimiter(t)
		l.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{RetryAfter: 500 * time.Millisecond}, nil)
		c := client.New(client.WithRateLimiter(l))
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(50*time.Millisecond, cancel)

		err := doCtx(t, ctx, c, s.URL)

		assert.ErrorIs(t, err, client.ErrRateLimited)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, s.hits.Load())
	})

	t.Run("given a failing limiter when requests are sent then they go through and the error is logged once", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		l := ratelimitmock.NewLimiter(t)
		l.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, assert.AnError).Times(3)
		c := client.New(client.WithRateLimiter(l))

		for range 3 {
			assert.Equal(t, http.StatusOK, get(t, c, s.URL))
		}

		assert.Equal(t, int64(3), s.hits.Load(), "a broken limiter doesn't block traffic")
		tt.Metric("titen.http.client.ratelimit.errors").Where("outcome", "fail_open").HasCount(3)
		var warns int
		for _, l := range tt.Logs().Lines() {
			if l["message"] == "http client rate limiter failed" {
				warns++
				assert.Equal(t, "warn", l["level"])
			}
		}
		assert.Equal(t, 1, warns, "limiter-error logs are throttled to one per second")
	})

	t.Run("given a limiter failing because the caller gave up when asked then the request is not sent", func(t *testing.T) {
		s := statusServer(t, http.StatusOK)
		ctx, cancel := context.WithCancel(context.Background())
		l := ratelimitmock.NewLimiter(t)
		l.EXPECT().Allow(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string) (ratelimit.Result, error) {
			cancel()

			return ratelimit.Result{}, context.Canceled
		}).Once()
		c := client.New(client.WithRateLimiter(l))

		err := doCtx(t, ctx, c, s.URL)

		assert.ErrorIs(t, err, client.ErrRateLimited)
		assert.Zero(t, s.hits.Load(), "fail open never sends a request whose caller is gone")
	})

	t.Run("given one limiter shared by two clients when both send then they share the burst", func(t *testing.T) {
		s := statusServer(t, http.StatusOK)
		shared := ratelimit.NewMemory(ratelimit.PerSecond(0.1, 2))
		podA := client.New(client.WithRateLimiter(shared), client.WithTimeout(0, 200*time.Millisecond))
		podB := client.New(client.WithRateLimiter(shared), client.WithTimeout(0, 200*time.Millisecond))

		get(t, podA, s.URL)
		get(t, podB, s.URL)
		err := doCtx(t, context.Background(), podA, s.URL)

		assert.ErrorIs(t, err, client.ErrRateLimited, "the burst of 2 is shared by both clients")
		assert.Equal(t, int64(2), s.hits.Load())
	})
}

func TestWithRateLimitFailClosed(t *testing.T) {
	t.Run("given a failing limiter and fail closed when a request is sent then it fails without sending", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		l := ratelimitmock.NewLimiter(t)
		l.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, errStoreDown).Once()
		c := client.New(client.WithRateLimiter(l), client.WithRateLimitFailClosed())

		err := doCtx(t, context.Background(), c, s.URL)

		assert.ErrorIs(t, err, client.ErrRateLimited)
		assert.ErrorIs(t, err, errStoreDown)
		assert.Zero(t, s.hits.Load())
		tt.Metric("titen.http.client.ratelimit.errors").Where("outcome", "fail_closed").HasCount(1)
	})
}

func TestWithRateLimitKey(t *testing.T) {
	t.Parallel()

	t.Run("given a tenant key when a request is sent then the limiter is asked for that key", func(t *testing.T) {
		t.Parallel()

		s := statusServer(t, http.StatusOK)
		l := ratelimitmock.NewLimiter(t)
		denyThenAllow(l, "tenant:acme", 0, 0)
		c := client.New(client.WithRateLimiter(l), client.WithRateLimitKey(func(r *http.Request) string {
			return "tenant:" + r.Header.Get("X-Tenant")
		}))

		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, s.URL, nil)
		assert.NoError(t, err)
		req.Header.Set("X-Tenant", "acme")
		resp, err := c.Do(req)
		assert.NoError(t, err)
		assert.NoError(t, resp.Body.Close())
	})
}
