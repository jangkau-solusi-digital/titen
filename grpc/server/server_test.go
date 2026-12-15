// No t.Parallel: titentest swaps the global telemetry providers and logger, and the cases bind
// fixed ports (18870–18889).
package grpcserver_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/protobuf/types/known/structpb"

	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestServer_Run(t *testing.T) {
	t.Run("given a running server when Run is cancelled then health turns NOT_SERVING, calls are served through the drain and Run returns", func(t *testing.T) {
		titentest.New(t)
		const addr, adminAddr = "127.0.0.1:18870", "127.0.0.1:18871"

		s := grpcserver.New(grpcserver.WithAddr(addr), grpcserver.WithAdminAddr(adminAddr),
			grpcserver.WithDrain(300*time.Millisecond, time.Second))
		s.RegisterService(&echoDesc, &echoService{})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		waitListening(t, addr)

		conn := dial(t, addr)
		_, err := echo(testCtx(t), conn, nil)
		assert.NoError(t, err)

		code, _ := httpGet(t, "http://"+adminAddr+"/readyz")
		assert.Equal(t, http.StatusOK, code)

		watch, err := healthpb.NewHealthClient(conn).Watch(context.Background(), &healthpb.HealthCheckRequest{})
		assert.NoError(t, err)
		first, err := watch.Recv()
		assert.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_SERVING, first.GetStatus())

		start := time.Now()
		cancel()

		assert.Eventually(t, func() bool {
			st, err := healthCheck(testCtx(t), conn, "")
			return err == nil && st == healthpb.HealthCheckResponse_NOT_SERVING
		}, 200*time.Millisecond, 10*time.Millisecond, "health turns NOT_SERVING as soon as draining starts")

		code, body := httpGet(t, "http://"+adminAddr+"/readyz")
		assert.Equal(t, http.StatusServiceUnavailable, code)
		assert.Contains(t, body, `"message":"draining"`)

		_, err = echo(testCtx(t), conn, nil)
		assert.NoError(t, err, "calls are still served during the drain delay")

		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("Run did not return")
		}

		assert.GreaterOrEqual(t, time.Since(start), 300*time.Millisecond, "Run waits the drain delay")
		assert.Less(t, time.Since(start), 2*time.Second, "an open Watch doesn't hold the graceful stop")
	})

	t.Run("given a stuck call when the budget runs out then Run cuts it and returns DeadlineExceeded", func(t *testing.T) {
		titentest.New(t)
		const addr = "127.0.0.1:18872"

		entered := make(chan struct{})
		s := grpcserver.New(grpcserver.WithAddr(addr), grpcserver.WithoutAdmin(),
			grpcserver.WithDrain(time.Millisecond, 200*time.Millisecond))
		s.RegisterService(&echoDesc, &echoService{unary: func(ctx context.Context, _ *structpb.Struct) (*structpb.Struct, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		waitListening(t, addr)

		conn := dial(t, addr)
		go func() { _, _ = echo(context.Background(), conn, nil) }()
		<-entered

		start := time.Now()
		cancel()

		select {
		case err := <-done:
			assert.ErrorIs(t, err, context.DeadlineExceeded, "a call still running at the end of the budget is reported")
			assert.Less(t, time.Since(start), 2*time.Second, "Run returns within delay + budget")
		case <-time.After(5 * time.Second):
			t.Error("Run did not return")
		}
	})

	t.Run("given a taken port when Run is called then it returns the listen error", func(t *testing.T) {
		titentest.New(t)

		ln, err := net.Listen("tcp", "127.0.0.1:18873")
		assert.NoError(t, err)
		defer ln.Close()

		err = grpcserver.New(grpcserver.WithAddr("127.0.0.1:18873"), grpcserver.WithoutAdmin()).Run(context.Background())
		assert.Error(t, err, "a taken port fails Run at once")
	})

	t.Run("given an invalid trusted proxy when Run is called then it returns the error before listening", func(t *testing.T) {
		titentest.New(t)
		s := grpcserver.New(grpcserver.WithAddr("127.0.0.1:18874"), grpcserver.WithoutAdmin(), grpcserver.WithTrustedProxies("nope"))

		err := s.Run(context.Background())

		assert.EqualError(t, err, `grpc server: invalid trusted proxy "nope": ParseAddr("nope"): unable to parse IP`)
		_, dialErr := net.DialTimeout("tcp", "127.0.0.1:18874", 100*time.Millisecond)
		assert.Error(t, dialErr)
	})
}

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

func dial(t *testing.T, addr string) *grpc.ClientConn {
	t.Helper()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	assert.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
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
