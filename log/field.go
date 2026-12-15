package log

import (
	"fmt"
	"time"

	"github.com/rs/zerolog"
)

// ErrorCodeKey is the field Err adds next to "error" when the error carries a code (titen's errs package).
const ErrorCodeKey = "error_code"

// fieldSink is what zerolog's *Event and Context have in common, so one switch can write a Field onto either.
type fieldSink[T any] interface {
	Str(key, val string) T
	Int64(key string, i int64) T
	Uint64(key string, i uint64) T
	Float64(key string, f float64) T
	Bool(key string, b bool) T
	Dur(key string, d time.Duration) T
	Time(key string, t time.Time) T
	AnErr(key string, err error) T
	Stringer(key string, val fmt.Stringer) T
	Strs(key string, vals []string) T
	Interface(key string, i any) T
}

// Str logs a string.
func Str(key, v string) Field { return Field{Key: key, kind: kindString, str: v} }

// Int logs an int.
func Int(key string, v int) Field { return Field{Key: key, kind: kindInt64, num: int64(v)} }

// Int64 logs an int64.
func Int64(key string, v int64) Field { return Field{Key: key, kind: kindInt64, num: v} }

// Uint64 logs a uint64.
func Uint64(key string, v uint64) Field { return Field{Key: key, kind: kindUint64, unum: v} }

// Float64 logs a float64.
func Float64(key string, v float64) Field { return Field{Key: key, kind: kindFloat64, flt: v} }

// Bool logs a boolean.
func Bool(key string, v bool) Field {
	f := Field{Key: key, kind: kindBool}
	if v {
		f.num = 1
	}

	return f
}

// Dur logs a duration in milliseconds (zerolog.DurationFieldUnit).
func Dur(key string, v time.Duration) Field {
	return Field{Key: key, kind: kindDuration, num: int64(v)}
}

// Time logs a timestamp in RFC 3339 with nanoseconds.
func Time(key string, v time.Time) Field { return Field{Key: key, kind: kindTime, tm: v} }

// Strs logs a list of strings.
func Strs(key string, v []string) Field { return Field{Key: key, kind: kindStrings, strs: v} }

// Err logs an error under key "error". A nil error is skipped. On error lines it also adds the stack trace
// (see the package docs).
func Err(err error) Field { return Field{Key: zerolog.ErrorFieldName, kind: kindError, val: err} }

// NamedErr logs an error under a custom key. It never adds a stack trace.
func NamedErr(key string, err error) Field { return Field{Key: key, kind: kindError, val: err} }

// Stringer logs v.String(), evaluated only if the line is written. Use it for decimal.Decimal, uuid.UUID, etc.
func Stringer(key string, v fmt.Stringer) Field { return Field{Key: key, kind: kindStringer, val: v} }

// Any logs v via reflection/JSON. Prefer the typed constructors; Any is ~2.6x slower with ~5x the allocations.
func Any(key string, v any) Field { return Field{Key: key, kind: kindAny, val: v} }

// AppendTo writes the field onto a log event. An Err field goes through zerolog's Event.Err, so it gets a stack
// trace when the event asked for one.
func (f Field) AppendTo(e *zerolog.Event) *zerolog.Event {
	if f.kind == kindError && f.Key == zerolog.ErrorFieldName {
		if err, _ := f.val.(error); err != nil {
			return appendErrorCode(e.Err(err), err)
		}

		return e
	}

	return appendField(e, f)
}

// appendCtx writes the field onto a logger context.
func (f Field) appendCtx(c zerolog.Context) zerolog.Context { return appendField(c, f) }

// size approximates the bytes a field adds to a log line, used to bound field bags.
func (f Field) size() int {
	n := len(f.Key) + 8

	switch f.kind {
	case kindString:
		n += len(f.str)
	case kindStrings:
		for _, s := range f.strs {
			n += len(s) + 3
		}
	case kindStringer, kindAny, kindError:
		n += 32
	default:
		n += 16
	}

	return n
}

// appendField writes f onto an event or a logger context. Nil errors and nil Stringers are skipped.
func appendField[T fieldSink[T]](w T, f Field) T {
	switch f.kind {
	case kindString:
		return w.Str(f.Key, f.str)
	case kindInt64:
		return w.Int64(f.Key, f.num)
	case kindUint64:
		return w.Uint64(f.Key, f.unum)
	case kindFloat64:
		return w.Float64(f.Key, f.flt)
	case kindBool:
		return w.Bool(f.Key, f.num == 1)
	case kindDuration:
		return w.Dur(f.Key, time.Duration(f.num))
	case kindTime:
		return w.Time(f.Key, f.tm)
	case kindError:
		if err, _ := f.val.(error); err != nil {
			return w.AnErr(f.Key, err)
		}
	case kindStringer:
		if s, _ := f.val.(fmt.Stringer); s != nil {
			return w.Stringer(f.Key, s)
		}
	case kindStrings:
		return w.Strs(f.Key, f.strs)
	case kindAny:
		return w.Interface(f.Key, f.val)
	}

	return w
}

// appendErrorCode adds error_code when err, or an error it wraps, names its code.
func appendErrorCode(e *zerolog.Event, err error) *zerolog.Event {
	if code := errorCode(err); code != "" {
		return e.Str(ErrorCodeKey, code)
	}

	return e
}

// errorCode returns the code name of the outermost error in err's chain that has one (an ErrorCode() string
// method, as titen's errs errors have), or "". It walks the chain by hand, so plain errors cost no allocation.
func errorCode(err error) string {
	for range maxUnwrap {
		switch e := err.(type) { //nolint:errorlint // walking the chain link by link
		case nil:
			return ""
		case errorCoder:
			if code := e.ErrorCode(); code != "" {
				return code
			}
		}

		switch u := err.(type) { //nolint:errorlint // walking the chain link by link
		case interface{ Unwrap() error }:
			err = u.Unwrap()
		case interface{ Unwrap() []error }:
			return firstErrorCode(u.Unwrap())
		default:
			return ""
		}
	}

	return ""
}

// firstErrorCode returns the code of the first joined error that has one, or "".
func firstErrorCode(errs []error) string {
	for _, e := range errs {
		if code := errorCode(e); code != "" {
			return code
		}
	}

	return ""
}
