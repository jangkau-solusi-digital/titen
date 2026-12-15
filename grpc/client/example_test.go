package grpcclient_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"time"

	"google.golang.org/grpc"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/test/bufconn"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// exampleServer starts an in-memory TestService and returns a dial option that reaches it.
func exampleServer() (grpcclient.Option, func()) {
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	grpc_testing.RegisterTestServiceServer(gs, &fakeServer{})
	go func() { _ = gs.Serve(lis) }()

	dialer := grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	})

	return grpcclient.WithDialOption(dialer), gs.Stop
}

// A complete program: telemetry first, then one named connection per downstream, reused for every call.
func Example() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "orders health check failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	//nolint:contextcheck // builds a connection; every call takes its own context
	conn, err := grpcclient.New("dns:///orders-headless.default.svc.cluster.local:50051",
		grpcclient.WithName("orders"),
		grpcclient.WithInsecure(), // in-cluster plaintext; the default is TLS
	)
	if err != nil {
		return errs.Wrap(err, "dial orders")
	}
	defer func() { _ = grpcclient.Shutdown(context.WithoutCancel(ctx), conn) }()

	health := healthpb.NewHealthClient(conn) // generated clients take the *Conn as is

	res, err := health.Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		return errs.Wrap(err, "check orders health")
	}

	log.Info(ctx, "orders health", log.Str("status", res.GetStatus().String()))

	return nil
}

// The request ID on the context travels as x-request-id; here against an in-memory server.
func Example_inMemory() {
	dialer, stop := exampleServer()
	defer stop()

	conn, err := grpcclient.New("passthrough:///tests",
		grpcclient.WithName("tests"),
		grpcclient.WithInsecure(),
		dialer,
	)
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	defer func() { _ = grpcclient.Shutdown(context.Background(), conn) }()

	tests := grpc_testing.NewTestServiceClient(conn)

	ctx := titen.WithRequestID(context.Background(), "req-1")
	if _, err := tests.UnaryCall(ctx, &grpc_testing.SimpleRequest{}); err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println("ok")
	// Output: ok
}

func ExampleNew() {
	// In-cluster: a headless Service, so round_robin sees every pod, and plaintext.
	conn, err := grpcclient.New("dns:///orders-headless.default.svc.cluster.local:50051",
		grpcclient.WithName("orders"),
		grpcclient.WithInsecure(),
	)
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println(conn.Target())
	_ = grpcclient.Shutdown(context.Background(), conn)
	// Output: dns:///orders-headless.default.svc.cluster.local:50051
}

func ExampleWithRetry() {
	_, _ = grpcclient.New("dns:///orders:50051",
		grpcclient.WithRetry(retry.Config{MaxAttempts: 4}),             // other fields keep their defaults
		grpcclient.WithIdempotentMethods("/orders.v1.Orders/GetOrder"), // when the proto has no idempotency_level
		grpcclient.WithTimeout(2*time.Second, 6*time.Second),           // per attempt, total
		grpcclient.WithBreaker(breaker.Config{OpenTimeout: 10 * time.Second}),
	)
}

func ExampleWithIdempotencyKey() {
	ctx := grpcclient.WithIdempotencyKey(context.Background(), "order-123")
	_ = ctx // calls made with ctx may be retried: the server deduplicates on the key
}

func ExampleWithRateLimiter() {
	// Any ratelimit.Limiter works; titenredis.NewLimiter shares the quota across replicas.
	limiter := ratelimit.NewMemory(ratelimit.PerSecond(50, 10))

	_, _ = grpcclient.New("dns:///partner.example.com:443",
		grpcclient.WithName("partner"),
		grpcclient.WithRateLimiter(limiter),
		grpcclient.WithRateLimitKey(func(_ context.Context, method string) string {
			return method // one quota per method instead of one per target
		}),
	)
}

// WithRateLimit is the in-process limit: 50 calls per second, bursts of 10. Calls wait for a slot.
func ExampleWithRateLimit() {
	_, _ = grpcclient.New("dns:///partner.example.com:443", grpcclient.WithRateLimit(50, 10))
}

// The breaker opens at 50% failures over 20 calls by default; a flaky but cheap downstream may want a shorter
// open period.
func ExampleWithBreaker() {
	_, _ = grpcclient.New("dns:///search:50051",
		grpcclient.WithInsecure(),
		grpcclient.WithBreaker(breaker.Config{OpenTimeout: 5 * time.Second}),
	)
}

func ExampleShutdown() {
	conn, err := grpcclient.New("dns:///orders:50051", grpcclient.WithInsecure())
	if err != nil {
		return
	}

	// After the server has drained, before databases and telemetry.
	if err := grpcclient.Shutdown(context.Background(), conn); err != nil {
		fmt.Println("error:", err)
	}

	fmt.Println("closed")
	// Output: closed
}
