package grpcserver_test

import (
	"context"
	"io"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/jangkau-solusi-digital/titen"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/log"
)

// BenchmarkUnary compares a bare grpc.Server with titen's (otelgrpc span + metrics, request ID, canonical log line,
// recovery, deadline, bulkhead) under titen.Setup's default tail sampling, logging to io.Discard, both over an
// in-memory connection; "titen+payloadlog" adds payload logging.
func BenchmarkUnary(b *testing.B) {
	tel, err := titen.Setup(context.Background(), titen.WithoutExporters(), titen.WithoutRuntimeMetrics(),
		titen.WithLogWriter(io.Discard))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = tel.Shutdown(context.Background()) })

	svc := &echoService{unary: func(ctx context.Context, in *structpb.Struct) (*structpb.Struct, error) {
		log.Add(ctx, log.Str("order_id", "o_1"))
		return in, nil
	}}

	for _, bc := range []struct {
		srv  grpc.ServiceRegistrar
		name string
	}{
		{grpc.NewServer(), "bare"},
		{grpcserver.New(grpcserver.WithoutAdmin(), grpcserver.WithoutPayloadLogging()), "titen"},
		{grpcserver.New(grpcserver.WithoutAdmin(), grpcserver.WithPayloadLogging(grpcserver.PayloadLogConfig{})), "titen+payloadlog"},
	} {
		conn := benchConn(b, bc.srv, svc) // once: the sub-benchmark function runs several times
		b.Run(bc.name, func(b *testing.B) {
			in, _ := structpb.NewStruct(map[string]any{"id": "o_1"})
			ctx := context.Background()

			b.ReportAllocs()
			for b.Loop() {
				if err := conn.Invoke(ctx, echoMethod, in, new(structpb.Struct)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// benchConn serves srv (a *grpc.Server or a *grpcserver.Server) on an in-memory listener.
func benchConn(b *testing.B, srv grpc.ServiceRegistrar, svc *echoService) *grpc.ClientConn {
	b.Helper()

	srv.RegisterService(&echoDesc, svc)

	gs, ok := srv.(*grpc.Server)
	if !ok {
		gs = srv.(*grpcserver.Server).GRPCServer()
	}

	lis := bufconn.Listen(1 << 20)
	go func() { _ = gs.Serve(lis) }()
	b.Cleanup(gs.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = conn.Close() })

	return conn
}
