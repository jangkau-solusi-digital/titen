package redact

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/rs/zerolog"
)

// credentialNames carry credentials; they are never logged, even when a config lists them.
var credentialNames = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
}

// Credential reports whether a header or metadata name always carries a credential (Authorization, Cookie, ...),
// so it must never be logged, not even redacted.
func Credential(name string) bool { return credentialNames[strings.ToLower(name)] }

// SnakeKey turns a header or metadata name into a snake_case log key: "X-Request-Id" becomes "x_request_id".
func SnakeKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "-", "_")
}

// Truncate cuts s to at most n bytes, so one huge header or metadata value can't blow up a log line.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n]
}

// AppendJSON embeds a complete JSON body on a log line as JSON (compacted, so the line stays one line) and a body
// cut at the size cap as a string.
func AppendJSON(e *zerolog.Event, key string, body []byte, truncated bool) *zerolog.Event {
	if !truncated {
		var buf bytes.Buffer
		if json.Compact(&buf, body) == nil {
			return e.RawJSON(key, buf.Bytes())
		}
	}

	return e.Bytes(key, body)
}
