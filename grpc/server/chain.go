package grpcserver

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/bulkhead"
	"github.com/jangkau-solusi-digital/titen/internal/clientip"
	"github.com/jangkau-solusi-digital/titen/internal/reqid"
	"github.com/jangkau-solusi-digital/titen/log"
)

// infraServices are answered without a canonical log line, load shedding, rate limit or deadline: probes must not
// be shed under load (a shed liveness probe restarts a busy pod) and must not flood the logs.
var infraServices = []string{"/grpc.health.v1.Health/", "/grpc.reflection."}

var _ grpc.ServerStream = (*serverStream)(nil)

// serverStream gives the handler the chain's context and counts the messages each way.
type serverStream struct {
	grpc.ServerStream
	ctx context.Context
	st  *rpcState
}

func newChain(cfg *config) *chain {
	c := &chain{cfg: cfg, bulkhead: bulkhead.New(cfg.maxInFlight)}
	if cfg.payloadLog != nil {
		c.payload = newPayloadLogger(*cfg.payloadLog)
	}

	return c
}

// Context returns the context the interceptors built (request ID, deadline, logger).
func (s *serverStream) Context() context.Context { return s.ctx }

// RecvMsg counts received messages.
func (s *serverStream) RecvMsg(m any) error {
	err := s.ServerStream.RecvMsg(m)
	if err == nil {
		s.st.received++
	}

	return err
}

// SendMsg counts sent messages.
func (s *serverStream) SendMsg(m any) error {
	err := s.ServerStream.SendMsg(m)
	if err == nil {
		s.st.sent++
	}

	return err
}

// unary is the outermost unary interceptor.
func (c *chain) unary(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	st := &rpcState{fullMethod: info.FullMethod, req: req}
	tr := transport{
		setHeader:  func(md metadata.MD) error { return grpc.SetHeader(ctx, md) },
		setTrailer: func(md metadata.MD) { _ = grpc.SetTrailer(ctx, md) },
	}

	var resp any
	err := c.run(ctx, st, tr, func(ctx context.Context) error {
		var err error
		resp, err = handler(ctx, req)
		st.resp = resp

		return err
	})

	return resp, err
}

// stream is the outermost stream interceptor.
func (c *chain) stream(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	st := &rpcState{fullMethod: info.FullMethod, stream: true}
	tr := transport{setHeader: ss.SetHeader, setTrailer: ss.SetTrailer}

	return c.run(ss.Context(), st, tr, func(ctx context.Context) error {
		return handler(srv, &serverStream{ServerStream: ss, ctx: ctx, st: st})
	})
}

// run applies the layers, outermost first: outer recovery, request ID, canonical log line, recovery, deadline,
// bulkhead, rate limit, then the handler (behind the user's interceptors). Infrastructure calls (health,
// reflection) skip the line and the protections.
func (c *chain) run(ctx context.Context, st *rpcState, tr transport, handler func(context.Context) error) (err error) {
	defer recoverOuter(ctx, &err)

	ctx = c.begin(ctx, st, tr)

	if isInfra(st.fullMethod) {
		return recovered(ctx, handler)
	}

	return c.logged(ctx, st, tr, func(ctx context.Context) error {
		return recovered(ctx, func(ctx context.Context) error {
			return c.protect(ctx, st, handler)
		})
	})
}

// begin stores the call state, resolves the client IP and the request ID, sends the request and trace IDs in the
// response header, and puts the client IP and request ID on the server span (otelgrpc started it before the
// interceptors run) and the request ID on the logger.
func (c *chain) begin(ctx context.Context, st *rpcState, tr transport) context.Context {
	st.md, _ = metadata.FromIncomingContext(ctx)
	st.clientIP = c.clientIP(ctx, st.md)
	st.requestID = reqid.Resolve(first(st.md, RequestIDMetadata), c.cfg.newRequestID)

	span := trace.SpanFromContext(ctx)
	header := metadata.Pairs(RequestIDMetadata, st.requestID)
	if sc := span.SpanContext(); sc.IsValid() {
		header.Set(TraceIDMetadata, sc.TraceID().String())
	}

	_ = tr.setHeader(header)

	span.SetAttributes(
		semconv.ClientAddress(st.clientIP),
		attribute.String(RequestIDAttr, st.requestID),
	)

	ctx = context.WithValue(ctx, stateKey{}, st)
	ctx = titen.WithRequestID(ctx, st.requestID)
	logger := log.Ctx(ctx).With().Str("request_id", st.requestID).Logger()

	return logger.WithContext(ctx)
}

// clientIP is the TCP peer, or the x-forwarded-for entry of the last trusted proxy.
func (c *chain) clientIP(ctx context.Context, md metadata.MD) string {
	remote := ""
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		remote = p.Addr.String()
	}

	return clientip.Resolve(remote, c.cfg.trusted, func() []string { return md.Get("x-forwarded-for") })
}

// interceptors returns the unary and stream interceptor chains: titen's first, then the user's.
func (c *chain) interceptors() (grpc.ServerOption, grpc.ServerOption) {
	unary := append([]grpc.UnaryServerInterceptor{c.unary}, c.cfg.unary...)
	stream := append([]grpc.StreamServerInterceptor{c.stream}, c.cfg.stream...)

	return grpc.ChainUnaryInterceptor(unary...), grpc.ChainStreamInterceptor(stream...)
}

func isInfra(fullMethod string) bool {
	for _, prefix := range infraServices {
		if strings.HasPrefix(fullMethod, prefix) {
			return true
		}
	}

	return false
}

func first(md metadata.MD, key string) string {
	if v := md.Get(key); len(v) > 0 {
		return v[0]
	}

	return ""
}
