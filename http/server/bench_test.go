package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
)

// BenchmarkMiddleware compares a bare ServeMux with the full titen stack (recovery, request ID, otelhttp span +
// metrics, canonical log line, security headers, body limit, deadline, bulkhead) under titen.Setup's default tail
// sampling, logging to io.Discard; "titen+bodylog" adds body logging.
func BenchmarkMiddleware(b *testing.B) {
	tel, err := titen.Setup(context.Background(), titen.WithoutExporters(), titen.WithoutRuntimeMetrics(),
		titen.WithLogWriter(io.Discard))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = tel.Shutdown(context.Background()) })

	mux := http.NewServeMux()
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		log.Add(r.Context(), log.Str("order_id", r.PathValue("id")))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"o_1"}`))
	})
	full := server.New(mux, server.WithoutAdmin(), server.WithoutBodyLogging()).Handler()
	bodyLog := server.New(mux, server.WithoutAdmin(), server.WithBodyLogging(server.BodyLogConfig{})).Handler()

	for _, bc := range []struct {
		h    http.Handler
		name string
	}{{mux, "bare"}, {full, "titen"}, {bodyLog, "titen+bodylog"}} {
		b.Run(bc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, "/orders/o_1", nil)
			b.ReportAllocs()
			for b.Loop() {
				bc.h.ServeHTTP(httptest.NewRecorder(), req)
			}
		})
	}
}
