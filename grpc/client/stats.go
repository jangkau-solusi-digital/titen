package grpcclient

import (
	"context"
	"net"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"

	"github.com/jangkau-solusi-digital/titen"
)

// keepKey is titen.KeepHeader as gRPC metadata (keys are lowercase). titen's grpc/server sets it on responses whose
// trace it kept.
var keepKey = strings.ToLower(titen.KeepHeader)

var _ stats.Handler = (*statsHandler)(nil)

// statsHandler wraps otelgrpc's client handler. It labels each attempt's span with its resend count, reports the
// target's host instead of the resolved peer IP as server.address (with round_robin that IP is a different pod on
// every call, an unbounded metric attribute), and keeps the caller's trace when the server says it kept its side.
type statsHandler struct {
	otel     stats.Handler
	endpoint net.Addr
}

// newStatsHandler returns otelgrpc's client handler, wrapped.
func newStatsHandler(endpoint net.Addr, opts ...otelgrpc.Option) *statsHandler {
	return &statsHandler{otel: otelgrpc.NewClientHandler(opts...), endpoint: endpoint}
}

// TagRPC implements stats.Handler: otelgrpc starts the attempt's span, then titen labels it.
func (h *statsHandler) TagRPC(ctx context.Context, info *stats.RPCTagInfo) context.Context {
	ctx = h.otel.TagRPC(ctx, info)

	if n, ok := ctx.Value(attemptKey{}).(int); ok {
		if span := trace.SpanFromContext(ctx); span.IsRecording() {
			span.SetAttributes(attribute.Int(attrResendCount, n))
		}
	}

	return ctx
}

// HandleRPC implements stats.Handler.
func (h *statsHandler) HandleRPC(ctx context.Context, rs stats.RPCStats) {
	switch s := rs.(type) {
	case *stats.OutHeader:
		if s.Client {
			cp := *s
			cp.RemoteAddr = h.endpoint
			rs = &cp
		}
	case *stats.InHeader:
		keepIfAsked(ctx, s.Header)
	case *stats.InTrailer:
		keepIfAsked(ctx, s.Trailer)
	}

	h.otel.HandleRPC(ctx, rs)
}

// TagConn implements stats.Handler.
func (h *statsHandler) TagConn(ctx context.Context, info *stats.ConnTagInfo) context.Context {
	return h.otel.TagConn(ctx, info)
}

// HandleConn implements stats.Handler.
func (h *statsHandler) HandleConn(ctx context.Context, cs stats.ConnStats) {
	h.otel.HandleConn(ctx, cs)
}

// keepIfAsked keeps the caller's trace when the server's metadata carries the keep signal.
func keepIfAsked(ctx context.Context, md metadata.MD) {
	if v := md.Get(keepKey); len(v) > 0 && v[0] == "1" {
		titen.KeepTrace(ctx)
	}
}
