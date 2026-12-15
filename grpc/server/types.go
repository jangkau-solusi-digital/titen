package grpcserver

import (
	"context"
	"net/http"
	"net/netip"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen/internal/admin"
	"github.com/jangkau-solusi-digital/titen/internal/bulkhead"
	"github.com/jangkau-solusi-digital/titen/internal/reqid"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// ScopeName is the instrumentation scope of titen's own gRPC server metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/grpc/server"

// Metadata keys used by the interceptors. gRPC metadata keys are lowercase HTTP/2 header names, so these are the
// same headers the http modules use.
const (
	// RequestIDMetadata carries the request ID: a valid incoming value, else a fresh UUIDv7. It is echoed in the
	// response header metadata. Same header as titen.RequestIDHeader.
	RequestIDMetadata = "x-request-id"

	// TraceIDMetadata carries the call's trace ID in the response header metadata, when the call has a valid span
	// context. Same value as trace_id on the call's log lines, same header as titen.TraceIDHeader.
	TraceIDMetadata = "x-trace-id"

	// KeepMetadata is set in the trailer when the call failed on the server side or its trace is already kept, so a
	// titen client keeps the caller's side of the trace too. Same header as titen.KeepHeader.
	KeepMetadata = "titen-trace-keep"
)

// RequestIDAttr is the span attribute holding the request ID, so a log line and its trace share the same ID.
const RequestIDAttr = reqid.Attr

// Rejection reasons recorded on titen.grpc.server.rejected{titen.reason}.
const (
	reasonOverloaded   = "overloaded"
	reasonRateLimit    = "rate_limit"
	reasonRateLimitErr = "rate_limit_unavailable"
	reasonTimeout      = "timeout"
)

// Option configures New. Zero options is a production-safe configuration.
type Option func(*config)

// PayloadLogConfig configures WithPayloadLogging. The zero value is a sensible configuration.
//
// Messages of unary calls are rendered with protojson (proto field names); streams only log how many messages went
// each way.
type PayloadLogConfig struct {
	// Metadata lists the request metadata keys to log (default user-agent, content-type and x-request-id). They are
	// logged under snake_case keys, like every other field: user-agent becomes user_agent. authorization,
	// proxy-authorization, cookie and set-cookie are never logged, and keys whose name looks sensitive (x-api-key,
	// x-auth-token, ...) are logged as "[REDACTED]".
	Metadata []string

	// RedactKeys adds field names to redact in messages and metadata names. They are matched case-insensitively,
	// ignoring "_" and "-", as substrings: "token" also redacts "access_token" and "x-auth-token". The defaults
	// (password, secret, token, authorization, api_key, otp, pin, cvv, card_number, nik, npwp, ...) always apply.
	RedactKeys []string

	// MaxBytes caps each logged message (default 4 KiB). Longer messages are cut and flagged with
	// request_message_truncated / response_message_truncated.
	MaxBytes int
}

// chain is titen's interceptor stack; unary and stream calls run through the same layers.
type chain struct {
	cfg      *config
	bulkhead *bulkhead.Bulkhead
	payload  *payloadLogger // nil unless payload logging is on
}

// transport is how a layer talks back to the caller, for unary and stream calls alike.
type transport struct {
	setHeader  func(metadata.MD) error
	setTrailer func(metadata.MD)
}

// grpcStatuser is an error carrying a gRPC status (status.Error, and errors wrapping one).
type grpcStatuser interface {
	GRPCStatus() *status.Status
}

// config is the resolved configuration: options first, then environment variables, then defaults.
type config struct {
	err             error // invalid options, returned by Run before it listens
	metrics         http.Handler
	limiter         ratelimit.Limiter
	payloadLog      *PayloadLogConfig
	rateKey         func(ctx context.Context, fullMethod string) string
	newRequestID    func() string
	adminAddr       string
	addr            string
	checks          []admin.Check
	trusted         []netip.Prefix
	serverOpts      []grpc.ServerOption
	unary           []grpc.UnaryServerInterceptor
	stream          []grpc.StreamServerInterceptor
	requestTimeout  time.Duration
	drainDelay      time.Duration
	shutdownTimeout time.Duration
	maxInFlight     int
	maxRecvMsgSize  int
	payloadLogSet   bool // an explicit WithPayloadLogging/WithoutPayloadLogging wins over the dev-mode default
	reflection      bool
	reflectionSet   bool // an explicit WithReflection/WithoutReflection wins over the dev-mode default
	noAdmin         bool
	noHealth        bool
	rateFailClosed  bool
}

type stateKey struct{}

// rpcState is the per-call state shared by the interceptor layers. One allocation per call.
type rpcState struct {
	md         metadata.MD // incoming metadata
	req        any         // unary request, kept for payload logging
	resp       any         // unary response, kept for payload logging
	fullMethod string
	requestID  string
	clientIP   string
	received   int64 // stream messages received
	sent       int64 // stream messages sent
	stream     bool
}
