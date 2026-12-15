// No t.Parallel: some scenarios use titentest, which swaps the global telemetry providers and logger.
package client_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// gatedServer answers every request with body once release is closed; entered gets one value per request.
func gatedServer(t *testing.T, body []byte) (srv *server, entered, release chan struct{}) {
	t.Helper()

	entered = make(chan struct{}, 64)
	release = make(chan struct{})
	srv = newServer(t, func(_ int64, w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}

		select {
		case <-release:
			w.Header().Set("X-Shared", "yes")
			_, _ = w.Write(body)
		case <-r.Context().Done():
		}
	})

	return srv, entered, release
}

type result struct {
	err    error
	header http.Header
	body   []byte
}

// fetchAsync sends req and delivers the body (or error) on the returned channel.
func fetchAsync(c *http.Client, req *http.Request) <-chan result {
	out := make(chan result, 1)

	go func() {
		resp, err := c.Do(req)
		if err != nil {
			out <- result{err: err}
			return
		}
		defer resp.Body.Close()

		b, err := io.ReadAll(resp.Body)
		out <- result{err: err, header: resp.Header, body: b}
	}()

	return out
}

func newGet(t *testing.T, ctx context.Context, rawURL string, header ...string) *http.Request {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	assert.NoError(t, err)

	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}

	return req
}

// waitJoined gives followers time to join the flight before the server answers.
func waitJoined() { time.Sleep(100 * time.Millisecond) }

func TestWithCoalescing(t *testing.T) {
	t.Run("given concurrent identical GETs when coalescing is on then they share one upstream request", func(t *testing.T) {
		tt := titentest.New(t)
		srv, entered, release := gatedServer(t, []byte(`{"price":42}`))
		c := client.New(client.WithCoalescing(client.CoalesceConfig{}))

		const n = 10
		results := make([]<-chan result, n)
		for i := range n {
			results[i] = fetchAsync(c, newGet(t, context.Background(), srv.URL+"/prices?sku=1", "Authorization", "Bearer a"))
		}
		<-entered
		waitJoined()
		close(release)

		for i := range n {
			r := <-results[i]
			assert.NoError(t, r.err)
			assert.JSONEq(t, `{"price":42}`, string(r.body))
			assert.Equal(t, "yes", r.header.Get("X-Shared"))
			r.header.Set("X-Shared", "mutated")
		}

		assert.Equal(t, int64(1), srv.hits.Load(), "one upstream request")
		tt.Metric("titen.http.client.coalesced").Where("outcome", "shared").HasCount(n - 1)
	})

	t.Run("given GETs with different Authorization when in flight together then they are not shared", func(t *testing.T) {
		srv, entered, release := gatedServer(t, []byte("ok"))
		c := client.New(client.WithCoalescing(client.CoalesceConfig{}))

		a := fetchAsync(c, newGet(t, context.Background(), srv.URL, "Authorization", "Bearer alice"))
		b := fetchAsync(c, newGet(t, context.Background(), srv.URL, "Authorization", "Bearer bob"))
		<-entered
		<-entered
		close(release)

		assert.NoError(t, (<-a).err)
		assert.NoError(t, (<-b).err)
		assert.Equal(t, int64(2), srv.hits.Load())
	})

	t.Run("given a configured header with different values when in flight together then they are not shared", func(t *testing.T) {
		srv, entered, release := gatedServer(t, []byte("ok"))
		c := client.New(client.WithCoalescing(client.CoalesceConfig{Headers: []string{"x-tenant"}}))

		a := fetchAsync(c, newGet(t, context.Background(), srv.URL, "X-Tenant", "acme"))
		b := fetchAsync(c, newGet(t, context.Background(), srv.URL, "X-Tenant", "globex"))
		<-entered
		<-entered
		close(release)

		assert.NoError(t, (<-a).err)
		assert.NoError(t, (<-b).err)
		assert.Equal(t, int64(2), srv.hits.Load())
	})

	t.Run("given concurrent identical POSTs when coalescing is on then each one is sent", func(t *testing.T) {
		srv, entered, release := gatedServer(t, []byte("ok"))
		c := client.New(client.WithCoalescing(client.CoalesceConfig{}), client.WithoutRetry())

		results := make([]<-chan result, 3)
		for i := range results {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, bytes.NewReader([]byte("x")))
			assert.NoError(t, err)
			results[i] = fetchAsync(c, req)
		}
		for range results {
			<-entered
		}
		close(release)

		for _, r := range results {
			assert.NoError(t, (<-r).err)
		}
		assert.Equal(t, int64(3), srv.hits.Load())
	})

	t.Run("given the first caller giving up when others wait then they still get the response", func(t *testing.T) {
		srv, entered, release := gatedServer(t, []byte("ok"))
		c := client.New(client.WithCoalescing(client.CoalesceConfig{}))

		ctx, cancel := context.WithCancel(context.Background())
		leader := fetchAsync(c, newGet(t, ctx, srv.URL))
		<-entered
		followers := []<-chan result{
			fetchAsync(c, newGet(t, context.Background(), srv.URL)),
			fetchAsync(c, newGet(t, context.Background(), srv.URL)),
		}
		waitJoined()

		cancel()
		assert.ErrorIs(t, (<-leader).err, context.Canceled, "the caller honours its own context")
		close(release)

		for _, f := range followers {
			r := <-f
			assert.NoError(t, r.err)
			assert.Equal(t, "ok", string(r.body))
		}
		assert.Equal(t, int64(1), srv.hits.Load())
	})

	t.Run("given every caller giving up when the last one leaves then the upstream request is cancelled", func(t *testing.T) {
		upstreamCancelled := make(chan struct{})
		entered := make(chan struct{}, 1)
		srv := newServer(t, func(_ int64, _ http.ResponseWriter, r *http.Request) {
			entered <- struct{}{}
			<-r.Context().Done()
			close(upstreamCancelled)
		})
		c := client.New(client.WithCoalescing(client.CoalesceConfig{}))

		ctx, cancel := context.WithCancel(context.Background())
		a := fetchAsync(c, newGet(t, ctx, srv.URL))
		b := fetchAsync(c, newGet(t, ctx, srv.URL))
		<-entered
		cancel()

		assert.ErrorIs(t, (<-a).err, context.Canceled)
		assert.ErrorIs(t, (<-b).err, context.Canceled)
		select {
		case <-upstreamCancelled:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream request was not cancelled after the last caller left")
		}
	})

	t.Run("given a body over the buffer cap when shared then followers send their own request", func(t *testing.T) {
		tt := titentest.New(t)
		big := bytes.Repeat([]byte("a"), 100)
		srv, entered, release := gatedServer(t, big)
		c := client.New(client.WithCoalescing(client.CoalesceConfig{MaxBodyBytes: 10}))

		leader := fetchAsync(c, newGet(t, context.Background(), srv.URL))
		<-entered
		follower := fetchAsync(c, newGet(t, context.Background(), srv.URL))
		waitJoined()
		close(release)

		for _, ch := range []<-chan result{leader, follower} {
			r := <-ch
			assert.NoError(t, r.err)
			assert.Equal(t, big, r.body, "full body, not the buffered start")
		}
		assert.Equal(t, int64(2), srv.hits.Load(), "the follower sent its own request")
		tt.Metric("titen.http.client.coalesced").Where("outcome", "fallback").HasCount(1)
	})

	t.Run("given identical GETs one after another when coalescing is on then each one is sent", func(t *testing.T) {
		s := statusServer(t, http.StatusOK)
		c := client.New(client.WithCoalescing(client.CoalesceConfig{}))

		for range 3 {
			get(t, c, s.URL)
		}

		assert.Equal(t, int64(3), s.hits.Load(), "only requests in flight at the same time share")
	})

	t.Run("given a shared request that fails when callers wait then every caller gets the error", func(t *testing.T) {
		entered := make(chan struct{}, 4)
		srv := newServer(t, func(_ int64, _ http.ResponseWriter, r *http.Request) {
			entered <- struct{}{}
			<-r.Context().Done()
		})
		c := client.New(client.WithCoalescing(client.CoalesceConfig{}), client.WithoutRetry(),
			client.WithTimeout(300*time.Millisecond, 300*time.Millisecond))

		a := fetchAsync(c, newGet(t, context.Background(), srv.URL))
		<-entered
		b := fetchAsync(c, newGet(t, context.Background(), srv.URL))

		assert.ErrorIs(t, (<-a).err, context.DeadlineExceeded)
		assert.ErrorIs(t, (<-b).err, context.DeadlineExceeded)
		assert.Equal(t, int64(1), srv.hits.Load())
	})

	t.Run("given no WithCoalescing when identical GETs are in flight together then each one is sent", func(t *testing.T) {
		srv, entered, release := gatedServer(t, []byte("ok"))
		c := client.New()

		var wg sync.WaitGroup
		for range 3 {
			ch := fetchAsync(c, newGet(t, context.Background(), srv.URL))
			wg.Go(func() { <-ch })
		}
		for range 3 {
			<-entered
		}
		close(release)
		wg.Wait()

		assert.Equal(t, int64(3), srv.hits.Load())
	})
}
