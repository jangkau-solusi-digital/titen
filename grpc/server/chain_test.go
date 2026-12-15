// No t.Parallel: titentest swaps the global telemetry providers and logger.
package grpcserver_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/jangkau-solusi-digital/titen"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/grpc/server/internal/mocks/ratelimitmock"
	"github.com/jangkau-solusi-digital/titen/internal/grpcx"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestChain_Unary(t *testing.T) {
	type args struct {
		err error
	}
	tests := []struct {
		name      string
		args      args
		wantCode  codes.Code
		wantLevel string
		wantKeep  []string
	}{
		{
			name: "given a NotFound status when returned then the line is warn and the trace is not kept",
			args: args{err: status.Error(codes.NotFound, "no such order")}, wantCode: codes.NotFound, wantLevel: "warn",
		},
		{
			name: "given an Internal status when returned then the line is error and the trace is kept",
			args: args{err: status.Error(codes.Internal, "db down")}, wantCode: codes.Internal, wantLevel: "error", wantKeep: []string{"1"},
		},
		{
			name: "given a plain error when returned then it becomes Internal and the trace is kept",
			args: args{err: assert.AnError}, wantCode: codes.Internal, wantLevel: "error", wantKeep: []string{"1"},
		},
		{
			name: "given context.DeadlineExceeded when returned then it becomes DeadlineExceeded and the trace is kept",
			args: args{err: context.DeadlineExceeded}, wantCode: codes.DeadlineExceeded, wantLevel: "error", wantKeep: []string{"1"},
		},
		{
			name: "given context.Canceled when returned then it becomes Canceled and the line is warn",
			args: args{err: context.Canceled}, wantCode: codes.Canceled, wantLevel: "warn",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			conn := startBuf(t, newServer(), &echoService{unary: func(context.Context, *structpb.Struct) (*structpb.Struct, error) {
				return nil, tt.args.err
			}})
			var trailer metadata.MD

			_, err := echo(testCtx(t), conn, nil, grpc.Trailer(&trailer))

			line := tel.Logs().Line("rpc")
			assert.Equal(t, tt.wantCode, status.Code(err))
			assert.Equal(t, tt.wantLevel, line["level"])
			assert.Equal(t, grpcx.CodeName(tt.wantCode), line["grpc_code"])
			assert.NotEmpty(t, line["error"])
			assert.Equal(t, tt.wantKeep, trailer.Get(grpcserver.KeepMetadata))
		})
	}

	t.Run("given an incoming request ID when a unary call is served then the span, log line and metric carry it", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(), &echoService{unary: func(ctx context.Context, in *structpb.Struct) (*structpb.Struct, error) {
			log.Add(ctx, log.Str("order_id", "o_1"))
			assert.Equal(t, "req-1", grpcserver.RequestID(ctx))
			assert.Equal(t, "req-1", titen.RequestID(ctx))
			assert.NotEmpty(t, grpcserver.ClientIP(ctx))

			return in, nil
		}})

		var header metadata.MD
		ctx := metadata.AppendToOutgoingContext(testCtx(t), "x-request-id", "req-1")
		_, err := echo(ctx, conn, map[string]any{"a": 1}, grpc.Header(&header))
		assert.NoError(t, err)

		assert.Equal(t, []string{"req-1"}, header.Get(grpcserver.RequestIDMetadata), "a valid incoming ID is echoed")

		line := tt.Logs().Line("rpc")
		assert.Len(t, line["trace_id"], 32)
		assert.Equal(t, []string{line["trace_id"].(string)}, header.Get(grpcserver.TraceIDMetadata),
			"the trace ID in the header is the one on the log line")
		assert.Equal(t, "info", line["level"])
		assert.Equal(t, "titen.test.Echo", line["rpc_service"])
		assert.Equal(t, "titen.test.Echo/Echo", line["rpc_method"])
		assert.Equal(t, "OK", line["grpc_code"])
		assert.Equal(t, "req-1", line["request_id"])
		assert.Equal(t, "o_1", line["order_id"], "log.Add fields land on the line")
		assert.Contains(t, line, "duration_ms")
		assert.Contains(t, line, "client_ip")
		assert.NotContains(t, line, "request_message", "payload logging is off outside dev mode")

		assert.Eventually(t, func() bool { return len(tt.SpansNamed("titen.test.Echo/Echo")) == 1 }, time.Second, 5*time.Millisecond)
		tt.Span("titen.test.Echo/Echo").
			HasKind(trace.SpanKindServer).
			HasAttr("rpc.method", "titen.test.Echo/Echo").
			HasAttr(grpcserver.RequestIDAttr, "req-1")

		tt.Metric("rpc.server.call.duration").Where("rpc.response.status_code", "OK").Exists()
	})

	t.Run("given an invalid request ID when a unary call is served then the generator replaces it", func(t *testing.T) {
		titentest.New(t)
		conn := startBuf(t, newServer(grpcserver.WithRequestIDGenerator(func() string { return "gen-1" })), nil)

		var header metadata.MD
		ctx := metadata.AppendToOutgoingContext(testCtx(t), "x-request-id", "bad id!")
		_, err := echo(ctx, conn, nil, grpc.Header(&header))
		assert.NoError(t, err)
		assert.Equal(t, []string{"gen-1"}, header.Get(grpcserver.RequestIDMetadata))
	})

	t.Run("given a panicking handler when a unary call is served then the caller gets Internal without the panic value", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(), &echoService{unary: func(context.Context, *structpb.Struct) (*structpb.Struct, error) {
			panic("card 4111 exploded")
		}})

		_, err := echo(testCtx(t), conn, nil)
		assert.Equal(t, codes.Internal, status.Code(err))
		assert.Equal(t, "internal error", status.Convert(err).Message(), "the panic value never reaches the caller")

		tt.Logs().Has("message", "panic recovered")
		assert.Equal(t, "INTERNAL", tt.Logs().Line("rpc")["grpc_code"])

		assert.Eventually(t, func() bool { return len(tt.SpansNamed("titen.test.Echo/Echo")) == 1 }, time.Second, 5*time.Millisecond)
		tt.Span("titen.test.Echo/Echo").IsError(true).HasEvent("exception")
	})
}

func TestChain_Deadline(t *testing.T) {
	t.Run("given a 50ms request timeout when the handler waits then DeadlineExceeded is returned and counted", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(grpcserver.WithRequestTimeout(50*time.Millisecond)),
			&echoService{unary: func(ctx context.Context, _ *structpb.Struct) (*structpb.Struct, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}})

		_, err := echo(testCtx(t), conn, nil)
		assert.Equal(t, codes.DeadlineExceeded, status.Code(err))
		tt.Metric("titen.grpc.server.rejected").Where("titen.reason", "timeout").HasCount(1)
	})

	t.Run("given no caller deadline or a sooner one when a unary call is served then 10s or the caller's applies", func(t *testing.T) {
		titentest.New(t)

		var got time.Duration
		conn := startBuf(t, newServer(), &echoService{unary: func(ctx context.Context, in *structpb.Struct) (*structpb.Struct, error) {
			dl, ok := ctx.Deadline()
			assert.True(t, ok, "unary calls always get a deadline")
			got = time.Until(dl)

			return in, nil
		}})

		_, err := echo(context.Background(), conn, nil)
		assert.NoError(t, err)
		assert.InDelta(t, 10*time.Second, got, float64(time.Second), "10s when the caller sent none")

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err = echo(ctx, conn, nil)
		assert.NoError(t, err)
		assert.InDelta(t, 2*time.Second, got, float64(time.Second), "a sooner caller deadline wins")
	})
}

func TestChain_Stream(t *testing.T) {
	t.Run("given a stream when two messages go in and one out then it has no deadline and the line counts both ways", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(), &echoService{stream: func(stream grpc.ServerStream) error {
			_, ok := stream.Context().Deadline()
			assert.False(t, ok, "streams get no server deadline")
			assert.NotEmpty(t, grpcserver.RequestID(stream.Context()))

			for range 2 {
				in := new(structpb.Struct)
				if err := stream.RecvMsg(in); err != nil {
					return err
				}
			}

			return stream.SendMsg(&structpb.Struct{})
		}})

		cs, err := conn.NewStream(context.Background(), &echoDesc.Streams[0], streamMethod)
		assert.NoError(t, err)
		assert.NoError(t, cs.SendMsg(&structpb.Struct{}))
		assert.NoError(t, cs.SendMsg(&structpb.Struct{}))
		assert.NoError(t, cs.CloseSend())
		assert.NoError(t, cs.RecvMsg(new(structpb.Struct)))

		assert.Eventually(t, func() bool {
			for _, l := range tt.Logs().Lines() {
				if l["message"] == "rpc" {
					return true
				}
			}
			return false
		}, time.Second, 5*time.Millisecond)

		line := tt.Logs().Line("rpc")
		assert.Equal(t, "titen.test.Echo/Stream", line["rpc_method"])
		assert.InDelta(t, 2, line["messages_received"], 0)
		assert.InDelta(t, 1, line["messages_sent"], 0)
	})
}

func TestChain_LimitInFlight(t *testing.T) {
	t.Run("given every slot busy when another call arrives then it is shed with Unavailable but health checks pass", func(t *testing.T) {
		tt := titentest.New(t)

		release := make(chan struct{})
		entered := make(chan struct{}, 1)
		conn := startBuf(t, newServer(grpcserver.WithMaxInFlight(1)),
			&echoService{unary: func(_ context.Context, in *structpb.Struct) (*structpb.Struct, error) {
				entered <- struct{}{}
				<-release
				return in, nil
			}})

		var wg sync.WaitGroup
		wg.Go(func() { _, _ = echo(testCtx(t), conn, nil) })
		<-entered

		_, err := echo(testCtx(t), conn, nil)
		close(release)
		wg.Wait()

		assert.Equal(t, codes.Unavailable, status.Code(err))
		assertRetryInfo(t, err, time.Second)
		tt.Metric("titen.grpc.server.rejected").Where("titen.reason", "overloaded").HasCount(1)

		_, err = healthCheck(testCtx(t), conn, "")
		assert.NoError(t, err, "health checks are never shed")
	})
}

func TestChain_RateLimit(t *testing.T) {
	t.Run("given a burst of 1 when two calls arrive then the second gets ResourceExhausted with RetryInfo", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(grpcserver.WithRateLimit(1, 1)), nil)

		_, err := echo(testCtx(t), conn, nil)
		assert.NoError(t, err)

		_, err = echo(testCtx(t), conn, nil)
		assert.Equal(t, codes.ResourceExhausted, status.Code(err))
		assertRetryInfo(t, err, 0)
		tt.Metric("titen.grpc.server.rejected").Where("titen.reason", "rate_limit").HasCount(1)
	})

	t.Run("given a failing limiter when calls arrive then it fails open, fails closed when asked, and an empty key exempts", func(t *testing.T) {
		tt := titentest.New(t)
		broken := ratelimitmock.NewLimiter(t)
		broken.EXPECT().Allow(mock.Anything, mock.Anything).Return(ratelimit.Result{}, assert.AnError).Times(2)

		open := startBuf(t, newServer(grpcserver.WithRateLimiter(broken)), nil)
		_, err := echo(testCtx(t), open, nil)
		assert.NoError(t, err, "a failing limiter fails open by default")
		assert.Contains(t, tt.Logs().Line("rpc"), "rate_limit_error")

		closed := startBuf(t, newServer(grpcserver.WithRateLimiter(broken), grpcserver.WithRateLimitFailClosed()), nil)
		_, err = echo(testCtx(t), closed, nil)
		assert.Equal(t, codes.Unavailable, status.Code(err))

		exempt := startBuf(t, newServer(grpcserver.WithRateLimiter(broken), grpcserver.WithRateLimitFailClosed(),
			grpcserver.WithRateLimitKey(func(context.Context, string) string { return "" })), nil)
		_, err = echo(testCtx(t), exempt, nil)
		assert.NoError(t, err, `an empty key exempts the call`)

		tt.Metric("titen.ratelimit.errors").Where("titen.fail_mode", "closed").HasCount(1)
	})
}

func TestWithUnaryInterceptor(t *testing.T) {
	t.Run("given a user interceptor when a call is served then it sees the request ID", func(t *testing.T) {
		titentest.New(t)

		var sawID string
		conn := startBuf(t, newServer(grpcserver.WithUnaryInterceptor(
			func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
				sawID = grpcserver.RequestID(ctx)
				return h(ctx, req)
			})), nil)

		_, err := echo(testCtx(t), conn, nil)
		assert.NoError(t, err)
		assert.NotEmpty(t, sawID, "user interceptors see the request ID")
	})

	t.Run("given a panicking user interceptor when a call is served then the caller gets Internal", func(t *testing.T) {
		titentest.New(t)
		conn := startBuf(t, newServer(grpcserver.WithUnaryInterceptor(
			func(context.Context, any, *grpc.UnaryServerInfo, grpc.UnaryHandler) (any, error) { panic("auth bug") })), nil)

		_, err := echo(testCtx(t), conn, nil)
		assert.Equal(t, codes.Internal, status.Code(err))
	})
}

func assertRetryInfo(t *testing.T, err error, wantAtLeast time.Duration) {
	t.Helper()

	for _, d := range status.Convert(err).Details() {
		if ri, ok := d.(*errdetails.RetryInfo); ok {
			assert.GreaterOrEqual(t, ri.GetRetryDelay().AsDuration(), wantAtLeast)
			return
		}
	}

	t.Errorf("no RetryInfo detail on %v", err)
}

func TestServer_RegisterService(t *testing.T) {
	t.Run("given made-up methods when they are called then they add no span or metric series", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(), nil)

		in, err := structpb.NewStruct(nil)
		assert.NoError(t, err)

		for _, method := range []string{"/scan.Probe/One", "/titen.test.Echo/Nope"} {
			err := conn.Invoke(testCtx(t), method, in, new(structpb.Struct))
			assert.Equal(t, codes.Unimplemented, status.Code(err))
		}

		_, err = echo(testCtx(t), conn, nil)
		assert.NoError(t, err)

		assert.Eventually(t, func() bool { return len(tt.SpansNamed("titen.test.Echo/Echo")) == 1 }, time.Second, 5*time.Millisecond)

		points := tt.Metric("rpc.server.call.duration").Points()
		assert.Len(t, points, 1, "only the implemented method has a series")
		assert.Equal(t, "titen.test.Echo/Echo", points[0].Attrs["rpc.method"])
		assert.Len(t, tt.Spans(), 1)
	})
}
