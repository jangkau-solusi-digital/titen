package server

import (
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"

	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"go.opentelemetry.io/otel/codes"

	"github.com/jangkau-solusi-digital/titen/log"
)

// recoverPanic turns a handler panic into a JSON 500 (never echoing the panic value), logs it with the stack and
// records it on the server span as an exception. http.ErrAbortHandler is re-panicked: it is net/http's way to abort
// a response on purpose.
func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer recoverTo500(w, r)
		next.ServeHTTP(w, r)
	})
}

// recoverTo500 is deferred directly, so its recover() sees the handler's panic.
func recoverTo500(w http.ResponseWriter, r *http.Request) {
	v := recover()
	if v == nil {
		return
	}

	if isAbort(v) {
		panic(v)
	}

	ctx := r.Context()
	stack := debug.Stack()
	err := fmt.Errorf("panic: %v", v)

	span := trace.SpanFromContext(ctx)
	span.RecordError(err, trace.WithAttributes(semconv.ExceptionStacktrace(string(stack))))
	span.SetStatus(codes.Error, "panic")
	log.Error(ctx, "panic recovered", log.Err(err), log.Str("stack", string(stack)))

	if st := stateFrom(ctx); !st.w.wroteHeader {
		writeMiddlewareError(w, r, http.StatusInternalServerError, ReasonPanic, "internal server error")
	}
}

// recoverOuter is the last line of defence in entry: it catches panics from the outer layers themselves (handler
// panics are recovered further in, inside the span, so the span and metrics see the 500).
func recoverOuter(rw *responseWriter, r *http.Request) {
	v := recover()
	if v == nil {
		return
	}

	if isAbort(v) {
		panic(v)
	}

	log.Error(r.Context(), "panic recovered", log.Str("panic", fmt.Sprint(v)), log.Str("stack", string(debug.Stack())))

	if !rw.wroteHeader {
		writeMiddlewareError(rw, r, http.StatusInternalServerError, ReasonPanic, "internal server error")
	}
}

func isAbort(v any) bool {
	err, ok := v.(error)
	return ok && errors.Is(err, http.ErrAbortHandler)
}
