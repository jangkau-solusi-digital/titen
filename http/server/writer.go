package server

import (
	"bufio"
	"net"
	"net/http"

	"github.com/jangkau-solusi-digital/titen"
)

var (
	_ http.ResponseWriter = (*responseWriter)(nil)
	_ http.Flusher        = (*responseWriter)(nil)
	_ http.Hijacker       = (*responseWriter)(nil)
)

// responseWriter records status and size, sets titen.KeepHeader before the header is written and, with body
// logging on, keeps the first bytes of the response body.
type responseWriter struct {
	http.ResponseWriter
	st          *reqState
	body        *capture // nil unless body logging is on
	bytes       int64
	status      int
	wroteHeader bool
}

// WriteHeader records the status for telemetry and sets the keep-trace header before the headers are sent.
func (w *responseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}

	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code) // informational (103 Early Hints): the final status is still to come
		return
	}

	w.wroteHeader = true
	w.status = code

	if code >= http.StatusInternalServerError || (w.st.spanCtx != nil && titen.TraceKept(w.st.spanCtx)) {
		// Tells a titen client upstream that this trace is kept, so it keeps its side of the trace too.
		w.Header().Set(titen.KeepHeader, "1")
	}

	w.ResponseWriter.WriteHeader(code)
}

// Write writes the status if needed, then the body, counting bytes (and capturing them for body logging).
func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}

	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)

	if w.body != nil {
		w.body.write(b[:n])
	}

	return n, err
}

// Flush implements http.Flusher (streaming, SSE).
func (w *responseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}

	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack implements http.Hijacker (WebSocket).
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// Unwrap lets http.ResponseController reach the underlying writer (deadlines, full duplex).
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// statusCode is what the client received: 200 when the handler wrote nothing.
func (w *responseWriter) statusCode() int {
	if !w.wroteHeader {
		return http.StatusOK
	}

	return w.status
}
