// countingTransport and closeTracker wrap real values to observe a call; they are spies around the standard
// library, not mocks of titen interfaces.
package client_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/http/client"
)

// blockingServer answers after release is closed; entered receives once per request that reached the handler.
func blockingServer(t *testing.T) (srv *server, entered chan struct{}, release func()) {
	t.Helper()
	entered = make(chan struct{}, 16)
	block := make(chan struct{})
	srv = newServer(t, func(_ int64, w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-block
		_, _ = w.Write([]byte("ok"))
	})
	var released atomic.Bool
	release = func() {
		if released.CompareAndSwap(false, true) {
			close(block)
		}
	}
	t.Cleanup(release) // runs before the server's Close (cleanups are LIFO)
	return srv, entered, release
}

// getNoT is do without testing.T, for goroutines other than the test's.
func getNoT(c *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return c.Do(req)
}

func shutdownAsync(ctx context.Context, c *http.Client) <-chan error {
	errc := make(chan error, 1)
	go func() { errc <- client.Shutdown(ctx, c) }()
	return errc
}

func TestShutdown(t *testing.T) {
	t.Parallel()

	t.Run("given a request in flight when Shutdown is called then it waits until the body is closed", func(t *testing.T) {
		t.Parallel()

		srv, entered, release := blockingServer(t)
		c := client.New(client.WithShutdownTimeout(5 * time.Second))
		respc := make(chan *http.Response, 1)
		go func() {
			resp, err := getNoT(c, srv.URL) //nolint:bodyclose // closed by the test goroutine after Shutdown is checked
			if err != nil {
				resp = nil
			}
			respc <- resp
		}()
		<-entered
		errc := shutdownAsync(context.Background(), c)

		select {
		case err := <-errc:
			t.Fatalf("Shutdown returned while a request was in flight: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		release()
		resp := <-respc
		assert.NotNil(t, resp)
		select {
		case err := <-errc:
			t.Fatalf("Shutdown returned before the response body was closed: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		b, err := io.ReadAll(resp.Body)
		assert.NoError(t, err)
		assert.Equal(t, "ok", string(b), "an in-flight request completes normally")
		assert.NoError(t, resp.Body.Close())
		assert.NoError(t, resp.Body.Close(), "a second Close must not release twice")
		select {
		case err := <-errc:
			assert.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("Shutdown did not return after the last body was closed")
		}
	})

	t.Run("given a stuck request when the shutdown timeout passes then it returns DeadlineExceeded", func(t *testing.T) {
		t.Parallel()

		srv, entered, _ := blockingServer(t)
		c := client.New(client.WithShutdownTimeout(300*time.Millisecond), client.WithTimeout(-1, -1))
		go func() {
			if resp, err := getNoT(c, srv.URL); err == nil {
				_ = resp.Body.Close()
			}
		}()
		<-entered
		start := time.Now()
		err := client.Shutdown(context.Background(), c)
		elapsed := time.Since(start)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Contains(t, err.Error(), "1 requests still in flight")
		assert.GreaterOrEqual(t, elapsed, 250*time.Millisecond)
		assert.Less(t, elapsed, time.Second, "Shutdown must return at about the timeout, not hang")
	})

	t.Run("given a sooner context deadline when shutting down then the context wins", func(t *testing.T) {
		t.Parallel()

		srv, entered, _ := blockingServer(t)
		c := client.New(client.WithTimeout(-1, -1))
		go func() {
			if resp, err := getNoT(c, srv.URL); err == nil {
				_ = resp.Body.Close()
			}
		}()
		<-entered
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		err := client.Shutdown(ctx, c)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), time.Second, "a sooner ctx deadline wins over the 5s default")
	})

	t.Run("given an unclosed response body when shutting down then the request still counts as in flight", func(t *testing.T) {
		t.Parallel()

		srv := statusServer(t, http.StatusOK)
		c := client.New(client.WithShutdownTimeout(100 * time.Millisecond))
		resp, err := do(t, c, http.MethodGet, srv.URL, nil)
		assert.NoError(t, err)
		err = client.Shutdown(context.Background(), c)
		assert.ErrorIs(t, err, context.DeadlineExceeded, "the body is still open")
		assert.NoError(t, resp.Body.Close())
		assert.NoError(t, client.Shutdown(context.Background(), c), "nothing is in flight any more")
	})

	t.Run("given a shut down client when a new request starts then it fails fast and closes its body", func(t *testing.T) {
		t.Parallel()

		srv := statusServer(t, http.StatusOK)
		c := client.New()
		start := time.Now()
		assert.NoError(t, client.Shutdown(context.Background(), c))
		assert.NoError(t, client.Shutdown(context.Background(), c), "second call")
		assert.Less(t, time.Since(start), 100*time.Millisecond, "nothing in flight: no waiting")

		body := &closeTracker{Reader: strings.NewReader("x")}
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, body)
		assert.NoError(t, err)
		start = time.Now()
		_, err = c.Do(req) //nolint:bodyclose // fails before any response
		assert.ErrorIs(t, err, client.ErrClientClosed)
		assert.Less(t, time.Since(start), 50*time.Millisecond)
		assert.Zero(t, srv.hits.Load(), "nothing reaches the server")
		assert.True(t, body.closed.Load(), "the request body is closed (RoundTripper contract)")
	})

	t.Run("given a base transport when idle connections are closed or the client shuts down then the base hears it", func(t *testing.T) {
		t.Parallel()

		base := &countingTransport{Transport: client.BaseTransport()}
		c := client.New(client.WithTransport(base))
		c.CloseIdleConnections()
		assert.Equal(t, int64(1), base.closes.Load(), "http.Client.CloseIdleConnections reaches the base transport")
		assert.NoError(t, client.Shutdown(context.Background(), c))
		assert.Equal(t, int64(2), base.closes.Load(), "Shutdown closes idle connections")
	})
}

type closeTracker struct {
	io.Reader
	closed atomic.Bool
}

func (c *closeTracker) Close() error { c.closed.Store(true); return nil }

// countingTransport records CloseIdleConnections reaching the base transport.
type countingTransport struct {
	*http.Transport
	closes atomic.Int64
}

func (c *countingTransport) CloseIdleConnections() {
	c.closes.Add(1)
	c.Transport.CloseIdleConnections()
}

func TestShutdownTransport(t *testing.T) {
	t.Parallel()

	t.Run("given a transport handed to an SDK when it is shut down then new requests fail and plain transports only drop idle connections", func(t *testing.T) {
		t.Parallel()

		srv := statusServer(t, http.StatusOK)
		rt := client.Transport()
		sdk := &http.Client{Transport: rt}
		assert.NoError(t, client.ShutdownTransport(context.Background(), rt))
		_, err := do(t, sdk, http.MethodGet, srv.URL, nil) //nolint:bodyclose // fails before any response
		assert.ErrorIs(t, err, client.ErrClientClosed)

		base := &countingTransport{Transport: client.BaseTransport()}
		assert.NoError(t, client.ShutdownTransport(context.Background(), base))
		assert.Equal(t, int64(1), base.closes.Load())
		assert.NoError(t, client.Shutdown(context.Background(), &http.Client{}))
		assert.NoError(t, client.Shutdown(context.Background(), nil))
	})
}
