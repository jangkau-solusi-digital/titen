package grpcserver

import (
	"strings"

	"github.com/rs/zerolog"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/jangkau-solusi-digital/titen/internal/redact"
	"github.com/jangkau-solusi-digital/titen/log"
)

// Payload logging defaults.
const (
	// DefaultPayloadLogMaxBytes caps each logged message.
	DefaultPayloadLogMaxBytes = 4 << 10

	// maxMetadataValueLen caps each logged metadata value, so one huge value can't blow up the line.
	maxMetadataValueLen = 256
)

var (
	// defaultLoggedMetadata is logged when PayloadLogConfig.Metadata is empty.
	defaultLoggedMetadata = []string{"user-agent", "content-type", RequestIDMetadata}

	// jsonOptions renders messages with their proto field names (snake_case), like the rest of the log line.
	jsonOptions = protojson.MarshalOptions{UseProtoNames: true}
)

// payloadLogger is the compiled PayloadLogConfig.
type payloadLogger struct {
	redact.Redactor
	keys     []loggedKey
	maxBytes int
}

// loggedKey is a metadata key to log: its name and its snake_case log key.
type loggedKey struct {
	name string
	key  string
}

func newPayloadLogger(cfg PayloadLogConfig) *payloadLogger {
	p := &payloadLogger{Redactor: redact.New(cfg.RedactKeys), maxBytes: cfg.MaxBytes}
	if p.maxBytes <= 0 {
		p.maxBytes = DefaultPayloadLogMaxBytes
	}

	names := cfg.Metadata
	if len(names) == 0 {
		names = defaultLoggedMetadata
	}

	for _, name := range names {
		name = strings.ToLower(name)
		if !redact.Credential(name) { // dropped even when listed
			p.keys = append(p.keys, loggedKey{name: name, key: redact.SnakeKey(name)})
		}
	}

	return p
}

// appendTo adds request_metadata and, for unary calls, request_message and response_message to the canonical line.
func (p *payloadLogger) appendTo(e *zerolog.Event, st *rpcState) *zerolog.Event {
	e = p.appendMetadata(e, st.md)
	if st.stream {
		return e
	}

	e = p.appendMessage(e, "request_message", st.req)

	return p.appendMessage(e, "response_message", st.resp)
}

func (p *payloadLogger) appendMetadata(e *zerolog.Event, md metadata.MD) *zerolog.Event {
	dict := zerolog.Dict()
	logged := 0

	for _, lk := range p.keys {
		values := md.Get(lk.name)
		if len(values) == 0 {
			continue
		}

		v := log.Redacted
		if !p.Sensitive(lk.name) {
			v = redact.Truncate(strings.Join(values, ", "), maxMetadataValueLen)
		}

		dict = dict.Str(lk.key, v)
		logged++
	}

	if logged == 0 {
		return e
	}

	return e.Dict("request_metadata", dict)
}

// appendMessage renders a message as redacted JSON, cut at the size cap. Values that aren't proto messages (or a
// nil response after an error) are skipped.
func (p *payloadLogger) appendMessage(e *zerolog.Event, key string, v any) *zerolog.Event {
	m, ok := v.(proto.Message)
	if !ok || m == nil || !m.ProtoReflect().IsValid() {
		return e
	}

	b, err := jsonOptions.Marshal(m)
	if err != nil {
		return e
	}

	truncated := len(b) > p.maxBytes
	if truncated {
		b = b[:p.maxBytes]
	}

	e = redact.AppendJSON(e, key, p.JSON(b), truncated)
	if truncated {
		e = e.Bool(key+"_truncated", true)
	}

	return e
}
