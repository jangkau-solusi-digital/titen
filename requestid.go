package titen

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gofrs/uuid/v5"
)

// Response headers shared by titen's servers.
const (
	// RequestIDHeader is the HTTP header that carries a request ID between services. The http/server module reads and
	// echoes it; the http/client module forwards it downstream.
	RequestIDHeader = "X-Request-Id"

	// TraceIDHeader is the response header carrying the trace ID of the request (32 lowercase hex digits, the
	// trace_id of its log lines), so a client or a support ticket can quote it. The servers only send it; trace
	// context travels downstream in the W3C traceparent header. The tail sampler may still drop the trace: the log
	// lines always have it, and KeepHeader on the response says the trace was kept.
	TraceIDHeader = "X-Trace-Id"
)

// fallbackSeq makes fallback request IDs unique within the process.
var fallbackSeq atomic.Uint64

// requestIDKey is the context key of the request ID.
type requestIDKey struct{}

// WithRequestID returns a copy of ctx carrying the request ID. The http/server middleware calls it for every request;
// call it yourself when work starts somewhere else (a queue consumer that received an ID in a message header).
func WithRequestID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}

	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the request ID carried by ctx, or "" when there is none.
//
//	id := titen.RequestID(ctx) // the incoming X-Request-Id, or the UUIDv7 the server generated
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)

	return id
}

// NewRequestID returns a fresh request ID: a UUIDv7, random and time ordered, so IDs sort by creation time and index
// well. It never panics: if the generator ever fails it falls back to "<unix nanos base36>-<counter>", which is
// still unique within the process. http/server and queue/cron use it for requests and runs that arrive without one.
func NewRequestID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return fallbackRequestID()
	}

	return id.String()
}

// fallbackRequestID is unique within the process and still sorts by time.
func fallbackRequestID() string {
	nanos := strconv.FormatInt(time.Now().UnixNano(), 36)
	seq := strconv.FormatUint(fallbackSeq.Add(1), 36)

	return nanos + "-" + seq
}
