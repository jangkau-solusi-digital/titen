package grpcserver_test

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"

	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
)

// Real listeners use ports 18870–18889.

const (
	echoMethod   = "/titen.test.Echo/Echo"
	streamMethod = "/titen.test.Echo/Stream"
)

// echoHandler answers the unary Echo call; nil echoes the request.
type echoHandler func(ctx context.Context, in *structpb.Struct) (*structpb.Struct, error)

// streamHandler serves the bidi Stream call; nil echoes every message.
type streamHandler func(stream grpc.ServerStream) error

// echoService is a hand-written service on structpb.Struct, so tests need no generated code.
type echoService struct {
	unary  echoHandler
	stream streamHandler
}

// echoDesc describes echoService for grpc.ServiceRegistrar.
var echoDesc = grpc.ServiceDesc{
	ServiceName: "titen.test.Echo",
	HandlerType: (*any)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Echo",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(structpb.Struct)
			if err := dec(in); err != nil {
				return nil, err
			}

			h := func(ctx context.Context, req any) (any, error) {
				return srv.(*echoService).echo(ctx, req.(*structpb.Struct))
			}
			if interceptor == nil {
				return h(ctx, in)
			}

			return interceptor(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: echoMethod}, h)
		},
	}},
	Streams: []grpc.StreamDesc{{
		StreamName:    "Stream",
		ServerStreams: true,
		ClientStreams: true,
		Handler: func(srv any, stream grpc.ServerStream) error {
			return srv.(*echoService).serveStream(stream)
		},
	}},
}

func (e *echoService) echo(ctx context.Context, in *structpb.Struct) (*structpb.Struct, error) {
	if e.unary != nil {
		return e.unary(ctx, in)
	}

	return in, nil
}

func (e *echoService) serveStream(stream grpc.ServerStream) error {
	if e.stream != nil {
		return e.stream(stream)
	}

	for {
		in := new(structpb.Struct)
		err := stream.RecvMsg(in)
		if errors.Is(err, io.EOF) {
			return nil // the client is done
		}

		if err != nil {
			return err
		}

		if err := stream.SendMsg(in); err != nil {
			return err
		}
	}
}

// startBuf serves s over an in-memory listener and returns a client connection to it.
func startBuf(t *testing.T, s *grpcserver.Server, svc *echoService) *grpc.ClientConn {
	t.Helper()

	if svc == nil {
		svc = &echoService{}
	}
	s.RegisterService(&echoDesc, svc)

	lis := bufconn.Listen(1 << 20)
	go func() { _ = s.GRPCServer().Serve(lis) }()
	t.Cleanup(s.GRPCServer().Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	assert.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// newServer is New without the admin server, for tests that don't listen on a real port.
func newServer(opts ...grpcserver.Option) *grpcserver.Server {
	return grpcserver.New(append([]grpcserver.Option{grpcserver.WithoutAdmin()}, opts...)...)
}

func echo(ctx context.Context, conn *grpc.ClientConn, fields map[string]any, opts ...grpc.CallOption) (*structpb.Struct, error) {
	in, err := structpb.NewStruct(fields)
	if err != nil {
		return nil, err
	}

	out := new(structpb.Struct)
	err = conn.Invoke(ctx, echoMethod, in, out, opts...)

	return out, err
}

func testCtx(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	return ctx
}
