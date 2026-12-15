package grpcclient_test

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"google.golang.org/grpc"
	"google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

const (
	unaryMethod  = "/grpc.testing.TestService/UnaryCall"
	unarySpan    = "grpc.testing.TestService/UnaryCall"
	streamMethod = "/grpc.testing.TestService/StreamingOutputCall"
)

// fastRetry keeps the default policy but shrinks the backoff so tests run quickly.
var fastRetry = grpcclient.WithRetry(retry.Config{BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond})

// fakeServer answers UnaryCall with fn, given the 1-based call number, and records each call's metadata.
type fakeServer struct {
	grpc_testing.UnimplementedTestServiceServer
	fn     func(ctx context.Context, n int64) error
	stream func(n int64, send func() error) error
	mds    []metadata.MD
	calls  atomic.Int64
	mu     sync.Mutex
}

func (s *fakeServer) UnaryCall(ctx context.Context, _ *grpc_testing.SimpleRequest) (*grpc_testing.SimpleResponse, error) {
	n := s.calls.Add(1)

	md, _ := metadata.FromIncomingContext(ctx)
	s.mu.Lock()
	s.mds = append(s.mds, md)
	s.mu.Unlock()

	if s.fn != nil {
		if err := s.fn(ctx, n); err != nil {
			return nil, err
		}
	}

	return &grpc_testing.SimpleResponse{}, nil
}

func (s *fakeServer) StreamingOutputCall(
	_ *grpc_testing.StreamingOutputCallRequest, ss grpc.ServerStreamingServer[grpc_testing.StreamingOutputCallResponse],
) error {
	n := s.calls.Add(1)
	send := func() error { return ss.Send(&grpc_testing.StreamingOutputCallResponse{}) }

	if s.stream != nil {
		return s.stream(n, send)
	}

	for range 3 {
		if err := send(); err != nil {
			return err
		}
	}

	return nil
}

// md returns the metadata of call i (0-based).
func (s *fakeServer) md(i int) metadata.MD {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.mds[i]
}

// dial starts srv on an in-memory listener and returns a titen client for it (target host "bufnet").
func dial(t *testing.T, srv *fakeServer, opts ...grpcclient.Option) *grpcclient.Conn {
	t.Helper()

	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	grpc_testing.RegisterTestServiceServer(gs, srv)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)

	dialer := grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) })
	conn, err := grpcclient.New("passthrough:///bufnet", append([]grpcclient.Option{
		grpcclient.WithInsecure(), grpcclient.WithDialOption(dialer),
	}, opts...)...)
	assert.NoError(t, err)
	t.Cleanup(func() { _ = grpcclient.Shutdown(context.Background(), conn) })

	return conn
}

// unary makes one UnaryCall on conn.
func unary(ctx context.Context, conn *grpcclient.Conn) error {
	_, err := grpc_testing.NewTestServiceClient(conn).UnaryCall(ctx, &grpc_testing.SimpleRequest{})
	return err
}
