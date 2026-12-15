package titenredis

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// operationDuration is the semconv command duration. redisotel's own metrics cover the pool but don't say which
// command ran, so titen records this one per command.
var operationDuration = otelx.Float64Histogram(ScopeName, "db.client.operation.duration",
	metric.WithDescription("Duration of database client operations."),
	metric.WithUnit("s"),
	metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10))

var _ redis.Hook = (*commandHook)(nil)

// commandHook records db.client.operation.duration for every command and pipeline, labelled with the upper-case
// command name (db.operation.name) and the client's name (db.client.connection.pool.name). Command names come
// from code, not data, but they are still validated and capped at maxCommands per client.
type commandHook struct {
	sets *otelx.SetCache[string] // command name as go-redis reports it → attribute.Set
	base []attribute.KeyValue
}

func newCommandHook(name string, db int) *commandHook {
	base := []attribute.KeyValue{
		semconv.DBSystemNameRedis,
		semconv.DBClientConnectionPoolName(name),
		semconv.DBNamespace(strconv.Itoa(db)),
	}

	other := attribute.NewSet(append(base, semconv.DBOperationName(otherValue))...)

	return &commandHook{base: base, sets: otelx.NewSetCache(maxCommands, other, strings.Clone)}
}

// DialHook implements redis.Hook; dials are measured by redisotel.
func (h *commandHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

// ProcessHook implements redis.Hook. Connection setup commands (see isSetup) are left out, as in pipelines.
func (h *commandHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if isSetup(cmd.Name()) {
			return next(ctx, cmd)
		}

		start := time.Now()
		err := next(ctx, cmd)
		h.record(ctx, cmd.Name(), err, start)

		return err
	}
}

// ProcessPipelineHook implements redis.Hook. A pipeline (or MULTI/EXEC transaction) is one operation,
// db.operation.name "PIPELINE". The handshake go-redis pipelines on every new connection (HELLO, AUTH, SELECT,
// CLIENT SETINFO) is left out: it is connection setup, not application work.
func (h *commandHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		start := time.Now()
		err := next(ctx, cmds)
		if !isHandshake(cmds) {
			h.record(ctx, pipelineOp, err, start)
		}

		return err
	}
}

func (h *commandHook) record(ctx context.Context, cmd string, err error, start time.Time) {
	set := h.setFor(cmd)
	if isFailure(err) {
		set = attribute.NewSet(append(set.ToSlice(), semconv.ErrorTypeKey.String(errorType(err)))...)
	}

	otelx.Record(ctx, operationDuration, time.Since(start).Seconds(), metric.WithAttributeSet(set))
}

// setFor returns the cached attributes of a command, creating them while under the cap.
func (h *commandHook) setFor(cmd string) attribute.Set {
	return h.sets.Get(cmd, func(cmd string) (attribute.Set, bool) {
		op, ok := operationName(cmd)
		if !ok {
			return attribute.Set{}, false
		}

		return attribute.NewSet(append(h.base, semconv.DBOperationName(op))...), true
	})
}

// isFailure reports whether err is a real failure. A missing key (redis.Nil) is an answer, and NOSCRIPT is the
// expected first reply to EVALSHA, which go-redis' Script.Run follows with EVAL.
func isFailure(err error) bool {
	if err == nil || errors.Is(err, redis.Nil) {
		return false
	}

	return !strings.HasPrefix(err.Error(), "NOSCRIPT")
}

// isHandshake reports whether a pipeline only holds connection setup commands.
func isHandshake(cmds []redis.Cmder) bool {
	for _, c := range cmds {
		if !isSetup(c.Name()) {
			return false
		}
	}

	return len(cmds) > 0
}

// isSetup reports whether a command is connection setup that go-redis sends on its own when it opens a connection
// (HELLO, AUTH, SELECT, CLIENT SETINFO and friends), rather than application work.
func isSetup(name string) bool {
	switch name {
	case "hello", "auth", "select", "client", "readonly":
		return true
	default:
		return false
	}
}

// operationName upper-cases a command name, rejecting anything that doesn't look like one.
func operationName(cmd string) (string, bool) {
	if cmd == "" || len(cmd) > maxCommandLen {
		return "", false
	}

	for i := range len(cmd) {
		if !isCommandChar(cmd[i]) {
			return "", false
		}
	}

	return strings.ToUpper(cmd), true
}

func isCommandChar(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') || c == '.' || c == '_' || c == '-'
}

// errorType is error.type: "timeout", "canceled", the Redis error prefix (WRONGTYPE, MOVED, NOSCRIPT, ...) or
// "_OTHER".
func errorType(err error) string {
	if typ, ok := otelx.ContextErrorType(err); ok {
		return typ
	}

	var rerr redis.Error
	if errors.As(err, &rerr) {
		prefix, _, _ := strings.Cut(rerr.Error(), " ")
		if op, ok := operationName(prefix); ok && prefix == op {
			return prefix
		}
	}

	return otherValue
}
