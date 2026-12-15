package server

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/rs/zerolog"

	"github.com/jangkau-solusi-digital/titen/internal/redact"
	"github.com/jangkau-solusi-digital/titen/log"
)

// Body logging defaults.
const (
	// DefaultBodyLogMaxBytes caps each logged body, so a large payload can't blow up the log line.
	DefaultBodyLogMaxBytes = 4 << 10

	// maxHeaderValueLen caps each logged header value, so one huge header can't blow up the line.
	maxHeaderValueLen = 256
)

const (
	kindSkip bodyKind = iota // not logged (binary, multipart, unknown)
	kindJSON
	kindForm
	kindText
)

var _ io.ReadCloser = (*teeBody)(nil)

// defaultLoggedHeaders are logged when BodyLogConfig.Headers is empty.
var defaultLoggedHeaders = []string{"User-Agent", "Content-Type", RequestIDHeader}

// bodyKind is how a body is rendered on the log line.
type bodyKind int

// BodyLogConfig configures WithBodyLogging. The zero value is a sensible configuration.
//
// Bodies are logged only for JSON (application/json, application/*+json), form (application/x-www-form-urlencoded)
// and text/* content types, and only what the handler actually read: an unread request body is never consumed.
type BodyLogConfig struct {
	// Headers lists the request headers to log (default User-Agent, Content-Type and X-Request-Id). They are logged
	// under snake_case keys, like every other field: X-Request-Id becomes x_request_id.
	// Authorization, Proxy-Authorization, Cookie and Set-Cookie are never logged, and headers whose name looks
	// sensitive (X-Api-Key, X-Auth-Token, ...) are logged as "[REDACTED]".
	Headers []string

	// RedactKeys adds key names to redact in JSON bodies, form bodies and header names. They are matched
	// case-insensitively, ignoring "_" and "-", as substrings: "token" also redacts "access_token" and
	// "X-Auth-Token". The defaults (password, secret, token, authorization, api_key, otp, pin, cvv, card_number, nik,
	// npwp, ...) always apply.
	RedactKeys []string

	// MaxBytes caps each logged body (default 4 KiB). Longer bodies are cut and flagged with
	// request_body_truncated / response_body_truncated; the handler and the client still see everything.
	MaxBytes int
}

// bodyLogger is the compiled BodyLogConfig.
type bodyLogger struct {
	redact.Redactor
	headers  []loggedHeader
	maxBytes int
}

// loggedHeader is a request header to log: its canonical name and its snake_case log key.
type loggedHeader struct {
	name string
	key  string
}

// capture keeps the first maxBytes bytes that pass through it and counts the rest.
type capture struct {
	buf      []byte
	total    int64
	maxBytes int
}

// teeBody copies what the handler reads from the request body into a capture.
type teeBody struct {
	io.ReadCloser
	c *capture
}

func newBodyLogger(cfg BodyLogConfig) *bodyLogger {
	b := &bodyLogger{
		Redactor: redact.New(cfg.RedactKeys),
		maxBytes: cfg.MaxBytes,
	}

	if b.maxBytes <= 0 {
		b.maxBytes = DefaultBodyLogMaxBytes
	}

	names := cfg.Headers
	if len(names) == 0 {
		names = defaultLoggedHeaders
	}

	for _, name := range names {
		name = http.CanonicalHeaderKey(name)
		if !redact.Credential(name) { // dropped even when listed
			b.headers = append(b.headers, loggedHeader{name: name, key: redact.SnakeKey(name)})
		}
	}

	return b
}

// Read implements io.Reader.
func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	t.c.write(p[:n])

	return n, err
}

// captureBodies starts capturing the request body (as the handler reads it) and the response body. It runs inside
// bodyLimit, so the handler still gets http.MaxBytesReader's errors.
func (s *stack) captureBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := stateFrom(r.Context())
		st.w.body = &capture{maxBytes: s.bodyLog.maxBytes}

		if r.Body != nil && r.Body != http.NoBody {
			st.reqBody = &capture{maxBytes: s.bodyLog.maxBytes}
			r.Body = &teeBody{ReadCloser: r.Body, c: st.reqBody}
		}

		next.ServeHTTP(w, r)
	})
}

// appendTo adds request_headers, request_body and response_body to the canonical line.
func (b *bodyLogger) appendTo(e *zerolog.Event, r *http.Request, st *reqState) *zerolog.Event {
	e = b.appendHeaders(e, r.Header)
	e = b.appendBody(e, "request_body", r.Header.Get("Content-Type"), st.reqBody)

	return b.appendBody(e, "response_body", st.w.Header().Get("Content-Type"), st.w.body)
}

func (b *bodyLogger) appendHeaders(e *zerolog.Event, h http.Header) *zerolog.Event {
	dict := zerolog.Dict()
	logged := 0

	for _, lh := range b.headers {
		values := h.Values(lh.name)
		if len(values) == 0 {
			continue
		}

		v := log.Redacted
		if !b.Sensitive(lh.name) {
			v = redact.Truncate(strings.Join(values, ", "), maxHeaderValueLen)
		}

		dict = dict.Str(lh.key, v)
		logged++
	}

	if logged == 0 {
		return e
	}

	return e.Dict("request_headers", dict)
}

func (b *bodyLogger) appendBody(e *zerolog.Event, key, contentType string, c *capture) *zerolog.Event {
	if c == nil || len(c.buf) == 0 {
		return e
	}

	truncated := c.truncated()

	switch classify(contentType, c.buf) {
	case kindJSON:
		e = redact.AppendJSON(e, key, b.JSON(c.buf), truncated)
	case kindForm:
		e = e.Bytes(key, b.Form(c.buf))
	case kindText:
		e = e.Bytes(key, c.buf)
	default:
		return e
	}

	if truncated {
		e = e.Bool(key+"_truncated", true)
	}

	return e
}

func (c *capture) write(p []byte) {
	c.total += int64(len(p))

	room := c.maxBytes - len(c.buf)
	if room <= 0 || len(p) == 0 {
		return
	}

	if c.buf == nil {
		c.buf = make([]byte, 0, min(c.maxBytes, len(p)))
	}

	c.buf = append(c.buf, p[:min(room, len(p))]...)
}

func (c *capture) truncated() bool { return c.total > int64(len(c.buf)) }

// classify decides how to log a body from its Content-Type (sniffed when missing). Text that looks like JSON is
// treated as JSON, so a handler that forgot its Content-Type still gets its secrets redacted.
func classify(contentType string, body []byte) bodyKind {
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return kindSkip
	}

	switch {
	case mediaType == "application/json", strings.HasSuffix(mediaType, "+json"):
		return kindJSON
	case mediaType == "application/x-www-form-urlencoded":
		return kindForm
	case strings.HasPrefix(mediaType, "text/") && looksLikeJSON(body):
		return kindJSON
	case strings.HasPrefix(mediaType, "text/"):
		return kindText
	default:
		return kindSkip
	}
}

func looksLikeJSON(b []byte) bool {
	b = bytes.TrimLeft(b, " \t\r\n")
	return len(b) > 0 && (b[0] == '{' || b[0] == '[')
}
