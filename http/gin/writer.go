package titengin

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

var _ gin.ResponseWriter = (*writer)(nil)

// writer sends gin's writes through the titen stack's response writer (status, KeepHeader, deadline, body logging
// and panic handling all look at it), while gin's own writer underneath keeps tracking status and size for
// c.Writer.Status().
type writer struct {
	gin.ResponseWriter
	w http.ResponseWriter
}

// Header implements http.ResponseWriter.
func (w *writer) Header() http.Header { return w.w.Header() }

// WriteHeader records the status; gin writes it with the first body write, as it expects.
func (w *writer) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
}

// WriteHeaderNow writes the recorded status if nothing has been written yet.
func (w *writer) WriteHeaderNow() {
	if !w.Written() {
		w.w.WriteHeader(w.Status())
	}
}

// Write writes the status if needed, then the body.
func (w *writer) Write(b []byte) (int, error) {
	w.WriteHeaderNow()
	return w.w.Write(b)
}

// WriteString implements io.StringWriter.
func (w *writer) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

// Flush writes the status if needed and flushes the underlying writer when it supports it.
func (w *writer) Flush() {
	w.WriteHeaderNow()

	if f, ok := w.w.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the stack's writer.
func (w *writer) Unwrap() http.ResponseWriter { return w.w }
