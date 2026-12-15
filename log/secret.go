package log

import (
	"encoding"
	"encoding/json"
	"fmt"
	"log/slog"
)

var (
	_ fmt.Stringer           = Secret[string]{}
	_ fmt.GoStringer         = Secret[string]{}
	_ encoding.TextMarshaler = Secret[string]{}
	_ slog.LogValuer         = Secret[string]{}
	_ json.Marshaler         = Secret[string]{}
	_ json.Unmarshaler       = (*Secret[string])(nil)
)

// Secret wraps a sensitive value (password, token, national ID) so it never leaks through logs, fmt, JSON or slog.
// Use Value to read it explicitly.
//
//	type LoginRequest struct {
//		Email    string             `json:"email"`
//		Password log.Secret[string] `json:"password"`
//	}
type Secret[T any] struct{ v T }

// NewSecret wraps v.
func NewSecret[T any](v T) Secret[T] { return Secret[T]{v: v} }

// Value returns the wrapped value.
func (s Secret[T]) Value() T { return s.v }

// String implements fmt.Stringer.
func (Secret[T]) String() string { return Redacted }

// GoString implements fmt.GoStringer (%#v).
func (Secret[T]) GoString() string { return Redacted }

// Format redacts every fmt verb (%v, %+v, %s, %q, %x, ...).
func (Secret[T]) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(Redacted)) }

// MarshalJSON writes the redacted placeholder, so a struct holding a Secret is safe to log or encode.
func (Secret[T]) MarshalJSON() ([]byte, error) { return []byte(`"` + Redacted + `"`), nil }

// UnmarshalJSON reads the real value, so a request body field can be a Secret.
func (s *Secret[T]) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &s.v) }

// MarshalText implements encoding.TextMarshaler.
func (Secret[T]) MarshalText() ([]byte, error) { return []byte(Redacted), nil }

// LogValue implements slog.LogValuer.
func (Secret[T]) LogValue() slog.Value { return slog.StringValue(Redacted) }
