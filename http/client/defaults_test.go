package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

func TestNewConfig(t *testing.T) {
	t.Parallel()

	defaults := newConfig(nil)

	type args struct {
		opts []Option
	}
	tests := []struct {
		name string
		args args
		want func(t *testing.T, c config)
	}{
		{
			name: "given no options when newConfig called then every default applies",
			want: func(t *testing.T, c config) {
				t.Helper()

				assert.Equal(t, 5*time.Second, c.attemptTimeout)
				assert.Equal(t, 15*time.Second, c.totalTimeout)
				assert.Equal(t, int64(10<<20), c.maxResponseBytes)
				assert.Equal(t, 5*time.Second, c.shutdownTimeout)
				assert.Zero(t, c.rateLimit)
				assert.Nil(t, c.limiter)
				assert.Nil(t, c.rateLimitKey)
				assert.False(t, c.rateLimitFailClosed)
				assert.Nil(t, c.coalesce)
				assert.False(t, c.retryOff)
				assert.False(t, c.breakerOff)
				assert.Nil(t, c.base)
				assert.Empty(t, c.name)
				assert.Equal(t, []int{429, 502, 503, 504}, c.retryStatuses)
				assert.Equal(t, retry.Config{
					MaxAttempts: 3, BaseDelay: 100 * time.Millisecond, MaxDelay: 2 * time.Second, MaxRetryAfter: 10 * time.Second,
					BudgetRatio: 0.2, BudgetMin: 10, BudgetWindow: 10 * time.Second,
				}, c.retry)
				assert.Equal(t, breaker.Config{
					FailureRatio: 0.5, MinRequests: 20, Window: 10 * time.Second, OpenTimeout: 30 * time.Second, HalfOpenRequests: 3,
				}, c.breaker)
			},
		},
		{
			name: "given zero values in every option when newConfig called then the defaults stay",
			args: args{opts: []Option{
				WithTimeout(0, 0), WithMaxResponseBytes(0), WithShutdownTimeout(0), WithRetry(retry.Config{}),
				WithBreaker(breaker.Config{}), WithRetryStatuses(),
			}},
			want: func(t *testing.T, c config) {
				t.Helper()

				assert.Equal(t, defaults, c)
			},
		},
		{
			name: "given negative limits and off switches when newConfig called then they turn things off",
			args: args{opts: []Option{WithTimeout(-1, -1), WithMaxResponseBytes(-1), WithoutRetry(), WithoutBreaker(), WithRateLimit(5, 0)}},
			want: func(t *testing.T, c config) {
				t.Helper()

				assert.Negative(t, c.attemptTimeout)
				assert.Negative(t, c.totalTimeout)
				assert.Negative(t, c.maxResponseBytes)
				assert.True(t, c.retryOff)
				assert.True(t, c.breakerOff)
				assert.Equal(t, ratelimit.Limit{Rate: 5, Burst: 1}, c.rateLimit)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newConfig(tt.args.opts)

			tt.want(t, c)
		})
	}
}

func TestConfig_RateLimiter(t *testing.T) {
	t.Parallel()

	shared := ratelimit.NewMemory(ratelimit.PerSecond(1, 1))
	isShared := func(t *testing.T, got ratelimit.Limiter) {
		t.Helper()

		assert.Same(t, shared, got)
	}
	isNewMemory := func(t *testing.T, got ratelimit.Limiter) {
		t.Helper()

		assert.IsType(t, &ratelimit.Memory{}, got)
		assert.NotSame(t, shared, got)
	}
	isOff := func(t *testing.T, got ratelimit.Limiter) {
		t.Helper()

		assert.Nil(t, got)
	}

	type args struct {
		opts []Option
	}
	tests := []struct {
		name string
		args args
		want func(t *testing.T, got ratelimit.Limiter)
	}{
		{
			name: "given WithRateLimit then WithRateLimiter when resolved then the shared limiter wins",
			args: args{opts: []Option{WithRateLimit(10, 2), WithRateLimiter(shared)}},
			want: isShared,
		},
		{
			name: "given WithRateLimiter then WithRateLimit when resolved then an in-memory limiter wins",
			args: args{opts: []Option{WithRateLimiter(shared), WithRateLimit(10, 2)}},
			want: isNewMemory,
		},
		{
			name: "given WithRateLimit with zero rps last when resolved then rate limiting is off",
			args: args{opts: []Option{WithRateLimit(10, 2), WithRateLimit(0, 0)}},
			want: isOff,
		},
		{
			name: "given WithRateLimiter with nil last when resolved then rate limiting is off",
			args: args{opts: []Option{WithRateLimiter(shared), WithRateLimiter(nil)}},
			want: isOff,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newConfig(tt.args.opts)

			got := c.rateLimiter()

			tt.want(t, got)
		})
	}
}

func TestBaseTransport(t *testing.T) {
	t.Parallel()

	t.Run("given no options when BaseTransport called then dial, TLS and pool limits are set", func(t *testing.T) {
		t.Parallel()

		tr := BaseTransport()

		assert.Equal(t, 5*time.Second, tr.TLSHandshakeTimeout)
		assert.Equal(t, 10*time.Second, tr.ResponseHeaderTimeout)
		assert.Equal(t, 32, tr.MaxIdleConnsPerHost)
		assert.Equal(t, 512, tr.MaxIdleConns)
		assert.Equal(t, 90*time.Second, tr.IdleConnTimeout)
		assert.True(t, tr.ForceAttemptHTTP2)
		assert.Equal(t, uint16(tls.VersionTLS12), tr.TLSClientConfig.MinVersion)
		assert.NotNil(t, tr.Proxy)
		assert.NotNil(t, tr.DialContext)
		assert.Equal(t, 5*time.Second, DefaultDialTimeout)
	})

	t.Run("given no transport option when Transport called then it wraps BaseTransport and keys limits by host", func(t *testing.T) {
		t.Parallel()

		rt, _ := Transport().(*transport)

		base, _ := rt.base.(*http.Transport)
		req, err := http.NewRequest(http.MethodGet, "https://api.example.com:8443/v1/orders?id=1", nil)
		assert.NoError(t, err)
		assert.Equal(t, 32, base.MaxIdleConnsPerHost)
		assert.Nil(t, rt.limiter)
		assert.NotNil(t, rt.hosts)
		assert.Equal(t, "api.example.com:8443", rt.limitKey(req))
	})
}

func TestHostRegistry_Get(t *testing.T) {
	t.Parallel()

	u, _ := url.Parse("https://example.com:8443/v1")

	t.Run("given the defaults when a host is looked up then it gets one closed breaker named after the host", func(t *testing.T) {
		t.Parallel()

		r := newHostRegistry(newConfig(nil))

		h := r.get(u)

		assert.Equal(t, "example.com", h.name)
		assert.Equal(t, "example.com", h.breaker.Name())
		assert.Equal(t, breaker.Closed, h.breaker.State())
		assert.Same(t, h, r.get(u))
	})

	t.Run("given WithoutBreaker when a host is looked up then it has no breaker", func(t *testing.T) {
		t.Parallel()

		h := newHostRegistry(newConfig([]Option{WithoutBreaker()})).get(u)

		assert.Nil(t, h.breaker)
	})

	t.Run("given the default budget when 50 requests each want two retries then 20 retries are allowed", func(t *testing.T) {
		t.Parallel()

		b := newHostRegistry(newConfig(nil)).get(u).budget
		allowed := 0

		for range 50 {
			b.Request()
			for range 2 {
				if b.AllowRetry() {
					allowed++
				}
			}
		}

		assert.Equal(t, 20, allowed)
	})
}

func TestBreakerOutcome(t *testing.T) {
	t.Parallel()

	type args struct {
		callerDone bool
		resp       *http.Response
		err        error
	}
	tests := []struct {
		name    string
		args    args
		wantErr assert.ErrorAssertionFunc
	}{
		{name: "given a 4xx when counted then it is a success", args: args{resp: &http.Response{StatusCode: http.StatusNotFound}}, wantErr: assert.NoError},
		{name: "given a 5xx when counted then it is a failure", args: args{resp: &http.Response{StatusCode: http.StatusBadGateway}}, wantErr: wantErrIs(errServerStatus)},
		{name: "given a caller that gave up when counted then it is excluded", args: args{callerDone: true, err: context.Canceled}, wantErr: wantErrIs(breaker.ErrExcluded)},
		{name: "given a transport error when counted then it is a failure", args: args{err: io.ErrUnexpectedEOF}, wantErr: wantErrIs(io.ErrUnexpectedEOF)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := breakerOutcome(tt.args.callerDone, tt.args.resp, tt.args.err)

			tt.wantErr(t, err)
			assert.Same(t, breaker.ErrOpen, ErrCircuitOpen)
		})
	}
}

func TestRetryDelay(t *testing.T) {
	t.Parallel()

	rc := newConfig(nil).retry
	header := func(v string) http.Header { return http.Header{"Retry-After": []string{v}} }

	type args struct {
		attempt int
		header  http.Header
	}
	tests := []struct {
		name    string
		args    args
		wantMin time.Duration
		wantMax time.Duration
	}{
		{name: "given Retry-After 3 when delayed then it waits 3s", args: args{header: header("3")}, wantMin: 3 * time.Second, wantMax: 3 * time.Second},
		{name: "given Retry-After 30 when delayed then it is capped at 10s", args: args{header: header("30")}, wantMin: 10 * time.Second, wantMax: 10 * time.Second},
		{
			name:    "given a Retry-After date a minute away when delayed then it is capped at 10s",
			args:    args{header: header(time.Now().Add(time.Minute).UTC().Format(http.TimeFormat))},
			wantMin: 10 * time.Second, wantMax: 10 * time.Second,
		},
		{name: "given an unparsable Retry-After when delayed then the backoff applies", args: args{header: header("garbage")}, wantMax: 100 * time.Millisecond},
		{name: "given a huge attempt number when delayed then it stays at 2s", args: args{attempt: 100}, wantMax: 2 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := retryDelay(&rc, tt.args.attempt, tt.args.header)

			assert.GreaterOrEqual(t, got, tt.wantMin)
			assert.LessOrEqual(t, got, tt.wantMax)
		})
	}

	t.Run("given no Retry-After when delayed many times then full jitter spans up to each attempt's ceiling", func(t *testing.T) {
		t.Parallel()

		ceilings := []time.Duration{
			100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond,
			800 * time.Millisecond, 1600 * time.Millisecond, 2 * time.Second, 2 * time.Second,
		}

		for attempt, ceiling := range ceilings {
			var lo, hi time.Duration = ceiling, 0
			for range 2000 {
				d := retryDelay(&rc, attempt, nil)
				lo, hi = min(lo, d), max(hi, d)
			}
			assert.GreaterOrEqual(t, lo, time.Duration(0))
			assert.LessOrEqual(t, hi, ceiling)
			assert.Greater(t, hi, ceiling/2)
		}
	})
}

func TestRetryAfter(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)

	type args struct {
		value string
	}
	tests := []struct {
		name   string
		args   args
		want   time.Duration
		wantOK bool
	}{
		{name: "given an empty value when parsed then it is not ok", args: args{value: ""}},
		{name: "given 0 when parsed then it is zero", args: args{value: "0"}, wantOK: true},
		{name: "given 5 when parsed then it is 5s", args: args{value: "5"}, want: 5 * time.Second, wantOK: true},
		{name: "given a negative value when parsed then it is not ok", args: args{value: "-1"}},
		{name: "given a huge value when parsed then it is capped at an hour", args: args{value: "99999999"}, want: time.Hour, wantOK: true},
		{name: "given a future date when parsed then it is the time until it", args: args{value: now.Add(7 * time.Second).Format(http.TimeFormat)}, want: 7 * time.Second, wantOK: true},
		{name: "given a past date when parsed then it is zero", args: args{value: now.Add(-time.Minute).Format(http.TimeFormat)}, wantOK: true},
		{name: "given text when parsed then it is not ok", args: args{value: "soon"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := retryAfter(tt.args.value, now)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestReplayable(t *testing.T) {
	t.Parallel()

	noPrepare := func(*http.Request) {}

	type args struct {
		method  string
		body    io.Reader
		prepare func(*http.Request)
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given a GET when checked then it is replayable", args: args{method: "GET", prepare: noPrepare}, want: true},
		{name: "given a HEAD when checked then it is replayable", args: args{method: "HEAD", prepare: noPrepare}, want: true},
		{name: "given an OPTIONS when checked then it is replayable", args: args{method: "OPTIONS", prepare: noPrepare}, want: true},
		{name: "given a TRACE when checked then it is replayable", args: args{method: "TRACE", prepare: noPrepare}, want: true},
		{name: "given a PUT without a body when checked then it is replayable", args: args{method: "PUT", prepare: noPrepare}, want: true},
		{name: "given a DELETE when checked then it is replayable", args: args{method: "DELETE", prepare: noPrepare}, want: true},
		{name: "given a POST when checked then it is not replayable", args: args{method: "POST", prepare: noPrepare}},
		{name: "given a PATCH when checked then it is not replayable", args: args{method: "PATCH", prepare: noPrepare}},
		{name: "given a CONNECT when checked then it is not replayable", args: args{method: "CONNECT", prepare: noPrepare}},
		{
			name: "given a POST with an Idempotency-Key when checked then it is replayable",
			args: args{method: "POST", body: strings.NewReader("x"), prepare: func(r *http.Request) { r.Header.Set(IdempotencyKeyHeader, "k1") }},
			want: true,
		},
		{name: "given a PUT with GetBody when checked then it is replayable", args: args{method: "PUT", body: strings.NewReader("x"), prepare: noPrepare}, want: true},
		{
			name: "given a PUT body without GetBody when checked then it is not replayable",
			args: args{method: "PUT", prepare: func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader("x")) }},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, err := http.NewRequest(tt.args.method, "http://x/", tt.args.body)
			assert.NoError(t, err)
			tt.args.prepare(r)

			got := replayable(r)

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRedactURL(t *testing.T) {
	t.Parallel()

	type args struct {
		rawURL string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a URL without a query when redacted then it is unchanged", args: args{"https://api.example.com/v1/orders"}, want: "https://api.example.com/v1/orders"},
		{name: "given harmless query keys when redacted then they are kept", args: args{"https://api.example.com/v1?page=2&limit=10"}, want: "https://api.example.com/v1?page=2&limit=10"},
		{
			name: "given secret query keys when redacted then their values are replaced",
			args: args{"https://x/cb?access_token=t1&api_key=k1&client_secret=s1&password=p1&X-Amz-Signature=g1&sig=g2&Authorization=a1&code=c1&page=2"},
			want: "https://x/cb?access_token=REDACTED&api_key=REDACTED&client_secret=REDACTED&password=REDACTED&X-Amz-Signature=REDACTED&sig=REDACTED&Authorization=REDACTED&code=REDACTED&page=2",
		},
		{name: "given user info and a fragment when redacted then both are dropped", args: args{"https://user:pw@x/p?q=1#frag"}, want: "https://x/p?q=1"},
		{name: "given an escaped secret key when redacted then its value is replaced", args: args{"https://x/p?%74oken=t1"}, want: "https://x/p?%74oken=REDACTED"},
		{name: "given a secret key without a value when redacted then it is kept", args: args{"https://x/p?token"}, want: "https://x/p?token"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			u, err := url.Parse(tt.args.rawURL)
			assert.NoError(t, err)

			got := RedactURL(u)

			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("given no URL when redacted then the result is empty", func(t *testing.T) {
		t.Parallel()

		got := RedactURL(nil)

		assert.Empty(t, got)
	})
}

func TestMethodAttr(t *testing.T) {
	t.Parallel()

	type args struct {
		method string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given GET when bounded then it stays GET", args: args{"GET"}, want: "GET"},
		{name: "given no method when bounded then it is GET", args: args{""}, want: "GET"},
		{name: "given a custom method when bounded then it is _OTHER", args: args{"PURGE"}, want: "_OTHER"},
		{name: "given a lowercase method when bounded then it is _OTHER", args: args{"get"}, want: "_OTHER"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := methodAttr(tt.args.method)

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRetryReason(t *testing.T) {
	t.Parallel()

	statuses := newConfig(nil).retryStatuses

	type args struct {
		cancelled bool
		resp      *http.Response
		err       error
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given an unexpected EOF when classified then it is a connection error", args: args{err: io.ErrUnexpectedEOF}, want: "connection_error"},
		{name: "given a deadline when classified then it is a timeout", args: args{err: context.DeadlineExceeded}, want: "timeout"},
		{name: "given an unknown certificate authority when classified then it is not retried", args: args{err: &url.Error{Op: "Get", Err: x509.UnknownAuthorityError{}}}},
		{name: "given a failed certificate verification when classified then it is not retried", args: args{err: &tls.CertificateVerificationError{Err: errors.New("bad")}}},
		{name: "given a cancelled request when classified then it is not retried", args: args{err: context.Canceled}},
		{name: "given a finished call context when classified then it is not retried", args: args{cancelled: true, err: io.ErrUnexpectedEOF}},
		{name: "given a 503 when classified then the status is the reason", args: args{resp: &http.Response{StatusCode: http.StatusServiceUnavailable}}, want: "503"},
		{name: "given a 500 when classified then it is not retried", args: args{resp: &http.Response{StatusCode: http.StatusInternalServerError}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.args.cancelled {
				cancel()
			}

			got := retryReason(ctx, statuses, tt.args.resp, tt.args.err)

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNewCoalescer(t *testing.T) {
	t.Parallel()

	type args struct {
		maxResponse int64
	}
	tests := []struct {
		name        string
		args        args
		wantMaxBody int64
	}{
		{name: "given the default response limit when built then it buffers 1 MiB", args: args{DefaultMaxResponseBytes}, wantMaxBody: 1 << 20},
		{name: "given a smaller response limit when built then it never buffers more", args: args{4096}, wantMaxBody: 4096},
		{name: "given unlimited responses when built then it keeps the 1 MiB default", args: args{-1}, wantMaxBody: 1 << 20},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			co := newCoalescer(CoalesceConfig{}, tt.args.maxResponse)

			assert.Equal(t, tt.wantMaxBody, co.maxBody)
			assert.Equal(t, []string{"Authorization", "Cookie", "Accept", "Accept-Encoding", "Range", "If-None-Match", "If-Modified-Since"}, co.headers)
		})
	}
}

func TestCoalescer_Key(t *testing.T) {
	t.Parallel()

	co := newCoalescer(CoalesceConfig{Headers: []string{"x-tenant"}}, DefaultMaxResponseBytes)
	key := func(method, rawURL string, header ...string) [32]byte {
		r, _ := http.NewRequest(method, rawURL, nil)
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}

		return co.key(r)
	}
	base := key("GET", "http://x/a?b=1", "Authorization", "t1", "X-Tenant", "acme", "User-Agent", "u1")

	type args struct {
		method string
		rawURL string
		header []string
	}
	tests := []struct {
		name     string
		args     args
		wantSame bool
	}{
		{
			name:     "given a different header outside the key when keyed then the key is the same",
			args:     args{"GET", "http://x/a?b=1", []string{"Authorization", "t1", "X-Tenant", "acme", "User-Agent", "u2"}},
			wantSame: true,
		},
		{name: "given another method when keyed then the key differs", args: args{"HEAD", "http://x/a?b=1", []string{"Authorization", "t1", "X-Tenant", "acme"}}},
		{name: "given another query when keyed then the key differs", args: args{"GET", "http://x/a?b=2", []string{"Authorization", "t1", "X-Tenant", "acme"}}},
		{name: "given other credentials when keyed then the key differs", args: args{"GET", "http://x/a?b=1", []string{"Authorization", "t2", "X-Tenant", "acme"}}},
		{name: "given another configured header value when keyed then the key differs", args: args{"GET", "http://x/a?b=1", []string{"Authorization", "t1", "X-Tenant", "globex"}}},
		{name: "given a Range header when keyed then the key differs", args: args{"GET", "http://x/a?b=1", []string{"Authorization", "t1", "X-Tenant", "acme", "Range", "bytes=0-1"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := key(tt.args.method, tt.args.rawURL, tt.args.header...)

			assert.Equal(t, tt.wantSame, got == base)
		})
	}
}

// wantErrIs checks that the error is target.
func wantErrIs(target error) assert.ErrorAssertionFunc {
	return func(t assert.TestingT, err error, _ ...any) bool {
		return assert.ErrorIs(t, err, target)
	}
}
