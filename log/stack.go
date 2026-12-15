package log

import (
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/rs/zerolog"
)

const (
	// maxStackDepth bounds how many frames a stack field shows.
	maxStackDepth = 32

	// maxUnwrap bounds how deep an error chain is searched for an origin stack (guards against cycles).
	maxUnwrap = 64
)

// Frames of these packages are skipped at the top of a call-site stack: they are the logging machinery, not
// the code that logged.
var loggingFrames = []string{
	"github.com/rs/zerolog",
	"github.com/jangkau-solusi-digital/titen/log.",
	"github.com/jangkau-solusi-digital/titen.",
}

// noStacks turns the stack field on error lines off (Config.Stack false, applied by Setup). Its zero value keeps
// stacks on, so no initialisation is needed.
var noStacks atomic.Bool

// stacker is an error that remembers where it was created (WithStack, and other libraries using the same shape).
type stacker interface {
	Stack() []uintptr
}

// stackTracer is the uintptr flavour of pkg/errors' StackTrace method (titen.PanicError implements it).
type stackTracer interface {
	StackTrace() []uintptr
}

// stackError is an error annotated with the stack of the WithStack call.
type stackError struct {
	err error
	pcs []uintptr
}

// WithStack annotates err with the stack trace of the caller, so an error line logged later, far from where
// things went wrong, shows where the error was created. It returns nil for nil, and err unchanged when err (or
// an error it wraps) already carries a stack. errors.Is, errors.As and errors.Unwrap see through it.
//
//	if err := row.Scan(&o.ID); err != nil {
//		return log.WithStack(fmt.Errorf("scan order: %w", err))
//	}
func WithStack(err error) error {
	if err == nil || originStack(err) != nil {
		return err
	}

	return &stackError{err: err, pcs: callers(3, maxStackDepth)}
}

// Error implements error.
func (e *stackError) Error() string { return e.err.Error() }

// Unwrap returns the annotated error.
func (e *stackError) Unwrap() error { return e.err }

// Stack returns the program counters captured by WithStack.
func (e *stackError) Stack() []uintptr { return e.pcs }

// withStack asks e to add a stack field when an error is attached with Err.
func withStack(e *zerolog.Event) *zerolog.Event {
	if !noStacks.Load() {
		return e.Stack()
	}

	return e
}

// marshalStack is installed as zerolog.ErrorStackMarshaler. It prefers the stack the error carries (where it
// was created) and falls back to where it is being logged.
func marshalStack(err error) any {
	if err == nil {
		return nil
	}

	if pcs := originStack(err); pcs != nil {
		return formatStack(pcs, false)
	}

	return formatStack(callers(3, 2*maxStackDepth), true)
}

// originStack returns the innermost stack carried by err or an error it wraps, or nil.
func originStack(err error) []uintptr {
	var found []uintptr

	for range maxUnwrap {
		if err == nil {
			return found
		}

		if pcs := stackOf(err); len(pcs) > 0 {
			found = pcs
		}

		switch u := err.(type) { //nolint:errorlint // walking the chain by hand: the innermost stack wins
		case interface{ Unwrap() error }:
			err = u.Unwrap()
		case interface{ Unwrap() []error }:
			return firstStack(u.Unwrap(), found)
		default:
			return found
		}
	}

	return found
}

// firstStack returns the origin stack of the first joined error that has one, else fallback.
func firstStack(errs []error, fallback []uintptr) []uintptr {
	for _, e := range errs {
		if pcs := originStack(e); pcs != nil {
			return pcs
		}
	}

	return fallback
}

// stackOf returns the stack err itself carries, if it has one of the known shapes.
func stackOf(err error) []uintptr {
	switch e := err.(type) { //nolint:errorlint // only this link of the chain; originStack unwraps
	case stacker:
		return e.Stack()
	case stackTracer:
		return e.StackTrace()
	}

	return reflectStackTrace(err)
}

// reflectStackTrace reads pkg/errors-style StackTrace methods, whose result is a named slice of uintptr-based
// frames ([]errors.Frame), without importing those packages.
func reflectStackTrace(err error) []uintptr {
	m := reflect.ValueOf(err).MethodByName("StackTrace")
	if !m.IsValid() {
		return nil
	}

	t := m.Type()
	if t.NumIn() != 0 || t.NumOut() != 1 || t.Out(0).Kind() != reflect.Slice || t.Out(0).Elem().Kind() != reflect.Uintptr {
		return nil
	}

	frames := m.Call(nil)[0]
	pcs := make([]uintptr, frames.Len())
	for i := range pcs {
		pcs[i] = uintptr(frames.Index(i).Uint())
	}

	return pcs
}

// callers captures up to n return addresses, skipping skip frames (runtime.Callers counts as one).
func callers(skip, n int) []uintptr {
	pcs := make([]uintptr, n)

	return pcs[:runtime.Callers(skip, pcs)]
}

// formatStack renders one "package.Function dir/file.go:line" per line, at most maxStackDepth frames, without
// runtime frames. With trimLogging it also drops the logging machinery at the top of the stack.
func formatStack(pcs []uintptr, trimLogging bool) string {
	var b strings.Builder

	frames := runtime.CallersFrames(pcs)
	written := 0

	for written < maxStackDepth {
		f, more := frames.Next()

		switch {
		case f.Function == "" || strings.HasPrefix(f.Function, "runtime."):
		case trimLogging && isLoggingFrame(f.Function):
		default:
			trimLogging = false
			writeFrame(&b, f)
			written++
		}

		if !more {
			break
		}
	}

	return strings.TrimSuffix(b.String(), "\n")
}

// writeFrame appends one compact frame line.
func writeFrame(b *strings.Builder, f runtime.Frame) {
	b.WriteString(lastSegments(f.Function, 1))
	b.WriteByte(' ')
	b.WriteString(lastSegments(f.File, 2))
	b.WriteByte(':')
	b.WriteString(strconv.Itoa(f.Line))
	b.WriteByte('\n')
}

// isLoggingFrame reports whether fn belongs to zerolog or titen's own logging path.
func isLoggingFrame(fn string) bool {
	for _, p := range loggingFrames {
		if strings.HasPrefix(fn, p) {
			return true
		}
	}

	return false
}

// lastSegments keeps the last n slash-separated segments of a path ("a/b/c.go", 2 → "b/c.go").
func lastSegments(path string, n int) string {
	i := len(path)
	for range n {
		i = strings.LastIndexByte(path[:i], '/')
		if i < 0 {
			return path
		}
	}

	return path[i+1:]
}
