package log

import (
	"io"
	"time"

	"github.com/rs/zerolog"
)

// Redacted is what a secret value is rendered as in logs, fmt output and JSON.
const Redacted = "[REDACTED]"

// Levels for Level, Event, Summary and Enabled, so callers don't need to import zerolog for them.
const (
	DebugLevel = zerolog.DebugLevel // DebugLevel is for detail you only want while investigating.
	InfoLevel  = zerolog.InfoLevel  // InfoLevel is the default minimum level.
	WarnLevel  = zerolog.WarnLevel  // WarnLevel is for something odd that the code handled.
	ErrorLevel = zerolog.ErrorLevel // ErrorLevel is for failures; Err fields on it get a stack.
)

// errorCoder is an error that names its code: titen's errs errors, and errors shaped like them.
type errorCoder interface {
	ErrorCode() string
}

// kind tells which member of Field holds the value.
type kind uint8

const (
	kindString kind = iota + 1
	kindInt64
	kindUint64
	kindFloat64
	kindBool
	kindDuration
	kindTime
	kindError
	kindStringer
	kindStrings
	kindAny
)

// Config configures a logger built with New or Setup: JSON on stdout and stack traces on error lines unless
// it says otherwise. The zero value logs at info level.
type Config struct {
	// Writer receives the log lines. Default os.Stdout.
	Writer io.Writer

	// Stack adds a "stack" field to error lines that carry an error (see the package docs). nil means on;
	// turn it off with Stack: new(false). Setup applies it process-wide.
	Stack *bool

	// Level is the minimum level written. nil means info; lower it with Level: new(log.DebugLevel). A pointer,
	// because zerolog numbers debug 0 and a plain zero value would log debug lines in production.
	Level *zerolog.Level

	// Fields are written on every line, for example the service name.
	Fields []Field

	// Pretty switches to human-readable console output, for local development.
	Pretty bool
}

// Field is a typed key/value pair. Build fields with the constructors (Str, Int, ...): they are typed at
// compile time and cost about the same as zerolog's native chain, unlike Any, which uses reflection.
type Field struct {
	tm   time.Time
	val  any
	Key  string
	str  string
	strs []string
	num  int64
	unum uint64
	flt  float64
	kind kind
}
