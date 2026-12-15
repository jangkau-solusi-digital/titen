package kafka

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/twmb/franz-go/pkg/kgo"
)

// keyHashBytes is how many bytes of the key's SHA-256 are kept: enough to correlate records, short in logs.
const keyHashBytes = 8

// headerValue returns the value of r's first header named key (ASCII case-insensitive), or "".
func headerValue(r *kgo.Record, key string) string {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Key, key) {
			return string(h.Value)
		}
	}

	return ""
}

// setHeader replaces the header named key, or appends it.
func setHeader(r *kgo.Record, key, value string) {
	for i := range r.Headers {
		if r.Headers[i].Key == key {
			r.Headers[i].Value = []byte(value)
			return
		}
	}

	r.Headers = append(r.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

// requestIDFrom returns the record's X-Request-Id when it is well formed, or "".
func requestIDFrom(r *kgo.Record) string {
	id := headerValue(r, RequestIDHeader)
	if !validRequestID(id) {
		return ""
	}

	return id
}

// validRequestID accepts 1–128 characters of [A-Za-z0-9._:-], the same rule as titen's HTTP server, so a header
// can't inject anything into logs.
func validRequestID(id string) bool {
	if id == "" || len(id) > maxRequestIDLen {
		return false
	}

	for i := range len(id) {
		if !requestIDChar(id[i]) {
			return false
		}
	}

	return true
}

// requestIDChar reports whether c may appear in a request ID.
func requestIDChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '-', c == '_', c == '.', c == ':':
		return true
	}

	return false
}

// keyHash is a short SHA-256 of the record key for logs and spans: it correlates records with the same key
// without writing the key (often a user or account ID) itself. "" for a nil key.
func keyHash(key []byte) string {
	if key == nil {
		return ""
	}

	sum := sha256.Sum256(key)

	return hex.EncodeToString(sum[:keyHashBytes])
}

// deadLetterRecord copies r (key, value, headers) for the dead-letter topic and adds where it came from and why.
func deadLetterRecord(topic string, r *kgo.Record, attempts int, err error) *kgo.Record {
	dl := &kgo.Record{
		Topic:   topic,
		Key:     r.Key,
		Value:   r.Value,
		Headers: append([]kgo.RecordHeader(nil), r.Headers...),
	}

	msg := err.Error()
	if len(msg) > maxDLQErrorLen {
		msg = msg[:maxDLQErrorLen]
	}

	setHeader(dl, HeaderDLQTopic, r.Topic)
	setHeader(dl, HeaderDLQPartition, strconv.FormatInt(int64(r.Partition), 10))
	setHeader(dl, HeaderDLQOffset, strconv.FormatInt(r.Offset, 10))
	setHeader(dl, HeaderDLQError, msg)
	setHeader(dl, HeaderDLQAttempts, strconv.Itoa(attempts))

	return dl
}
