package server

import (
	"context"
	"net/http"
	"net/netip"
	"time"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/admin"
	"github.com/jangkau-solusi-digital/titen/internal/envelope"
	"github.com/jangkau-solusi-digital/titen/internal/reqid"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// ScopeName is the instrumentation scope of titen's own HTTP server metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/http/server"

// Header names used by the middleware.
const (
	// RequestIDHeader carries the request ID: a valid incoming value, else a fresh UUIDv7. It is echoed on responses.
	RequestIDHeader = titen.RequestIDHeader

	// TraceIDHeader carries the request's trace ID on responses, when the request has a valid span context. Same
	// value as trace_id on the request's log lines.
	TraceIDHeader = titen.TraceIDHeader

	// ClientIPHeader is overwritten on every request with the client IP the server decided to trust (see
	// WithTrustedProxies), so frameworks can read it (titen/http/gin points gin's TrustedPlatform at it).
	// Incoming values are always replaced, so clients can't spoof it.
	ClientIPHeader = "Titen-Client-Ip"
)

// RequestIDAttr is the span attribute holding the request ID, so a log line and its trace share the same ID.
const RequestIDAttr = reqid.Attr

// HSTSValue is sent as Strict-Transport-Security with WithHSTS or on TLS requests.
const HSTSValue = "max-age=63072000; includeSubDomains"

// Reasons passed to ErrorWriter and used on the rejection metric where applicable.
const (
	// ReasonBodyTooLarge means the declared body length exceeded the limit.
	ReasonBodyTooLarge = "body_too_large"
	// ReasonOverloaded means the server reached its in-flight request limit.
	ReasonOverloaded = "overloaded"
	// ReasonPanic means the server recovered a panic.
	ReasonPanic = "panic"
	// ReasonRateLimit means the request exceeded its rate limit.
	ReasonRateLimit = "rate_limit"
	// ReasonRateLimitUnavailable means the limiter failed and the server failed closed.
	ReasonRateLimitUnavailable = "rate_limit_unavailable"
	// ReasonTimeout means the request deadline expired before a response was written.
	ReasonTimeout = "timeout"
)

// ErrorWriter writes the supplied status and a custom body for a middleware error. It may add headers
// and should preserve headers already set by titen. Outer panic recovery may run without a request ID,
// server span or logging bag on the request.
type ErrorWriter func(w http.ResponseWriter, r *http.Request, status int, reason string)

// Option configures New and Middleware. Zero options is a production-safe configuration.
type Option func(*config)

// Response is the JSON body titen answers with: /livez, /readyz and the middleware's errors (413, 429, 500, 503)
// all use it, and WriteResponse lets your handlers use it too, so clients parse one shape everywhere:
//
//	{"message": "order created", "data": {"id": "o_1"}, "errors": []}
//	{"message": "invalid request", "data": {}, "errors": [{"key": "email", "message": "must be an email"}]}
type Response struct {
	// Data is the payload, encoded as a JSON object or value. nil is written as {}.
	Data any

	// Message is a short, client-safe summary of the outcome.
	Message string

	// Errors lists what went wrong, one entry per field or check. nil is written as [].
	Errors []ResponseError
}

// ResponseError is one entry of Response.Errors: {"key": "email", "message": "must be an email"}. Key names what
// the error is about (a request field, a readiness check, ...) and Message says what is wrong with it, in
// client-safe words.
type ResponseError = envelope.Error

// config is the resolved configuration: options first, then environment variables, then defaults.
type config struct {
	err               error // invalid options, returned by Run before it listens
	metrics           http.Handler
	limiter           ratelimit.Limiter
	headerOverrides   map[string]string
	cors              *CORS
	bodyLog           *BodyLogConfig
	rateKey           func(*http.Request) string
	newRequestID      func() string
	errorWriter       ErrorWriter
	adminAddr         string
	addr              string
	checks            []admin.Check
	trusted           []netip.Prefix
	maxBodyBytes      int64
	idleTimeout       time.Duration
	requestTimeout    time.Duration
	maxInFlight       int
	drainDelay        time.Duration
	shutdownTimeout   time.Duration
	readHeaderTimeout time.Duration
	readTimeout       time.Duration
	writeTimeout      time.Duration
	maxHeaderBytes    int
	bodyLogSet        bool // an explicit WithBodyLogging/WithoutBodyLogging wins over the dev-mode default
	noAdmin           bool
	hsts              bool
	rateFailClosed    bool
}

type stateKey struct{}

// reqState is the per-request state shared by the middleware layers. One allocation per request.
type reqState struct {
	spanCtx     context.Context // context carrying the server span, for titen.TraceKept
	w           *responseWriter
	reqBody     *capture // first bytes of the request body the handler read; nil unless body logging is on
	errorWriter ErrorWriter
	route       string
	requestID   string
	clientIP    string
}
