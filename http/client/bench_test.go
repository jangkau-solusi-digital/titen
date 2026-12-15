package client_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/http/client"
)

// Benchmarks: one GET of a small JSON body from a local httptest server, read and closed.
//   - Raw:        a bare *http.Transport (BaseTransport) — the floor.
//   - ChainNoop:  the full titen chain with OTel globals unset (no-op tracer/meter).
//   - ChainTiten: the full chain after titen.Setup (tail sampling, SDK metrics, no exporters, info logs); each
//     attempt span is its own local root, so the sampler decides it per request.

func benchServer(b *testing.B) *httptest.Server {
	b.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"o_1","status":"paid","amount":"12345.50"}`)
	}))
	b.Cleanup(srv.Close)
	return srv
}

func benchGet(b *testing.B, c *http.Client, url string) {
	b.Helper()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			b.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			b.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func BenchmarkRaw(b *testing.B) {
	srv := benchServer(b)
	benchGet(b, &http.Client{Transport: client.BaseTransport()}, srv.URL+"/orders/o_1")
}

func BenchmarkChainNoop(b *testing.B) {
	srv := benchServer(b)
	benchGet(b, client.New(), srv.URL+"/orders/o_1")
}

func BenchmarkChainTiten(b *testing.B) {
	prevTP, prevMP := otel.GetTracerProvider(), otel.GetMeterProvider()
	tel, err := titen.Setup(context.Background(), titen.WithoutExporters(), titen.WithoutRuntimeMetrics(),
		titen.WithLogWriter(io.Discard), titen.WithLogLevel(zerolog.InfoLevel))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		_ = tel.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
	})
	benchGet(b, client.New(), benchServer(b).URL+"/orders/o_1")
}
