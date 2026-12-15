// Groups that use titentest, titen.Setup or the OTel globals don't run in parallel: they swap process-wide
// providers.
package client_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// server counts hits; h gets the 1-based hit number.
type server struct {
	*httptest.Server
	hits atomic.Int64
}

func newServer(t *testing.T, h func(n int64, w http.ResponseWriter, r *http.Request)) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h(s.hits.Add(1), w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func statusServer(t *testing.T, code int) *server {
	t.Helper()
	return newServer(t, func(_ int64, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
}

// fastRetry keeps the default policy but shrinks the backoff so tests run quickly.
var fastRetry = client.WithRetry(retry.Config{BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond})

func do(t *testing.T, c *http.Client, method, url string, body io.Reader) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, body)
	assert.NoError(t, err)

	return c.Do(req)
}

func get(t *testing.T, c *http.Client, url string) int {
	t.Helper()
	resp, err := do(t, c, http.MethodGet, url, nil)
	if !assert.NoError(t, err) {
		return 0
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	assert.NoError(t, resp.Body.Close())

	return resp.StatusCode
}

func TestDefaultRetryStatuses(t *testing.T) {
	t.Parallel()

	type args struct {
		status int
	}
	tests := []struct {
		name     string
		args     args
		wantHits int64
	}{
		{name: "given a 429 when it comes back then it is retried", args: args{status: 429}, wantHits: 3},
		{name: "given a 502 when it comes back then it is retried", args: args{status: 502}, wantHits: 3},
		{name: "given a 503 when it comes back then it is retried", args: args{status: 503}, wantHits: 3},
		{name: "given a 504 when it comes back then it is retried", args: args{status: 504}, wantHits: 3},
		{name: "given a 500 when it comes back then it is not retried", args: args{status: 500}, wantHits: 1},
		{name: "given a 501 when it comes back then it is not retried", args: args{status: 501}, wantHits: 1},
		{name: "given a 400 when it comes back then it is not retried", args: args{status: 400}, wantHits: 1},
		{name: "given a 404 when it comes back then it is not retried", args: args{status: 404}, wantHits: 1},
		{name: "given a 409 when it comes back then it is not retried", args: args{status: 409}, wantHits: 1},
		{name: "given a 200 when it comes back then it is not retried", args: args{status: 200}, wantHits: 1},
		{name: "given a 201 when it comes back then it is not retried", args: args{status: 201}, wantHits: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := statusServer(t, tt.args.status)
			c := client.New(fastRetry, client.WithoutBreaker())

			got := get(t, c, s.URL)

			assert.Equal(t, tt.args.status, got)
			assert.Equal(t, tt.wantHits, s.hits.Load())
		})
	}
}

func TestWithRetry(t *testing.T) {
	t.Run("given two 503s then a 200 when a GET is sent then it retries and returns the 200", func(t *testing.T) {
		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("busy"))
				return
			}
			_, _ = w.Write([]byte("ok"))
		})
		resp, err := do(t, client.New(fastRetry), http.MethodGet, s.URL, nil)
		assert.NoError(t, err)
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		assert.NoError(t, err)
		assert.Equal(t, "ok", string(b))
		assert.Equal(t, int64(3), s.hits.Load())
	})

	t.Run("given MaxAttempts 5 when every attempt fails then five attempts are made", func(t *testing.T) {
		s := statusServer(t, http.StatusServiceUnavailable)
		c := client.New(client.WithRetry(retry.Config{MaxAttempts: 5, BaseDelay: time.Millisecond}), client.WithoutBreaker())
		get(t, c, s.URL)
		assert.Equal(t, int64(5), s.hits.Load())
	})

	t.Run("given a server resetting connections when a GET is sent then three attempts are made", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		assert.NoError(t, err)
		t.Cleanup(func() { _ = ln.Close() })
		var accepts atomic.Int64
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				accepts.Add(1)
				_ = conn.Close()
			}
		}()
		resp, err := do(t, client.New(fastRetry, client.WithoutBreaker()), http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.Error(t, err)
		assert.Equal(t, int64(3), accepts.Load())
	})

	t.Run("given Retry-After in seconds when a 429 comes back then the wait follows it", func(t *testing.T) {
		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
			}
		})
		start := time.Now()
		assert.Equal(t, http.StatusOK, get(t, client.New(), s.URL))
		assert.GreaterOrEqual(t, time.Since(start), time.Second, "Retry-After replaces the 100ms backoff")
		assert.Less(t, time.Since(start), 3*time.Second)
		assert.Equal(t, int64(2), s.hits.Load())
	})

	t.Run("given Retry-After as an HTTP date when a 503 comes back then the wait follows it", func(t *testing.T) {
		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				w.Header().Set("Retry-After", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})
		start := time.Now()
		assert.Equal(t, http.StatusOK, get(t, client.New(), s.URL))
		assert.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond)
		assert.Less(t, time.Since(start), 3*time.Second)
	})

	t.Run("given Retry-After over MaxRetryAfter when a 503 comes back then the wait is capped", func(t *testing.T) {
		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})
		start := time.Now()
		c := client.New(client.WithRetry(retry.Config{MaxRetryAfter: 200 * time.Millisecond}))
		assert.Equal(t, http.StatusOK, get(t, c, s.URL))
		assert.GreaterOrEqual(t, time.Since(start), 200*time.Millisecond)
		assert.Less(t, time.Since(start), 2*time.Second, "capped, not 30s")
	})

	t.Run("given a Retry-After past the deadline when a 503 comes back then the last response returns at once", func(t *testing.T) {
		s := newServer(t, func(_ int64, w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
		assert.NoError(t, err)
		start := time.Now()
		resp, err := client.New().Do(req)
		assert.NoError(t, err)
		assert.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode, "the last response is returned instead of sleeping past the deadline")
		assert.Less(t, time.Since(start), 500*time.Millisecond)
		assert.Equal(t, int64(1), s.hits.Load())
	})

	t.Run("given 50 failing requests when retried then the budget allows 20 retries", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusServiceUnavailable)
		c := client.New(fastRetry, client.WithoutBreaker())
		for range 50 {
			get(t, c, s.URL)
		}
		assert.Equal(t, int64(50+20), s.hits.Load())
		m := tt.Metric("titen.http.client.retry.attempts")
		m.Where("outcome", "retried").HasCount(20)
		assert.Positive(t, m.Where("outcome", "budget_exhausted").Total())
	})

	t.Run("given a long Retry-After when the caller cancels during the wait then Canceled returns at once", func(t *testing.T) {
		s := newServer(t, func(_ int64, w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
		assert.NoError(t, err)
		start := time.Now()
		resp, err := client.New().Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), time.Second)
		assert.Equal(t, int64(1), s.hits.Load())
	})
}

func TestIdempotencyKeyHeader(t *testing.T) {
	t.Parallel()

	replayable := func() io.Reader { return bytes.NewReader([]byte("x")) }
	stream := func() io.Reader { return strings.NewReader("x") }
	noBody := func() io.Reader { return nil }
	noPrepare := func(*http.Request) {}
	withKey := func(r *http.Request) { r.Header.Set(client.IdempotencyKeyHeader, "order-1") }
	withoutReplay := func(r *http.Request) { r.GetBody = nil }

	type args struct {
		method  string
		body    func() io.Reader
		prepare func(*http.Request)
	}
	tests := []struct {
		name     string
		args     args
		wantHits int
		wantBody string
	}{
		{
			name:     "given a POST without a key when a 503 comes back then it is not retried",
			args:     args{method: http.MethodPost, body: stream, prepare: noPrepare},
			wantHits: 1, wantBody: "x",
		},
		{
			name:     "given a PATCH without a key when a 503 comes back then it is not retried",
			args:     args{method: http.MethodPatch, body: stream, prepare: noPrepare},
			wantHits: 1, wantBody: "x",
		},
		{
			name:     "given a POST with an Idempotency-Key when a 503 comes back then every attempt sends the full body",
			args:     args{method: http.MethodPost, body: stream, prepare: withKey},
			wantHits: 3, wantBody: "x",
		},
		{
			name:     "given a PUT with a replayable body when a 503 comes back then every attempt sends the full body",
			args:     args{method: http.MethodPut, body: replayable, prepare: noPrepare},
			wantHits: 3, wantBody: "x",
		},
		{
			name:     "given a PUT whose body can't be replayed when a 503 comes back then it is not retried",
			args:     args{method: http.MethodPut, body: stream, prepare: withoutReplay},
			wantHits: 1, wantBody: "x",
		},
		{
			name:     "given a DELETE when a 503 comes back then it is retried",
			args:     args{method: http.MethodDelete, body: noBody, prepare: noPrepare},
			wantHits: 3,
		},
		{
			name:     "given a HEAD when a 503 comes back then it is retried",
			args:     args{method: http.MethodHead, body: noBody, prepare: noPrepare},
			wantHits: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			var bodies []string
			s := newServer(t, func(_ int64, w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				bodies = append(bodies, string(b))
				mu.Unlock()
				w.WriteHeader(http.StatusServiceUnavailable)
			})
			req, err := http.NewRequestWithContext(context.Background(), tt.args.method, s.URL, tt.args.body())
			assert.NoError(t, err)
			tt.args.prepare(req)

			resp, err := client.New(fastRetry, client.WithoutBreaker()).Do(req)

			assert.NoError(t, err)
			_ = resp.Body.Close()
			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, slices.Repeat([]string{tt.wantBody}, tt.wantHits), bodies)
		})
	}
}

func TestWithRetryStatuses(t *testing.T) {
	t.Parallel()

	t.Run("given 500 listed when a 500 comes back then it is retried", func(t *testing.T) {
		t.Parallel()

		s := statusServer(t, http.StatusInternalServerError)
		c := client.New(client.WithRetry(retry.Config{BaseDelay: time.Millisecond}),
			client.WithRetryStatuses(http.StatusInternalServerError), client.WithoutBreaker())
		assert.Equal(t, http.StatusInternalServerError, get(t, c, s.URL))
		assert.Equal(t, int64(3), s.hits.Load())
	})
}

func TestWithoutRetry(t *testing.T) {
	t.Parallel()

	t.Run("given WithoutRetry when a 503 comes back then one attempt is made", func(t *testing.T) {
		t.Parallel()

		s := statusServer(t, http.StatusServiceUnavailable)
		get(t, client.New(client.WithoutRetry()), s.URL)
		assert.Equal(t, int64(1), s.hits.Load())
	})
}

func TestWithTimeout(t *testing.T) {
	t.Parallel()

	t.Run("given the defaults when a request is sent then attempts get 5s and the call 15s", func(t *testing.T) {
		t.Parallel()

		var got []time.Duration
		base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			dl, ok := r.Context().Deadline()
			assert.True(t, ok)
			got = append(got, time.Until(dl))
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Header: http.Header{}, Request: r}, nil
		})
		get(t, client.New(client.WithTransport(base)), "http://example.test/")
		get(t, client.New(client.WithTransport(base), client.WithTimeout(-1, 0)), "http://example.test/")
		assert.Len(t, got, 2)
		assert.InDelta(t, (5 * time.Second).Seconds(), got[0].Seconds(), 0.5, "per-attempt timeout 5s")
		assert.InDelta(t, (15 * time.Second).Seconds(), got[1].Seconds(), 0.5, "total timeout 15s")
	})

	t.Run("given a hanging first attempt when the attempt timeout fires then it is retried", func(t *testing.T) {
		t.Parallel()

		s := newServer(t, func(n int64, w http.ResponseWriter, r *http.Request) {
			if n == 1 {
				hang(w, r)
			}
		})
		c := client.New(fastRetry, client.WithTimeout(100*time.Millisecond, 2*time.Second))
		start := time.Now()
		assert.Equal(t, http.StatusOK, get(t, c, s.URL))
		assert.Equal(t, int64(2), s.hits.Load())
		assert.Less(t, time.Since(start), time.Second)
	})

	t.Run("given every attempt hanging when the total timeout fires then DeadlineExceeded returns", func(t *testing.T) {
		t.Parallel()

		s := newServer(t, func(_ int64, w http.ResponseWriter, r *http.Request) { hang(w, r) })
		c := client.New(fastRetry, client.WithoutBreaker(), client.WithTimeout(100*time.Millisecond, 250*time.Millisecond))
		start := time.Now()
		resp, err := do(t, c, http.MethodGet, s.URL, nil)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), time.Second)
		assert.GreaterOrEqual(t, time.Since(start), 240*time.Millisecond)
	})

	t.Run("given a sooner caller deadline when it passes then the call stops without retrying", func(t *testing.T) {
		t.Parallel()

		s := newServer(t, func(_ int64, w http.ResponseWriter, r *http.Request) { hang(w, r) })
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
		assert.NoError(t, err)
		start := time.Now()
		resp, err := client.New().Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), time.Second)
		assert.Equal(t, int64(1), s.hits.Load(), "no retry once the caller's deadline has passed")
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func hang(w http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(5 * time.Second):
		w.WriteHeader(http.StatusOK)
	}
}

func TestWithBreaker(t *testing.T) {
	t.Run("given 20 failures when the breaker opens then it rejects fast and closes after three good probes", func(t *testing.T) {
		tt := titentest.New(t)
		var healthy atomic.Bool
		s := newServer(t, func(_ int64, w http.ResponseWriter, _ *http.Request) {
			if !healthy.Load() {
				w.WriteHeader(http.StatusInternalServerError)
			}
		})
		c := client.New(client.WithBreaker(breaker.Config{OpenTimeout: 300 * time.Millisecond}))
		for range 19 {
			get(t, c, s.URL)
		}
		assert.Equal(t, int64(19), s.hits.Load())
		get(t, c, s.URL)
		assert.Equal(t, int64(20), s.hits.Load())
		tt.Metric("titen.http.client.breaker.state").Where("server.address", "127.0.0.1").HasCount(2)

		start := time.Now()
		resp, err := do(t, c, http.MethodGet, s.URL, nil)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, client.ErrCircuitOpen)
		assert.Less(t, time.Since(start), 50*time.Millisecond, "open breaker fails fast")
		assert.Equal(t, int64(20), s.hits.Load(), "rejected request is not sent")
		tt.Metric("titen.http.client.breaker.rejections").Where("http.request.method", "GET").HasCount(1)
		tt.Logs().Has("to", "open")

		time.Sleep(350 * time.Millisecond)
		healthy.Store(true)
		assert.Equal(t, http.StatusOK, get(t, c, s.URL))
		tt.Metric("titen.http.client.breaker.state").HasCount(1)
		get(t, c, s.URL)
		get(t, c, s.URL)
		tt.Metric("titen.http.client.breaker.state").HasCount(0)
		assert.Equal(t, int64(23), s.hits.Load())
	})

	t.Run("given a failing probe when half-open then the breaker opens again", func(t *testing.T) {
		s := statusServer(t, http.StatusBadGateway)
		c := client.New(client.WithoutRetry(), client.WithBreaker(breaker.Config{MinRequests: 2, OpenTimeout: 100 * time.Millisecond}))
		get(t, c, s.URL)
		get(t, c, s.URL)
		time.Sleep(150 * time.Millisecond)
		get(t, c, s.URL)
		resp, err := do(t, c, http.MethodGet, s.URL, nil)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, client.ErrCircuitOpen)
		assert.Equal(t, int64(3), s.hits.Load())
	})

	t.Run("given only 404s when sent then the breaker never opens", func(t *testing.T) {
		s := statusServer(t, http.StatusNotFound)
		c := client.New()
		for range 40 {
			assert.Equal(t, http.StatusNotFound, get(t, c, s.URL))
		}
		assert.Equal(t, int64(40), s.hits.Load())
	})

	t.Run("given one failing host when its breaker opens then another host is unaffected", func(t *testing.T) {
		bad := statusServer(t, http.StatusInternalServerError)
		good := statusServer(t, http.StatusOK)
		c := client.New()
		for range 20 {
			get(t, c, bad.URL)
		}
		resp, err := do(t, c, http.MethodGet, bad.URL, nil)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, client.ErrCircuitOpen)
		assert.Equal(t, http.StatusOK, get(t, c, good.URL), "another host is unaffected")
	})

	t.Run("given callers that give up when their deadlines pass then the breaker stays closed", func(t *testing.T) {
		s := newServer(t, func(_ int64, w http.ResponseWriter, r *http.Request) { hang(w, r) })
		c := client.New(client.WithBreaker(breaker.Config{MinRequests: 1}))
		for range 3 {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
			assert.NoError(t, err)
			resp, err := c.Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			cancel()
			assert.ErrorIs(t, err, context.DeadlineExceeded)
		}
		assert.Equal(t, int64(3), s.hits.Load(), "caller deadlines do not open the breaker")
	})
}

func TestWithoutBreaker(t *testing.T) {
	t.Parallel()

	t.Run("given WithoutBreaker when 30 requests fail then all are sent", func(t *testing.T) {
		t.Parallel()

		s := statusServer(t, http.StatusInternalServerError)
		c := client.New(client.WithoutBreaker())
		for range 30 {
			get(t, c, s.URL)
		}
		assert.Equal(t, int64(30), s.hits.Load())
	})
}

func sizedServer(t *testing.T, n int) *server {
	t.Helper()
	return newServer(t, func(_ int64, w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), n))
	})
}

func readAll(t *testing.T, c *http.Client, url string) (int, error) {
	t.Helper()
	resp, err := do(t, c, http.MethodGet, url, nil)
	if !assert.NoError(t, err) {
		return 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)

	return len(b), err
}

func TestWithMaxResponseBytes(t *testing.T) {
	t.Parallel()

	t.Run("given the default limit when a 10 MiB body is read then it is whole, and one byte more fails", func(t *testing.T) {
		t.Parallel()

		n, err := readAll(t, client.New(), sizedServer(t, 10<<20).URL)
		assert.NoError(t, err)
		assert.Equal(t, 10<<20, n)

		n, err = readAll(t, client.New(), sizedServer(t, 10<<20+1).URL)
		assert.ErrorIs(t, err, client.ErrResponseTooLarge)
		assert.Equal(t, 10<<20, n, "reads stop at the limit")
	})

	t.Run("given a 100-byte limit or none when bodies are read then the limit applies or none does", func(t *testing.T) {
		t.Parallel()

		_, err := readAll(t, client.New(client.WithMaxResponseBytes(100)), sizedServer(t, 101).URL)
		assert.ErrorIs(t, err, client.ErrResponseTooLarge)
		n, err := readAll(t, client.New(client.WithMaxResponseBytes(-1)), sizedServer(t, 11<<20).URL)
		assert.NoError(t, err)
		assert.Equal(t, 11<<20, n)
	})
}

func TestNew(t *testing.T) {
	t.Run("given a downstream answering Titen-Trace-Keep when called then the caller's trace is kept", func(t *testing.T) {
		prevTP, prevMP, prevProp := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
		tel, err := titen.Setup(context.Background(), titen.WithoutExporters(), titen.WithoutRuntimeMetrics(), titen.WithLogWriter(io.Discard))
		assert.NoError(t, err)
		t.Cleanup(func() {
			_ = tel.Shutdown(context.Background())
			otel.SetTracerProvider(prevTP)
			otel.SetMeterProvider(prevMP)
			otel.SetTextMapPropagator(prevProp)
		})
		keep := newServer(t, func(_ int64, w http.ResponseWriter, _ *http.Request) { w.Header().Set(titen.KeepHeader, "1") })
		plain := statusServer(t, http.StatusOK)
		c := client.New()

		run := func(url string) bool {
			ctx, span := otel.Tracer("test").Start(context.Background(), "caller")
			defer span.End()
			assert.False(t, titen.TraceKept(ctx))
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			assert.NoError(t, err)
			resp, err := c.Do(req)
			assert.NoError(t, err)
			assert.NoError(t, resp.Body.Close())
			return titen.TraceKept(ctx)
		}
		assert.True(t, run(keep.URL), "downstream Titen-Trace-Keep: 1 keeps the caller's trace")
		assert.False(t, run(plain.URL))
	})

	t.Run("given secrets in the URL and headers when a request fails then logs and spans never show them", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusServiceUnavailable)
		secrets := []string{"TOK-SECRET-1", "KEY-SECRET-2", "CODE-SECRET-3", "SIG-SECRET-4", "AUTH-SECRET-5", "COOKIE-SECRET-6", "PW-SECRET-7"}
		u := strings.Replace(s.URL, "http://", "http://user:PW-SECRET-7@", 1) +
			"/cb?access_token=TOK-SECRET-1&page=2&api_key=KEY-SECRET-2&code=CODE-SECRET-3&sig=SIG-SECRET-4"
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
		assert.NoError(t, err)
		req.Header.Set("Authorization", "Bearer AUTH-SECRET-5")
		req.Header.Set("Cookie", "session=COOKIE-SECRET-6")
		resp, err := client.New(fastRetry).Do(req)
		assert.NoError(t, err)
		assert.NoError(t, resp.Body.Close())

		logs := tt.Logs()
		for _, sec := range secrets {
			logs.Lacks(sec)
		}
		logs.Has("url", strings.TrimSuffix(s.URL, "/")+"/cb?access_token=REDACTED&page=2&api_key=REDACTED&code=REDACTED&sig=REDACTED")
		var warns, errs int
		for _, l := range logs.Lines() {
			switch {
			case l["message"] == "http request retry" && l["level"] == "warn":
				warns++
			case l["message"] == "http request failed" && l["level"] == "error":
				errs++
				assert.InDelta(t, 503, l["status"], 0)
				assert.InDelta(t, 3, l["attempts"], 0)
			}
		}
		assert.Equal(t, 2, warns, "one warn per retry")
		assert.Equal(t, 1, errs, "one error on final failure")

		for _, sp := range tt.Spans() {
			for _, kv := range sp.Attributes() {
				for _, sec := range secrets {
					assert.NotContains(t, kv.Value.String(), sec, "span %s attribute %s", sp.Name(), kv.Key)
				}
			}
		}
	})

	t.Run("given a successful call when logged then one debug line has method, status, attempts and duration", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		get(t, client.New(), s.URL+"/ping")
		l := tt.Logs().Line("http request")
		assert.Equal(t, "debug", l["level"])
		assert.Equal(t, "GET", l["method"])
		assert.InDelta(t, 200, l["status"], 0)
		assert.InDelta(t, 1, l["attempts"], 0)
		assert.Contains(t, l, "duration_ms")
	})

	t.Run("given two retries when traced then each attempt is a client span with resend_count", func(t *testing.T) {
		tt := titentest.New(t)
		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})
		c := client.New(fastRetry)
		ctx, parent := tt.TracerProvider.Tracer("test").Start(context.Background(), "caller")
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/orders?id=1", nil)
		assert.NoError(t, err)
		resp, err := c.Do(req)
		assert.NoError(t, err)
		assert.NoError(t, resp.Body.Close())
		parent.End()

		spans := tt.SpansNamed("GET")
		assert.Len(t, spans, 3, "one CLIENT span per attempt")
		sort.Slice(spans, func(i, j int) bool { return spans[i].StartTime().Before(spans[j].StartTime()) })
		caller := tt.Span("caller")
		for i, sp := range spans {
			assert.Equal(t, trace.SpanKindClient, sp.SpanKind())
			assert.Equal(t, caller.Raw().SpanContext().SpanID(), sp.Parent().SpanID(), "attempts are siblings under the caller")
			rc, ok := attr(sp, "http.request.resend_count")
			if i == 0 {
				assert.False(t, ok, "first attempt has no resend_count")
			} else {
				assert.True(t, ok)
				assert.Equal(t, int64(i), rc)
			}
		}
		code, _ := attr(spans[2], "http.response.status_code")
		assert.Equal(t, int64(200), code)
		caller.HasEvent("titen.http.client.retry")
		var retryEvents int
		for _, e := range caller.Raw().Events() {
			if e.Name == "titen.http.client.retry" {
				retryEvents++
			}
		}
		assert.Equal(t, 2, retryEvents)
	})

	t.Run("given a breaker rejection and a rate-limit wait when traced then both are caller span events", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusInternalServerError)
		c := client.New(client.WithRateLimit(50, 1), client.WithBreaker(breaker.Config{MinRequests: 1}))
		ctx, parent := tt.TracerProvider.Tracer("test").Start(context.Background(), "caller")
		for range 3 {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
			assert.NoError(t, err)
			if resp, err := c.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}
		parent.End()
		tt.Span("caller").HasEvent("titen.http.client.breaker.rejected").HasEvent("titen.http.client.ratelimit.wait")
	})

	t.Run("given many paths and an unknown method when measured then series stay bounded", func(t *testing.T) {
		tt := titentest.New(t)
		s := newServer(t, func(_ int64, w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/fail") {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})
		c := client.New(fastRetry, client.WithRateLimit(1000, 100), client.WithBreaker(breaker.Config{MinRequests: 1000}))
		for i := range 20 {
			get(t, c, s.URL+"/fail/"+strconv.Itoa(i)+"?user_id="+strconv.Itoa(i))
			get(t, c, s.URL+"/ok/"+strconv.Itoa(i))
		}
		req, err := http.NewRequestWithContext(context.Background(), "PURGE", s.URL+"/fail/x", nil)
		assert.NoError(t, err)
		req.Header.Set(client.IdempotencyKeyHeader, "k")
		resp, err := c.Do(req)
		assert.NoError(t, err)
		assert.NoError(t, resp.Body.Close())

		allowed := map[string]bool{"server.address": true, "service.peer.name": true, "http.request.method": true, "outcome": true}
		for _, name := range []string{
			"titen.http.client.retry.attempts", "titen.http.client.breaker.state", "titen.http.client.ratelimit.wait",
		} {
			m := tt.Metric(name).Exists()
			assert.LessOrEqual(t, m.SeriesCount(), 4, "%s series", name)
			for _, p := range m.Points() {
				for k, v := range p.Attrs {
					assert.True(t, allowed[k], "%s has unbounded attribute %s", name, k)
					assert.NotContains(t, v, "/", "%s attribute %s looks like a path", name, k)
				}
			}
		}
		assert.Positive(t, tt.Metric("titen.http.client.retry.attempts").Where("http.request.method", "_OTHER").Total(), "unknown methods are _OTHER")
		assert.Empty(t, tt.Metric("titen.http.client.retry.attempts").Where("http.request.method", "PURGE").Points())

		dur := tt.Metric("http.client.request.duration").Exists()
		for _, p := range dur.Points() {
			assert.NotContains(t, p.Attrs, "url.full")
			assert.NotContains(t, p.Attrs, "url.path")
		}

		bad := statusServer(t, http.StatusInternalServerError)
		cb := client.New(client.WithoutRetry(), client.WithBreaker(breaker.Config{MinRequests: 1}))
		get(t, cb, bad.URL)
		resp, err = do(t, cb, http.MethodGet, bad.URL, nil)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.ErrorIs(t, err, client.ErrCircuitOpen)
		rej := tt.Metric("titen.http.client.breaker.rejections").Exists()
		rej.HasCount(1)
		for k := range rej.Points()[0].Attrs {
			assert.True(t, allowed[k], k)
		}
	})

	t.Run("given a request ID in the context when sent then it is forwarded unless set or turned off", func(t *testing.T) {
		var got []string
		var mu sync.Mutex
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			got = append(got, r.Header.Get("X-Request-Id"))
			mu.Unlock()
		}))
		defer srv.Close()

		ctx := titen.WithRequestID(context.Background(), "req-abc")
		send := func(c *http.Client, header string) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			assert.NoError(t, err)
			if header != "" {
				req.Header.Set("X-Request-Id", header)
			}
			resp, err := c.Do(req)
			assert.NoError(t, err)
			_ = resp.Body.Close()
			assert.Equal(t, header, req.Header.Get("X-Request-Id"), "the caller's request is never modified")
		}

		send(client.New(), "")
		send(client.New(), "explicit")
		send(client.New(client.WithoutRequestIDForwarding()), "")

		assert.Equal(t, []string{"req-abc", "explicit", ""}, got)
	})
}

func attr(s sdktrace.ReadOnlySpan, key string) (any, bool) {
	for _, kv := range s.Attributes() {
		if string(kv.Key) == key {
			return kv.Value.AsInterface(), true
		}
	}
	return nil, false
}

func TestTransport(t *testing.T) {
	t.Parallel()

	t.Run("given Transport in a plain http.Client when a 502 comes back then it is retried", func(t *testing.T) {
		t.Parallel()

		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				w.WriteHeader(http.StatusBadGateway)
			}
		})
		c := &http.Client{Transport: client.Transport(fastRetry), Timeout: 5 * time.Second}
		assert.Equal(t, http.StatusOK, get(t, c, s.URL))
		assert.Equal(t, int64(2), s.hits.Load())
		c.CloseIdleConnections()
	})
}

func TestCheckStatus(t *testing.T) {
	t.Parallel()

	type args struct {
		resp *http.Response
	}
	tests := []struct {
		name        string
		args        args
		wantErr     assert.ErrorAssertionFunc
		wantMessage string
		wantStatus  int
		wantBodyLen int
	}{
		{
			name:    "given a 204 when checked then there is no error",
			args:    args{resp: &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}},
			wantErr: assert.NoError,
		},
		{
			name: "given a 503 with a long body when checked then a StatusError keeps the status and the first 4 KiB",
			args: args{resp: &http.Response{
				StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(strings.Repeat("e", 5000))),
			}},
			wantErr:     assert.Error,
			wantMessage: "http client: unexpected status 503 Service Unavailable",
			wantStatus:  http.StatusServiceUnavailable,
			wantBodyLen: 4096,
		},
		{
			name:        "given a 302 when checked then it is an error",
			args:        args{resp: &http.Response{StatusCode: http.StatusFound, Body: http.NoBody}},
			wantErr:     assert.Error,
			wantMessage: "http client: unexpected status 302 Found",
			wantStatus:  http.StatusFound,
		},
		{
			name:        "given no response when checked then it is an error",
			wantErr:     assert.Error,
			wantMessage: "http client: nil response",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := client.CheckStatus(tt.args.resp)

			var se *client.StatusError
			_ = errors.As(err, &se)
			tt.wantErr(t, err)
			assert.Equal(t, tt.wantMessage, errText(err))
			assert.Equal(t, tt.wantStatus, statusOf(se))
			assert.Equal(t, tt.wantBodyLen, bodyLen(se))
		})
	}
}

// errText returns err's text, "" for nil.
func errText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// statusOf returns the StatusError's status, 0 for nil.
func statusOf(se *client.StatusError) int {
	if se == nil {
		return 0
	}

	return se.StatusCode
}

// bodyLen returns the length of the StatusError's body, 0 for nil.
func bodyLen(se *client.StatusError) int {
	if se == nil {
		return 0
	}

	return len(se.Body)
}

func TestRedactError(t *testing.T) {
	t.Parallel()

	t.Run("given a transport error with a secret in the URL when redacted then the secret is gone", func(t *testing.T) {
		t.Parallel()

		c := client.New(client.WithoutRetry(), client.WithTimeout(200*time.Millisecond, 200*time.Millisecond))
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://127.0.0.1:1/x?api_key=sk_live_123&page=2", nil)
		assert.NoError(t, err)
		_, err = c.Do(req) //nolint:bodyclose // the request fails: there is no body
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "sk_live_123", "net/http embeds the raw URL")
		red := client.RedactError(err)
		assert.NotContains(t, red.Error(), "sk_live_123")
		assert.Contains(t, red.Error(), "page=2")
		plain := errors.New("x")
		assert.Equal(t, plain, client.RedactError(plain))
	})
}
