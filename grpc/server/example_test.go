package grpcserver_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// A complete service: telemetry first, then the server, which serves until SIGTERM and then drains.
func Example() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "grpc server stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	srv := grpcserver.New()
	// orderspb.RegisterOrdersServer(srv, &ordersService{}) // register your services before Run

	return srv.Run(ctx) // :50051 + admin :9090 until SIGTERM, then drains
}

// New builds the server; register your services on it, then Run.
func ExampleNew() {
	srv := grpcserver.New(
		grpcserver.WithAddr(":50052"),
		grpcserver.WithRequestTimeout(3*time.Second),
		grpcserver.WithoutAdmin(),
	)

	_, health := srv.GRPCServer().GetServiceInfo()["grpc.health.v1.Health"]
	fmt.Println("health service registered:", health)
	// Output: health service registered: true
}

// Interceptors added with WithUnaryInterceptor run inside titen's chain: they see the request ID, the deadline and
// the logger, and their panics are recovered.
func ExampleWithUnaryInterceptor() {
	auth := func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		if len(md.Get("authorization")) == 0 {
			return nil, status.Error(codes.Unauthenticated, "missing credentials")
		}

		return next(ctx, req)
	}

	_ = grpcserver.New(grpcserver.WithUnaryInterceptor(auth))
}

// Readiness checks drive the gRPC health service and the admin port's /readyz. A failing check takes the pod out
// of rotation; /readyz names it but never shows its error.
func ExampleWithReadinessCheck() {
	srv := grpcserver.New(grpcserver.WithReadinessCheck("postgres", func(context.Context) error {
		return errors.New("dial tcp 10.0.0.12:5432: connection refused")
	}))

	rec := httptest.NewRecorder()
	srv.AdminHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	fmt.Println(rec.Code, strings.Contains(rec.Body.String(), "10.0.0.12"))
	// Output: 503 false
}

// WithRateLimit is the quick, per-replica limit by client IP: 100 calls per second, bursts of 20.
func ExampleWithRateLimit() {
	_ = grpcserver.New(grpcserver.WithRateLimit(100, 20))
}

// A fleet-wide limit per API key, with any ratelimit.Limiter (the Redis/Valkey one from the redis module in
// production).
func ExampleWithRateLimiter() {
	limiter := ratelimit.NewMemory(ratelimit.PerMinute(600, 50))

	_ = grpcserver.New(
		grpcserver.WithRateLimiter(limiter),
		grpcserver.WithRateLimitKey(func(ctx context.Context, _ string) string {
			md, _ := metadata.FromIncomingContext(ctx)
			return strings.Join(md.Get("x-api-key"), "") // "" exempts the call
		}),
	)
}

// Behind Envoy or a gRPC-aware ingress, list the proxies so ClientIP and the rate limit see the real client.
func ExampleWithTrustedProxies() {
	_ = grpcserver.New(grpcserver.WithTrustedProxies("10.0.0.0/8"))
}

// Payload logging is on in dev mode; turn it on elsewhere with extra keys to redact.
func ExampleWithPayloadLogging() {
	_ = grpcserver.New(grpcserver.WithPayloadLogging(grpcserver.PayloadLogConfig{
		Metadata:   []string{"user-agent", "x-tenant-id"},
		RedactKeys: []string{"email"},
	}))
}

// WithServerOption passes options to grpc.NewServer after titen's own, so they win: TLS credentials, for example.
func ExampleWithServerOption() {
	var creds credentials.TransportCredentials // credentials.NewTLS(tlsConfig)

	opts := []grpcserver.Option{grpcserver.WithDrain(2*time.Second, 10*time.Second)}
	if creds != nil {
		opts = append(opts, grpcserver.WithServerOption(grpc.Creds(creds)))
	}

	_ = grpcserver.New(opts...)
}
