package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jangkau-solusi-digital/titen/http/server"
)

// stringer is a fmt.Stringer for log.Stringer fields.
type stringer string

// String implements fmt.Stringer.
func (s stringer) String() string { return string(s) }

func ok(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func serve(t *testing.T, h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func newHandler(h http.Handler, opts ...server.Option) http.Handler {
	return server.New(h, append([]server.Option{server.WithoutAdmin()}, opts...)...).Handler()
}

// messageOf returns the "message" of a JSON response body, "" when there is none.
func messageOf(rec *httptest.ResponseRecorder) string {
	var body struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)

	return body.Message
}
