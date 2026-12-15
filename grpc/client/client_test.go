// Tests that use titentest or the OTel globals don't run in parallel: they swap process-wide providers.
package grpcclient_test

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/jangkau-solusi-digital/titen"
	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
	"github.com/jangkau-solusi-digital/titen/grpc/client/internal/mocks/ratelimitmock"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// failN fails the first n calls with code, then succeeds.
func failN(n int64, code codes.Code) func(context.Context, int64) error {
	return func(_ context.Context, call int64) error {
		if call <= n {
			return status.Error(code, "nope")
		}

		return nil
	}
}

func TestWithIdempotentMethods(t *testing.T) {
	t.Run("given an idempotent method failing twice when called then it retries with one span per attempt", func(t *testing.T) {
		tt := titentest.New(t)
		srv := &fakeServer{fn: failN(2, codes.Unavailable)}
		conn := dial(t, srv, fastRetry, grpcclient.WithIdempotentMethods(unaryMethod))

		assert.NoError(t, unary(context.Background(), conn))
		assert.EqualValues(t, 3, srv.calls.Load())

		assert.Eventually(t, func() bool { return len(tt.SpansNamed(unarySpan)) == 3 }, time.Second, time.Millisecond,
			"one CLIENT span per attempt")
		tt.Metric("titen.grpc.client.retry.attempts").Where("outcome", "retried").
			Where("rpc.method", "grpc.testing.TestService/UnaryCall").HasCount(2)
		assert.Equal(t, "grpc call retry", tt.Logs().Line("grpc call retry")["message"])
	})

	t.Run("given a method not declared idempotent when it fails then it is sent once", func(t *testing.T) {
		srv := &fakeServer{fn: failN(5, codes.Unavailable)}
		conn := dial(t, srv, fastRetry)

		err := unary(context.Background(), conn)
		assert.Equal(t, codes.Unavailable, status.Code(err))
		assert.EqualValues(t, 1, srv.calls.Load(), "not declared idempotent: a retry could do the work twice")
	})
}

func TestWithIdempotencyKey(t *testing.T) {
	t.Parallel()

	t.Run("given an idempotency key when the call fails then it is retried with the key", func(t *testing.T) {
		t.Parallel()

		srv := &fakeServer{fn: failN(1, codes.Unavailable)}
		conn := dial(t, srv, fastRetry)

		ctx := grpcclient.WithIdempotencyKey(context.Background(), "order-1")
		assert.NoError(t, unary(ctx, conn))
		assert.EqualValues(t, 2, srv.calls.Load())
		assert.Equal(t, []string{"order-1"}, srv.md(1).Get(grpcclient.IdempotencyKeyMetadata))
	})
}

func TestDefaultRetryCodes(t *testing.T) {
	t.Parallel()

	type args struct {
		code codes.Code
		opts []grpcclient.Option
	}
	tests := []struct {
		name      string
		args      args
		wantCalls int64
	}{
		{name: "given Unavailable when an idempotent call fails then it is retried", args: args{code: codes.Unavailable}, wantCalls: 3},
		{name: "given ResourceExhausted when an idempotent call fails then it is retried", args: args{code: codes.ResourceExhausted}, wantCalls: 3},
		{name: "given Internal when an idempotent call fails then it is not retried", args: args{code: codes.Internal}, wantCalls: 1},
		{name: "given Unknown when an idempotent call fails then it is not retried", args: args{code: codes.Unknown}, wantCalls: 1},
		{name: "given InvalidArgument when an idempotent call fails then it is not retried", args: args{code: codes.InvalidArgument}, wantCalls: 1},
		{
			name:      "given WithRetryCodes(Internal) when an idempotent call fails with Internal then it is retried",
			args:      args{code: codes.Internal, opts: []grpcclient.Option{grpcclient.WithRetryCodes(codes.Internal)}},
			wantCalls: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := &fakeServer{fn: failN(10, tt.args.code)}
			conn := dial(t, srv, append([]grpcclient.Option{fastRetry, grpcclient.WithIdempotentMethods(unaryMethod)}, tt.args.opts...)...)

			err := unary(context.Background(), conn)

			assert.Equal(t, tt.args.code, status.Code(err))
			assert.Equal(t, tt.wantCalls, srv.calls.Load())
		})
	}
}

func TestWithRetry(t *testing.T) {
	t.Run("given server pushback when a call fails then the pushback replaces the backoff and a negative one stops retries", func(t *testing.T) {
		pushback := func(v string) func(context.Context, int64) error {
			return func(ctx context.Context, n int64) error {
				if n == 1 {
					_ = grpc.SetTrailer(ctx, metadata.Pairs("grpc-retry-pushback-ms", v))
					return status.Error(codes.Unavailable, "busy")
				}

				return nil
			}
		}

		srv := &fakeServer{fn: pushback("60")}
		conn := dial(t, srv, fastRetry, grpcclient.WithIdempotentMethods(unaryMethod))

		start := time.Now()
		assert.NoError(t, unary(context.Background(), conn))
		assert.GreaterOrEqual(t, time.Since(start), 60*time.Millisecond, "the server's pushback replaces the backoff")

		srv = &fakeServer{fn: pushback("-1")}
		conn = dial(t, srv, fastRetry, grpcclient.WithIdempotentMethods(unaryMethod))
		assert.Error(t, unary(context.Background(), conn))
		assert.EqualValues(t, 1, srv.calls.Load(), "a negative pushback means don't retry")
	})

	t.Run("given a budget of one when every attempt fails then two retries are made and the rest skipped", func(t *testing.T) {
		tt := titentest.New(t)
		srv := &fakeServer{fn: failN(100, codes.Unavailable)}
		conn := dial(t, srv, grpcclient.WithIdempotentMethods(unaryMethod), grpcclient.WithRetry(retry.Config{
			MaxAttempts: 5, BudgetMin: 1, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond,
		}))

		assert.Error(t, unary(context.Background(), conn))
		assert.EqualValues(t, 3, srv.calls.Load(), "1 call allows 1 + 20% retries: two, then the budget is spent")
		tt.Metric("titen.grpc.client.retry.attempts").Where("outcome", "budget_exhausted").HasCount(1)
	})

	t.Run("given a wait past the deadline when a call fails then it gives up at once", func(t *testing.T) {
		srv := &fakeServer{fn: failN(10, codes.Unavailable)}
		conn := dial(t, srv, grpcclient.WithIdempotentMethods(unaryMethod),
			grpcclient.WithRetry(retry.Config{BaseDelay: time.Second, MaxDelay: time.Second}), grpcclient.WithTimeout(0, 0))

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()

		_ = unary(ctx, conn)
		assert.LessOrEqual(t, srv.calls.Load(), int64(2))
	})
}

func TestWithoutRetry(t *testing.T) {
	t.Parallel()

	t.Run("given WithoutRetry when an idempotent call fails then it is sent once", func(t *testing.T) {
		t.Parallel()

		srv := &fakeServer{fn: failN(1, codes.Unavailable)}
		conn := dial(t, srv, grpcclient.WithoutRetry(), grpcclient.WithIdempotentMethods(unaryMethod))

		assert.Error(t, unary(context.Background(), conn))
		assert.EqualValues(t, 1, srv.calls.Load())
	})
}

func TestWithTimeout(t *testing.T) {
	t.Run("given a hanging first attempt when the attempt timeout fires then it is retried with resend_count", func(t *testing.T) {
		tt := titentest.New(t)
		srv := &fakeServer{fn: func(ctx context.Context, n int64) error {
			if n == 1 {
				return waitDone(ctx)
			}

			return nil
		}}
		conn := dial(t, srv, fastRetry, grpcclient.WithIdempotentMethods(unaryMethod),
			grpcclient.WithTimeout(250*time.Millisecond, 5*time.Second))

		assert.NoError(t, unary(context.Background(), conn))
		assert.EqualValues(t, 2, srv.calls.Load())

		assert.Eventually(t, func() bool { return len(tt.SpansNamed(unarySpan)) == 2 }, time.Second, time.Millisecond)
		spans := tt.SpansNamed(unarySpan)
		found := false
		for _, s := range spans {
			for _, a := range s.Attributes() {
				if string(a.Key) == "titen.grpc.client.resend_count" && a.Value.AsInt64() == 1 {
					found = true
				}
			}
		}
		assert.True(t, found, "the second attempt's span has titen.grpc.client.resend_count=1")
	})

	t.Run("given every attempt hanging when the total timeout fires then DeadlineExceeded returns without a retry", func(t *testing.T) {
		srv := &fakeServer{fn: func(ctx context.Context, _ int64) error { return waitDone(ctx) }}
		conn := dial(t, srv, fastRetry, grpcclient.WithIdempotentMethods(unaryMethod),
			grpcclient.WithTimeout(-1, 80*time.Millisecond))

		start := time.Now()
		err := unary(context.Background(), conn)
		assert.Equal(t, codes.DeadlineExceeded, status.Code(err))
		assert.Less(t, time.Since(start), time.Second)
		assert.EqualValues(t, 1, srv.calls.Load(), "the total deadline is the end: no retry")
	})

	t.Run("given a sooner caller deadline when it passes then the call stops", func(t *testing.T) {
		srv := &fakeServer{fn: func(ctx context.Context, _ int64) error { return waitDone(ctx) }}
		conn := dial(t, srv, grpcclient.WithIdempotentMethods(unaryMethod))

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()

		start := time.Now()
		assert.Equal(t, codes.DeadlineExceeded, status.Code(unary(ctx, conn)))
		assert.Less(t, time.Since(start), time.Second)
		assert.EqualValues(t, 1, srv.calls.Load(), "the caller's deadline is not an attempt timeout")
	})
}

func TestWithBreaker(t *testing.T) {
	t.Run("given failures when the breaker opens then it rejects fast and closes after good probes", func(t *testing.T) {
		tt := titentest.New(t)
		var healthy atomic.Bool
		srv := &fakeServer{fn: func(context.Context, int64) error {
			if healthy.Load() {
				return nil
			}

			return status.Error(codes.Unavailable, "down")
		}}
		conn := dial(t, srv, grpcclient.WithoutRetry(), grpcclient.WithBreaker(breaker.Config{
			MinRequests: 2, OpenTimeout: 50 * time.Millisecond, HalfOpenRequests: 1,
		}))

		for range 2 {
			assert.Error(t, unary(context.Background(), conn))
		}

		err := unary(context.Background(), conn)
		assert.ErrorIs(t, err, grpcclient.ErrCircuitOpen)
		assert.ErrorIs(t, err, breaker.ErrOpen)
		assert.Equal(t, codes.Unavailable, status.Code(err))
		assert.EqualValues(t, 2, srv.calls.Load(), "an open breaker doesn't send the call")
		tt.Metric("titen.grpc.client.breaker.rejections").HasCount(1)
		tt.Metric("titen.grpc.client.breaker.state").Where("server.address", "bufnet").Exists()

		healthy.Store(true)
		time.Sleep(60 * time.Millisecond)
		assert.NoError(t, unary(context.Background(), conn), "half-open: a probe goes through and closes it")
		assert.NoError(t, unary(context.Background(), conn))
	})

	t.Run("given caller-side codes when they repeat then the breaker stays closed", func(t *testing.T) {
		srv := &fakeServer{fn: failN(100, codes.InvalidArgument)}
		conn := dial(t, srv, grpcclient.WithoutRetry(), grpcclient.WithBreaker(breaker.Config{MinRequests: 2}))

		for range 5 {
			assert.Equal(t, codes.InvalidArgument, status.Code(unary(context.Background(), conn)))
		}

		assert.EqualValues(t, 5, srv.calls.Load())
	})

	t.Run("given callers that give up when their deadlines pass then the breaker stays closed", func(t *testing.T) {
		srv := &fakeServer{fn: func(ctx context.Context, _ int64) error { return waitDone(ctx) }}
		conn := dial(t, srv, grpcclient.WithoutRetry(), grpcclient.WithBreaker(breaker.Config{MinRequests: 2}))

		for range 3 {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			_ = unary(ctx, conn)
			cancel()
		}

		assert.EqualValues(t, 3, srv.calls.Load(), "callers that gave up say nothing about the downstream")
	})
}

func TestWithoutBreaker(t *testing.T) {
	t.Parallel()

	t.Run("given WithoutBreaker when calls keep failing then every call is sent", func(t *testing.T) {
		t.Parallel()

		srv := &fakeServer{fn: failN(100, codes.Unavailable)}
		conn := dial(t, srv, grpcclient.WithoutRetry(), grpcclient.WithoutBreaker())

		for range 30 {
			assert.NotErrorIs(t, unary(context.Background(), conn), grpcclient.ErrCircuitOpen)
		}
	})
}

func TestWithRateLimit(t *testing.T) {
	t.Run("given 20 rps with a burst of 1 when calls are made then they wait their turn", func(t *testing.T) {
		tt := titentest.New(t)
		srv := &fakeServer{}
		conn := dial(t, srv, grpcclient.WithRateLimit(20, 1))

		start := time.Now()
		for range 3 {
			assert.NoError(t, unary(context.Background(), conn))
		}

		assert.GreaterOrEqual(t, time.Since(start), 80*time.Millisecond, "20/s with a burst of 1: two waits of ~50ms")
		tt.Metric("titen.grpc.client.ratelimit.wait").Where("outcome", "ok").Exists()
	})

	t.Run("given an empty bucket when the deadline is near then the call fails with ResourceExhausted", func(t *testing.T) {
		conn := dial(t, &fakeServer{}, grpcclient.WithRateLimit(0.1, 1))
		assert.NoError(t, unary(context.Background(), conn))

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		err := unary(ctx, conn)
		assert.ErrorIs(t, err, grpcclient.ErrRateLimited)
		assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	})
}

func TestWithRateLimiter(t *testing.T) {
	t.Run("given a failing limiter when calls are made then it fails open, and fails closed when asked", func(t *testing.T) {
		tt := titentest.New(t)
		srv := &fakeServer{}

		broken := ratelimitmock.NewLimiter(t)
		broken.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, assert.AnError).Times(2)
		open := dial(t, srv, grpcclient.WithRateLimiter(broken))
		assert.NoError(t, unary(context.Background(), open), "fails open by default")
		tt.Metric("titen.grpc.client.ratelimit.errors").Where("outcome", "fail_open").HasCount(1)

		closed := dial(t, srv, grpcclient.WithRateLimiter(broken), grpcclient.WithRateLimitFailClosed())
		err := unary(context.Background(), closed)
		assert.ErrorIs(t, err, grpcclient.ErrRateLimited)
		assert.Equal(t, codes.ResourceExhausted, status.Code(err))
		assert.EqualValues(t, 1, srv.calls.Load())
	})
}

func TestWithRateLimitKey(t *testing.T) {
	t.Parallel()

	t.Run("given the default and a custom key when calls are made then the limiter is asked for each", func(t *testing.T) {
		t.Parallel()

		lim := ratelimitmock.NewLimiter(t)
		lim.EXPECT().Allow(mock.Anything, "passthrough:///bufnet").Return(ratelimit.Result{Allowed: true}, nil).Once()
		lim.EXPECT().Allow(mock.Anything, "tenant|"+unaryMethod).Return(ratelimit.Result{Allowed: true}, nil).Once()

		conn := dial(t, &fakeServer{}, grpcclient.WithRateLimiter(lim))
		assert.NoError(t, unary(context.Background(), conn))

		conn = dial(t, &fakeServer{}, grpcclient.WithRateLimiter(lim),
			grpcclient.WithRateLimitKey(func(_ context.Context, method string) string { return "tenant|" + method }))
		assert.NoError(t, unary(context.Background(), conn))
	})
}

func TestNew(t *testing.T) {
	t.Run("given a request ID in the context when calls are made then it is forwarded unless set or turned off", func(t *testing.T) {
		srv := &fakeServer{}
		conn := dial(t, srv)
		ctx := titen.WithRequestID(context.Background(), "req-1")

		assert.NoError(t, unary(ctx, conn))
		assert.Equal(t, []string{"req-1"}, srv.md(0).Get("x-request-id"))

		assert.NoError(t, unary(metadata.AppendToOutgoingContext(ctx, "x-request-id", "mine"), conn))
		assert.Equal(t, []string{"mine"}, srv.md(1).Get("x-request-id"), "a caller-set ID wins")

		off := dial(t, srv, grpcclient.WithoutRequestIDForwarding())
		assert.NoError(t, unary(ctx, off))
		assert.Empty(t, srv.md(2).Get("x-request-id"))
	})

	t.Run("given a downstream answering titen-trace-keep when called then the caller's trace is kept", func(t *testing.T) {
		prevTP, prevMP, prevProp := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
		tel, err := titen.Setup(context.Background(), titen.WithoutExporters(), titen.WithoutRuntimeMetrics(),
			titen.WithLogWriter(io.Discard))
		assert.NoError(t, err)
		t.Cleanup(func() {
			_ = tel.Shutdown(context.Background())
			otel.SetTracerProvider(prevTP)
			otel.SetMeterProvider(prevMP)
			otel.SetTextMapPropagator(prevProp)
		})

		keep := dial(t, &fakeServer{fn: func(ctx context.Context, _ int64) error {
			return grpc.SetTrailer(ctx, metadata.Pairs("titen-trace-keep", "1"))
		}})
		plain := dial(t, &fakeServer{})

		run := func(conn *grpcclient.Conn) bool {
			ctx, span := otel.Tracer("test").Start(context.Background(), "caller")
			defer span.End()

			assert.False(t, titen.TraceKept(ctx))
			assert.NoError(t, unary(ctx, conn))

			return titen.TraceKept(ctx)
		}

		assert.True(t, run(keep), "a titen-trace-keep trailer keeps the caller's trace")
		assert.False(t, run(plain))
	})

	t.Run("given a named connection when called then the span and metric carry the name and target host", func(t *testing.T) {
		tt := titentest.New(t)
		conn := dial(t, &fakeServer{}, grpcclient.WithName("tests"))

		ctx, parent := otel.Tracer("test").Start(context.Background(), "caller")
		assert.NoError(t, unary(ctx, conn))
		parent.End()

		tt.Span(unarySpan).HasKind(trace.SpanKindClient).
			HasAttr("service.peer.name", "tests").
			HasAttr("server.address", "bufnet").
			HasAttr("rpc.method", "grpc.testing.TestService/UnaryCall").
			ChildOf(tt.Span("caller"))

		tt.Metric("rpc.client.call.duration").Where("service.peer.name", "tests").Where("server.address", "bufnet").Exists()
		tt.Logs().Line("grpc call")
	})

	t.Run("given a call failing with Internal when logged then the error line has the code, name and method", func(t *testing.T) {
		tt := titentest.New(t)
		conn := dial(t, &fakeServer{fn: failN(1, codes.Internal)}, grpcclient.WithName("tests"))

		assert.Error(t, unary(context.Background(), conn))
		line := tt.Logs().Line("grpc call failed")
		assert.Equal(t, "error", line["level"])
		assert.Equal(t, "INTERNAL", line["grpc_code"])
		assert.Equal(t, "tests", line["service_peer_name"])
		assert.Equal(t, "grpc.testing.TestService/UnaryCall", line["rpc_method"])
	})

	t.Run("given no WithInsecure when a plaintext server is called then the TLS handshake fails", func(t *testing.T) {
		lis := bufconn.Listen(1 << 20)
		gs := grpc.NewServer()
		grpc_testing.RegisterTestServiceServer(gs, &fakeServer{})
		go func() { _ = gs.Serve(lis) }()
		t.Cleanup(gs.Stop)

		dialer := grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) })
		conn, err := grpcclient.New("passthrough:///bufnet", grpcclient.WithDialOption(dialer), grpcclient.WithoutRetry())
		assert.NoError(t, err)
		t.Cleanup(func() { _ = grpcclient.Shutdown(context.Background(), conn) })

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		err = unary(ctx, conn)
		assert.Equal(t, codes.Unavailable, status.Code(err), "without WithInsecure the client speaks TLS, which a plaintext server refuses")
	})
}

func TestConn_NewStream(t *testing.T) {
	t.Parallel()

	t.Run("given a server stream when read to the end then it is no longer in flight", func(t *testing.T) {
		t.Parallel()

		srv := &fakeServer{}
		conn := dial(t, srv)

		st, err := grpc_testing.NewTestServiceClient(conn).StreamingOutputCall(context.Background(),
			&grpc_testing.StreamingOutputCallRequest{})
		assert.NoError(t, err)

		n := 0
		for {
			if _, err := st.Recv(); err != nil {
				assert.ErrorIs(t, err, io.EOF)
				break
			}
			n++
		}

		assert.Equal(t, 3, n)
		assert.NoError(t, grpcclient.Shutdown(context.Background(), conn), "a finished stream is no longer in flight")
	})

	t.Run("given streams ending Unavailable when they repeat then the breaker opens", func(t *testing.T) {
		t.Parallel()

		srv := &fakeServer{stream: func(int64, func() error) error { return status.Error(codes.Unavailable, "down") }}
		conn := dial(t, srv, grpcclient.WithBreaker(breaker.Config{MinRequests: 2, OpenTimeout: time.Minute}))
		client := grpc_testing.NewTestServiceClient(conn)

		for range 2 {
			st, err := client.StreamingOutputCall(context.Background(), &grpc_testing.StreamingOutputCallRequest{})
			assert.NoError(t, err)
			_, err = st.Recv()
			assert.Equal(t, codes.Unavailable, status.Code(err))
		}

		_, err := client.StreamingOutputCall(context.Background(), &grpc_testing.StreamingOutputCallRequest{})
		assert.ErrorIs(t, err, grpcclient.ErrCircuitOpen)
	})

	t.Run("given a cancelled stream context when shutting down then the stream is not in flight", func(t *testing.T) {
		t.Parallel()

		srv := &fakeServer{stream: func(_ int64, send func() error) error {
			_ = send()
			time.Sleep(time.Second)
			return nil
		}}
		conn := dial(t, srv)

		ctx, cancel := context.WithCancel(context.Background())
		_, err := grpc_testing.NewTestServiceClient(conn).StreamingOutputCall(ctx, &grpc_testing.StreamingOutputCallRequest{})
		assert.NoError(t, err)
		cancel()

		sctx, scancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer scancel()
		assert.NoError(t, grpcclient.Shutdown(sctx, conn), "cancelling the context ends the stream for Shutdown")
	})
}

func TestShutdown(t *testing.T) {
	t.Parallel()

	t.Run("given a call in flight when the shutdown timeout passes then it reports the call, and later calls fail closed", func(t *testing.T) {
		t.Parallel()

		release := make(chan struct{})
		srv := &fakeServer{fn: func(context.Context, int64) error { <-release; return nil }}
		conn := dial(t, srv, grpcclient.WithShutdownTimeout(50*time.Millisecond))

		done := make(chan error, 1)
		go func() { done <- unary(context.Background(), conn) }()
		assert.Eventually(t, func() bool { return srv.calls.Load() == 1 }, time.Second, time.Millisecond)

		err := grpcclient.Shutdown(context.Background(), conn)
		assert.ErrorContains(t, err, "1 calls still in flight")
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		close(release)
		<-done

		err = unary(context.Background(), conn)
		assert.ErrorIs(t, err, grpcclient.ErrClientClosed)
		assert.Equal(t, codes.Canceled, status.Code(err))
		assert.NoError(t, grpcclient.Shutdown(context.Background(), conn), "idempotent")
		assert.NoError(t, grpcclient.Shutdown(context.Background(), nil))
	})

	t.Run("given no call in flight when shutting down then it returns nil", func(t *testing.T) {
		t.Parallel()

		conn := dial(t, &fakeServer{})
		assert.NoError(t, unary(context.Background(), conn))
		assert.NoError(t, grpcclient.Shutdown(context.Background(), conn))
	})
}

func TestConn_ClientConn(t *testing.T) {
	t.Parallel()

	t.Run("given a connection when the escape hatches are used then the target, conn and caller interceptors work", func(t *testing.T) {
		t.Parallel()

		conn := dial(t, &fakeServer{})
		assert.Equal(t, "passthrough:///bufnet", conn.Target())
		assert.NotNil(t, conn.ClientConn())

		var calls []string
		in := func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, inv grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			calls = append(calls, method)
			return inv(ctx, method, req, reply, cc, opts...)
		}

		srv := &fakeServer{fn: failN(1, codes.Unavailable)}
		conn = dial(t, srv, fastRetry, grpcclient.WithIdempotentMethods(unaryMethod), grpcclient.WithUnaryInterceptor(in))
		assert.NoError(t, unary(context.Background(), conn))
		assert.Len(t, calls, 2, "caller interceptors run once per attempt, inside titen's")
	})
}

// waitDone blocks until the call's context ends and answers with its status. Answering OK instead would race the
// client: the server sees the same propagated deadline, so its reply can beat the client's own timeout.
func waitDone(ctx context.Context) error {
	<-ctx.Done()
	return status.FromContextError(ctx.Err()).Err()
}
