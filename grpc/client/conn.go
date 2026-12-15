package grpcclient

import (
	"context"
	"crypto/tls"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/grpcx"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// requestIDKey is titen.RequestIDHeader as gRPC metadata (keys are lowercase).
var requestIDKey = strings.ToLower(titen.RequestIDHeader)

var _ grpc.ClientConnInterface = (*Conn)(nil)

// New creates a client for target (a gRPC target such as "dns:///orders:50051" or "orders:50051"; grpc.NewClient
// rules apply). Like grpc.NewClient it doesn't connect: the first call does. Call it after titen.Setup, since the
// OpenTelemetry stats handler binds its instruments when the client is built.
func New(target string, opts ...Option) (*Conn, error) {
	c := &Conn{cfg: newConfig(opts), target: target, host: targetHost(target)}
	c.peer = c.host
	if c.cfg.name != "" {
		c.peer = c.cfg.name
	}

	c.attrs = metric.WithAttributeSet(attribute.NewSet(
		semconv.ServerAddress(c.host), semconv.ServicePeerName(c.peer)))
	c.limiter = c.cfg.rateLimiter()

	if !c.cfg.retryOff {
		c.budget = retry.NewBudget(c.cfg.retry)
	}
	if !c.cfg.breakerOff {
		c.breaker = c.newBreaker()
	}

	cc, err := grpc.NewClient(target, c.dialOptions()...)
	if err != nil {
		return nil, errs.Wrap(err, "grpc client")
	}

	c.cc = cc

	return c, nil
}

// Invoke implements grpc.ClientConnInterface for unary calls.
func (c *Conn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return c.cc.Invoke(ctx, method, args, reply, opts...)
}

// NewStream implements grpc.ClientConnInterface for streaming calls.
func (c *Conn) NewStream(
	ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption,
) (grpc.ClientStream, error) {
	return c.cc.NewStream(ctx, desc, method, opts...)
}

// ClientConn returns the underlying *grpc.ClientConn (escape hatch: connectivity state, health checks). Calls made
// on it go through titen's chain too.
func (c *Conn) ClientConn() *grpc.ClientConn { return c.cc }

// Target returns the target the client was created with.
func (c *Conn) Target() string { return c.target }

// Network implements net.Addr.
func (targetAddr) Network() string { return "tcp" }

// String implements net.Addr.
func (a targetAddr) String() string { return string(a) }

// dialOptions are titen's dial options: credentials, service config, stats handler, interceptors, limits, followed
// by WithDialOption's.
func (c *Conn) dialOptions() []grpc.DialOption {
	creds := c.cfg.creds
	if creds == nil {
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	}

	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultServiceConfig(c.cfg.serviceConfig),
		grpc.WithDisableRetry(), // titen retries; two retry layers would multiply attempts
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(c.cfg.maxRecvMsgSize)),
		grpc.WithStatsHandler(newStatsHandler(c.endpoint(), otelgrpc.WithSpanAttributes(semconv.ServicePeerName(c.peer)),
			otelgrpc.WithMetricAttributes(semconv.ServicePeerName(c.peer)))),
		grpc.WithChainUnaryInterceptor(append([]grpc.UnaryClientInterceptor{c.unary}, c.cfg.unary...)...),
		grpc.WithChainStreamInterceptor(append([]grpc.StreamClientInterceptor{c.stream}, c.cfg.stream...)...),
	}
	if c.cfg.keepalive != nil {
		opts = append(opts, grpc.WithKeepaliveParams(*c.cfg.keepalive))
	}

	return append(opts, c.cfg.dialOpts...)
}

// endpoint is the target's host:port, reported to OpenTelemetry instead of the resolved peer IP.
func (c *Conn) endpoint() net.Addr { return targetAddr(targetEndpoint(c.target)) }

// newCall starts the per-call state for method.
func (c *Conn) newCall(ctx context.Context, method string) *call {
	return &call{caller: ctx, method: method}
}

// forwardRequestID copies titen.RequestID(ctx) into the x-request-id metadata unless the caller set it already or
// forwarding is off.
func (c *Conn) forwardRequestID(ctx context.Context) context.Context {
	if c.cfg.requestIDOff {
		return ctx
	}

	if md, ok := metadata.FromOutgoingContext(ctx); ok && len(md.Get(requestIDKey)) > 0 {
		return ctx
	}

	id := titen.RequestID(ctx)
	if id == "" {
		return ctx
	}

	return metadata.AppendToOutgoingContext(ctx, requestIDKey, id)
}

// logCall writes one line per logical call: debug on success or a caller-side code, error when the downstream
// (or titen's protection in front of it) failed the call.
func (c *Conn) logCall(ctx context.Context, cl *call, err error, d time.Duration) {
	code := status.Code(err)

	lvl := log.DebugLevel
	msg := "grpc call"
	if serverFault(code) {
		lvl = log.ErrorLevel
		msg = "grpc call failed"
	}

	if !log.Enabled(ctx, lvl) {
		return
	}

	log.Level(ctx, lvl, msg, c.logFields(cl, log.Str("grpc_code", grpcx.CodeName(code)), log.Int("attempts", cl.attempts),
		log.Dur("duration_ms", d), log.Err(err))...)
}

// callAttrs is the bounded attribute set every per-call metric shares: server.address, service.peer.name and
// rpc.method, followed by extra.
func (c *Conn) callAttrs(cl *call, extra ...attribute.KeyValue) metric.MeasurementOption {
	kvs := make([]attribute.KeyValue, 0, 3+len(extra))
	kvs = append(kvs, semconv.ServerAddress(c.host), semconv.ServicePeerName(c.peer), semconv.RPCMethod(rpcMethod(cl.method)))

	return metric.WithAttributes(append(kvs, extra...)...)
}

// logFields returns the call's downstream and method followed by extra, for a log line.
func (c *Conn) logFields(cl *call, extra ...log.Field) []log.Field {
	fields := make([]log.Field, 0, 2+len(extra))
	fields = append(fields, log.Str("service_peer_name", c.peer), log.Str("rpc_method", rpcMethod(cl.method)))

	return append(fields, extra...)
}

// serverFault reports codes that mean the downstream, or titen's protection in front of it, failed the call.
// Caller-side codes (InvalidArgument, NotFound, PermissionDenied, Canceled, ...) are the caller's business.
func serverFault(code codes.Code) bool {
	switch code {
	case codes.Unknown, codes.DeadlineExceeded, codes.Unimplemented, codes.Internal, codes.Unavailable,
		codes.DataLoss, codes.ResourceExhausted:
		return true
	default:
		return false
	}
}

// rpcMethod turns a full method ("/pkg.Service/Method") into rpc.method ("pkg.Service/Method").
func rpcMethod(fullMethod string) string { return strings.TrimPrefix(fullMethod, "/") }

// withTimeout is context.WithTimeout that treats d <= 0 as "no timeout".
func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, func() {}
	}

	return context.WithTimeout(ctx, d)
}

// targetEndpoint returns the host:port part of a gRPC target: "dns:///orders:50051" and "orders:50051" both give
// "orders:50051"; a unix socket gives its path.
func targetEndpoint(target string) string {
	if _, port, err := net.SplitHostPort(target); err == nil {
		if _, err := strconv.Atoi(port); err == nil {
			return target // plain host:port, no scheme
		}
	}

	u, err := url.Parse(target)
	if err != nil {
		return target
	}

	ep := u.Path
	if u.Scheme != "unix" && u.Scheme != "unix-abstract" {
		ep = strings.TrimPrefix(ep, "/")
	}
	if ep == "" {
		ep = u.Opaque
	}
	if ep == "" {
		return target
	}

	return ep
}

// targetHost returns the host of a gRPC target: the server.address and default service.peer.name.
func targetHost(target string) string {
	ep := targetEndpoint(target)
	if h, _, err := net.SplitHostPort(ep); err == nil {
		return h
	}

	return ep
}
