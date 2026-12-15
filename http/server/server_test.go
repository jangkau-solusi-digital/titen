// No t.Parallel: titentest swaps the global telemetry providers and logger, and the cases bind
// fixed ports (18800–18819; the gin module uses 18820+).
package server_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func waitListening(t *testing.T, addr string) {
	t.Helper()

	assert.Eventually(t, func() bool {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err != nil {
			return false
		}
		_ = c.Close()

		return true
	}, 5*time.Second, 20*time.Millisecond, "server never listened on %s", addr)
}

func runServer(t *testing.T, s *server.Server) (cancel context.CancelFunc, done <-chan error) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		errc <- s.Run(ctx)
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})

	return cancel, errc
}

func httpGet(t *testing.T, url string) (int, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	assert.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	if !assert.NoError(t, err) {
		return 0, ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)

	return resp.StatusCode, string(b)
}

// fireAndForget sends a GET in the background and ignores the outcome.
func fireAndForget(url string) {
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
}

// waitDone returns Run's error, or fails the test when Run doesn't return within 5s.
func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Error("Run did not return")
		return nil
	}
}

func TestServer_Run(t *testing.T) {
	t.Run("given slowloris connections when they trickle headers then ReadHeaderTimeout drops them within 3s", func(t *testing.T) {
		titentest.New(t)
		const addr = "127.0.0.1:18800"
		s := server.New(http.HandlerFunc(ok), server.WithAddr(addr), server.WithAdminAddr("127.0.0.1:18801"),
			server.WithDrain(time.Millisecond, time.Second))
		runServer(t, s)
		waitListening(t, addr)
		var wg sync.WaitGroup
		var openAfter3s atomic.Int64

		for range 20 {
			wg.Go(func() {
				if trickle(addr) >= 3*time.Second {
					openAfter3s.Add(1)
				}
			})
		}
		wg.Wait()

		assert.Zero(t, openAfter3s.Load())
	})

	t.Run("given a request in flight when Run is cancelled then readiness drops, the request completes and Run returns", func(t *testing.T) {
		titentest.New(t)
		const addr, admin = "127.0.0.1:18802", "127.0.0.1:18803"
		entered := make(chan struct{})
		s := server.New(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			time.Sleep(700 * time.Millisecond)
			ok(w, r)
		}), server.WithAddr(addr), server.WithAdminAddr(admin), server.WithDrain(300*time.Millisecond, 5*time.Second))
		cancel, done := runServer(t, s)
		waitListening(t, addr)
		waitListening(t, admin)
		readyBefore, _ := httpGet(t, "http://"+admin+"/readyz")
		inflight := make(chan int, 1)
		go func() {
			code, _ := httpGet(t, "http://"+addr+"/")
			inflight <- code
		}()
		<-entered

		cancel()

		assert.Equal(t, http.StatusOK, readyBefore)
		assert.Eventually(t, func() bool {
			code, body := httpGet(t, "http://"+admin+"/readyz")
			return code == http.StatusServiceUnavailable &&
				body == `{"message":"draining","data":{"status":"down"},"errors":[{"key":"server","message":"shutting down"}]}`+"\n"
		}, 200*time.Millisecond, 10*time.Millisecond)
		live, _ := httpGet(t, "http://"+admin+"/livez")
		assert.Equal(t, http.StatusOK, live)
		assert.Equal(t, http.StatusOK, <-inflight)
		assert.NoError(t, waitDone(t, done))
		_, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		assert.Error(t, err)
	})

	t.Run("given a stuck request when the budget runs out then Run cuts it and returns DeadlineExceeded", func(t *testing.T) {
		titentest.New(t)
		const addr = "127.0.0.1:18804"
		block, entered := make(chan struct{}), make(chan struct{})
		var handlers sync.WaitGroup
		s := server.New(stuck(block, entered, &handlers), server.WithAddr(addr), server.WithoutAdmin(),
			server.WithDrain(time.Millisecond, 300*time.Millisecond))
		defer func() {
			close(block)
			handlers.Wait()
		}()
		cancel, done := runServer(t, s)
		waitListening(t, addr)
		fireAndForget("http://" + addr + "/")
		<-entered
		start := time.Now()

		cancel()

		assert.ErrorIs(t, waitDone(t, done), context.DeadlineExceeded)
		assert.Less(t, time.Since(start), 2*time.Second)
	})

	t.Run("given stuck public and admin requests when the budget runs out then the admin server adds no extra grace", func(t *testing.T) {
		titentest.New(t)
		const addr, admin = "127.0.0.1:18808", "127.0.0.1:18809"
		block, pubEntered, admEntered := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var handlers sync.WaitGroup
		s := server.New(stuck(block, pubEntered, &handlers), server.WithAddr(addr), server.WithAdminAddr(admin),
			server.WithMetricsHandler(stuck(block, admEntered, &handlers)), server.WithDrain(time.Millisecond, 300*time.Millisecond))
		defer func() {
			close(block)
			handlers.Wait()
		}()
		cancel, done := runServer(t, s)
		waitListening(t, addr)
		waitListening(t, admin)
		fireAndForget("http://" + addr + "/")
		fireAndForget("http://" + admin + "/metrics")
		<-pubEntered
		<-admEntered
		start := time.Now()

		cancel()

		assert.ErrorIs(t, waitDone(t, done), context.DeadlineExceeded)
		assert.Less(t, time.Since(start), 900*time.Millisecond)
	})

	t.Run("given an admin port when endpoints are requested then they answer there and 404 on the public port", func(t *testing.T) {
		titentest.New(t)
		const addr, admin = "127.0.0.1:18805", "127.0.0.1:18806"
		metrics := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("# metrics")) })
		s := server.New(http.NotFoundHandler(), server.WithAddr(addr), server.WithAdminAddr(admin),
			server.WithMetricsHandler(metrics), server.WithDrain(time.Millisecond, time.Second))
		runServer(t, s)
		waitListening(t, addr)
		waitListening(t, admin)
		got := map[string][2]int{}

		for _, p := range []string{"/livez", "/readyz", "/debug/pprof/", "/debug/pprof/cmdline", "/metrics"} {
			adminCode, _ := httpGet(t, "http://"+admin+p)
			publicCode, _ := httpGet(t, "http://"+addr+p)
			got[p] = [2]int{adminCode, publicCode}
		}

		want := [2]int{http.StatusOK, http.StatusNotFound}
		assert.Equal(t, map[string][2]int{
			"/livez": want, "/readyz": want, "/debug/pprof/": want, "/debug/pprof/cmdline": want, "/metrics": want,
		}, got)
	})

	t.Run("given a taken port when Run is called then it returns the listen error", func(t *testing.T) {
		titentest.New(t)
		ln, err := net.Listen("tcp", "127.0.0.1:18807")
		assert.NoError(t, err)
		defer ln.Close()
		s := server.New(http.NotFoundHandler(), server.WithAddr("127.0.0.1:18807"), server.WithoutAdmin())

		err = s.Run(context.Background())

		assert.Error(t, err)
	})

	t.Run("given an invalid trusted proxy when Run is called then it returns the error before listening", func(t *testing.T) {
		titentest.New(t)
		s := server.New(http.NotFoundHandler(), server.WithAddr("127.0.0.1:18810"), server.WithoutAdmin(),
			server.WithTrustedProxies("not-an-ip"))

		err := s.Run(context.Background())

		assert.EqualError(t, err, `http server: invalid trusted proxy "not-an-ip": ParseAddr("not-an-ip"): unable to parse IP`)
		_, dialErr := net.DialTimeout("tcp", "127.0.0.1:18810", 100*time.Millisecond)
		assert.Error(t, dialErr)
	})
}

func TestServer_AdminHandler(t *testing.T) {
	t.Run("given readiness checks when /readyz is probed then results are cached, bounded and never expose errors", func(t *testing.T) {
		tt := titentest.New(t)
		var calls atomic.Int64
		var failing atomic.Bool
		s := server.New(http.NotFoundHandler(), server.WithReadinessCheck("postgres", func(context.Context) error {
			calls.Add(1)
			if failing.Load() {
				return errors.New("dial tcp 10.0.0.5:5432: connection refused")
			}
			return nil
		}), server.WithReadinessCheck("hangs", func(ctx context.Context) error {
			if failing.Load() {
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		}))
		readyz := func() *httptest.ResponseRecorder {
			return serve(t, s.AdminHandler(), httptest.NewRequest(http.MethodGet, "/readyz", nil))
		}

		first := readyz()
		for range 50 {
			readyz()
		}
		cachedCalls := calls.Load()
		failing.Store(true)
		var rec *httptest.ResponseRecorder
		var took time.Duration
		assert.Eventually(t, func() bool {
			start := time.Now()
			rec = readyz()
			took = time.Since(start)
			return rec.Code == http.StatusServiceUnavailable
		}, 5*time.Second, 50*time.Millisecond)

		assert.Equal(t, http.StatusOK, first.Code)
		assert.JSONEq(t, `{"message":"ready","data":{"status":"up","checks":{"postgres":"up","hangs":"up"}},"errors":[]}`,
			first.Body.String())
		assert.Equal(t, int64(1), cachedCalls)
		assert.Less(t, took, 1500*time.Millisecond)
		assert.JSONEq(t, `{"message":"not ready","data":{"status":"down","checks":{"postgres":"down","hangs":"down"}},
			"errors":[{"key":"hangs","message":"check failed"},{"key":"postgres","message":"check failed"}]}`, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), "10.0.0.5")
		assert.Eventually(t, func() bool {
			for _, l := range tt.Logs().Lines() {
				failed, _ := l["failed_checks"].([]any)
				if l["message"] == "readiness changed" && slices.Contains(failed, any("postgres: dial tcp 10.0.0.5:5432: connection refused")) {
					return true
				}
			}
			return false
		}, time.Second, 10*time.Millisecond)
	})

	t.Run("given a failing check when /livez is probed then it answers alive without checking", func(t *testing.T) {
		titentest.New(t)
		s := server.New(http.NotFoundHandler(), server.WithReadinessCheck("down", func(context.Context) error { return assert.AnError }))

		rec := serve(t, s.AdminHandler(), httptest.NewRequest(http.MethodGet, "/livez", nil))

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"message":"alive","data":{"status":"up"},"errors":[]}`, rec.Body.String())
	})

	t.Run("given no WithMetricsHandler when /metrics is requested then it is 404", func(t *testing.T) {
		titentest.New(t)

		rec := serve(t, server.New(http.NotFoundHandler()).AdminHandler(), httptest.NewRequest(http.MethodGet, "/metrics", nil))

		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("given WithoutAdmin when AdminHandler is called then it is nil", func(t *testing.T) {
		titentest.New(t)

		h := server.New(http.NotFoundHandler(), server.WithoutAdmin()).AdminHandler()

		assert.Nil(t, h)
	})
}

// trickle opens a connection that sends header lines slowly for up to 4s and returns how long it stayed open.
func trickle(addr string) time.Duration {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return 0
	}
	defer c.Close()

	start := time.Now()
	_, _ = c.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n"))
	for time.Since(start) < 4*time.Second {
		time.Sleep(100 * time.Millisecond)
		if _, err := c.Write([]byte("X-A: b\r\n")); err != nil {
			break
		}
		_ = c.SetReadDeadline(time.Now().Add(time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			break
		}
	}

	return time.Since(start)
}

// stuck returns a handler that signals entered once and blocks until block closes, tracked by handlers so the test
// can wait for it: Close doesn't wait for handlers.
func stuck(block, entered chan struct{}, handlers *sync.WaitGroup) http.Handler {
	var once sync.Once

	return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		handlers.Add(1)
		defer handlers.Done()
		once.Do(func() { close(entered) })
		<-block
	})
}
