package grpcclient_test

import (
	"context"
	"net"
	"testing"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/test/bufconn"

	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
)

// BenchmarkUnary compares a plain grpc-go client with titen's chain, both over an in-memory connection with the
// OTel globals left as no-ops: what's left is the cost of the chain itself.
//
//   - Plain: grpc.NewClient, no interceptors or stats handler.
//   - OTel: grpc.NewClient with otelgrpc's client stats handler only.
//   - Titen: grpcclient.New with every default (retry, breaker, request ID, otelgrpc, the call log line).
func BenchmarkUnary(b *testing.B) {
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	grpc_testing.RegisterTestServiceServer(gs, &fakeServer{})
	go func() { _ = gs.Serve(lis) }()
	b.Cleanup(gs.Stop)

	dialer := grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) })

	plain, err := grpc.NewClient("passthrough:///bench", dialer, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = plain.Close() })

	otelOnly, err := grpc.NewClient("passthrough:///bench", dialer, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = otelOnly.Close() })

	titen, err := grpcclient.New("passthrough:///bench", grpcclient.WithInsecure(), grpcclient.WithDialOption(dialer))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = grpcclient.Shutdown(context.Background(), titen) })

	for _, bc := range []struct {
		conn grpc.ClientConnInterface
		name string
	}{{plain, "Plain"}, {otelOnly, "OTel"}, {titen, "Titen"}} {
		b.Run(bc.name, func(b *testing.B) {
			c := grpc_testing.NewTestServiceClient(bc.conn)
			ctx := context.Background()
			b.ReportAllocs()

			for b.Loop() {
				if _, err := c.UnaryCall(ctx, &grpc_testing.SimpleRequest{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
