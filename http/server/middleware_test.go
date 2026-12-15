// No t.Parallel: titentest swaps the global telemetry providers and logger.
package server_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/attribute"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestStack_SecurityHeaders(t *testing.T) {
	defaults := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"Content-Security-Policy":      "default-src 'none'; frame-ancestors 'none'",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cache-Control":                "no-store",
		"X-XSS-Protection":             "",
		"Strict-Transport-Security":    "",
	}
	with := func(overrides map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range defaults {
			out[k] = v
		}
		for k, v := range overrides {
			out[k] = v
		}

		return out
	}
	relaxed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.Header().Del("Cache-Control")
		ok(w, r)
	})

	type args struct {
		handler http.HandlerFunc
		opts    []server.Option
		tls     bool
	}
	tests := []struct {
		name string
		args args
		want map[string]string
	}{
		{
			name: "given a plain HTTP request when served then the JSON API profile is set without HSTS",
			args: args{handler: ok},
			want: defaults,
		},
		{
			name: "given a TLS request when served then HSTS is added",
			args: args{handler: ok, tls: true},
			want: with(map[string]string{"Strict-Transport-Security": "max-age=63072000; includeSubDomains"}),
		},
		{
			name: "given WithHSTS when a plain request is served then HSTS is sent anyway",
			args: args{handler: ok, opts: []server.Option{server.WithHSTS()}},
			want: with(map[string]string{"Strict-Transport-Security": server.HSTSValue}),
		},
		{
			name: "given a route that relaxes headers when served then its values win",
			args: args{handler: relaxed},
			want: with(map[string]string{"Content-Security-Policy": "default-src 'self'", "Cache-Control": ""}),
		},
		{
			name: "given WithSecurityHeader overrides when served then they change, remove and add headers",
			args: args{handler: ok, opts: []server.Option{
				server.WithSecurityHeader("Cache-Control", "private, max-age=60"),
				server.WithSecurityHeader("X-Frame-Options", ""),
				server.WithSecurityHeader("Permissions-Policy", "camera=()"),
			}},
			want: with(map[string]string{"Cache-Control": "private, max-age=60", "X-Frame-Options": "", "Permissions-Policy": "camera=()"}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			titentest.New(t)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.args.tls {
				req.TLS = &tls.ConnectionState{}
			}

			rec := serve(t, newHandler(tt.args.handler, tt.args.opts...), req)

			got := map[string]string{}
			for k := range tt.want {
				got[k] = rec.Header().Get(k)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCorsPolicy_Middleware(t *testing.T) {
	credentialed := server.WithCORSConfig(server.CORS{AllowedOrigins: []string{"https://app.example.com"}, AllowCredentials: true})
	wildcard := server.WithCORSConfig(server.CORS{AllowedOrigins: []string{"*"}, AllowCredentials: true})

	type args struct {
		opts      []server.Option
		origin    string
		preflight bool
	}
	tests := []struct {
		name        string
		args        args
		wantStatus  int
		wantHeaders map[string]string
		wantVary    bool
	}{
		{
			name:        "given no CORS option when a cross-origin request arrives then no CORS headers are sent",
			args:        args{origin: "https://evil.example"},
			wantStatus:  http.StatusOK,
			wantHeaders: map[string]string{"Access-Control-Allow-Origin": ""},
		},
		{
			name:       "given an allowed origin when a request arrives then it is allowed with credentials",
			args:       args{opts: []server.Option{credentialed}, origin: "https://app.example.com"},
			wantStatus: http.StatusOK,
			wantHeaders: map[string]string{
				"Access-Control-Allow-Origin":      "https://app.example.com",
				"Access-Control-Allow-Credentials": "true",
				"Access-Control-Expose-Headers":    "X-Request-Id, X-Trace-Id",
			},
			wantVary: true,
		},
		{
			name:        "given an unlisted origin when a request arrives then it is not allowed",
			args:        args{opts: []server.Option{credentialed}, origin: "https://evil.example"},
			wantStatus:  http.StatusOK,
			wantHeaders: map[string]string{"Access-Control-Allow-Origin": ""},
			wantVary:    true,
		},
		{
			name:       "given an allowed origin when a preflight arrives then answers 204 with methods and max age",
			args:       args{opts: []server.Option{credentialed}, origin: "https://app.example.com", preflight: true},
			wantStatus: http.StatusNoContent,
			wantHeaders: map[string]string{
				"Access-Control-Allow-Origin":  "https://app.example.com",
				"Access-Control-Allow-Methods": "GET, HEAD, POST, PUT, PATCH, DELETE",
				"Access-Control-Max-Age":       "600",
			},
			wantVary: true,
		},
		{
			name:        "given an unlisted origin when a preflight arrives then answers 204 without allowing it",
			args:        args{opts: []server.Option{credentialed}, origin: "https://evil.example", preflight: true},
			wantStatus:  http.StatusNoContent,
			wantHeaders: map[string]string{"Access-Control-Allow-Origin": ""},
			wantVary:    true,
		},
		{
			name:        "given a wildcard with credentials when a request arrives then any origin is allowed without credentials",
			args:        args{opts: []server.Option{wildcard}, origin: "https://any.example"},
			wantStatus:  http.StatusOK,
			wantHeaders: map[string]string{"Access-Control-Allow-Origin": "*", "Access-Control-Allow-Credentials": ""},
			wantVary:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			titentest.New(t)
			method := map[bool]string{false: http.MethodGet, true: http.MethodOptions}[tt.args.preflight]
			req := httptest.NewRequest(method, "/", nil)
			req.Header.Set("Origin", tt.args.origin)
			req.Header.Set("Access-Control-Request-Method", map[bool]string{true: http.MethodPost}[tt.args.preflight])

			rec := serve(t, newHandler(http.HandlerFunc(ok), tt.args.opts...), req)

			got := map[string]string{}
			for k := range tt.wantHeaders {
				got[k] = rec.Header().Get(k)
			}
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantHeaders, got)
			assert.Equal(t, tt.wantVary, strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Origin"))
		})
	}
}

func TestStack_BodyLimit(t *testing.T) {
	readAll := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		_, _ = fmt.Fprint(w, len(b))
	})

	type args struct {
		size    int
		chunked bool
	}
	tests := []struct {
		name         string
		args         args
		wantStatus   int
		wantMessage  string
		wantRejected float64
	}{
		{
			name:       "given exactly 1 MiB when posted then it is accepted",
			args:       args{size: 1 << 20},
			wantStatus: http.StatusOK,
		},
		{
			name:         "given a declared length over 1 MiB when posted then it is rejected before the handler",
			args:         args{size: 1<<20 + 1},
			wantStatus:   http.StatusRequestEntityTooLarge,
			wantMessage:  "request body too large",
			wantRejected: 1,
		},
		{
			name:       "given an undeclared body over 1 MiB when read then the handler sees MaxBytesError",
			args:       args{size: 2 << 20, chunked: true},
			wantStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			req := httptest.NewRequest(http.MethodPost, "/", io.MultiReader(strings.NewReader(strings.Repeat("x", tt.args.size))))
			req.ContentLength = map[bool]int64{false: int64(tt.args.size), true: -1}[tt.args.chunked]

			rec := serve(t, newHandler(readAll), req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantMessage, messageOf(rec))
			tel.Metric("titen.http.server.rejected").Where("titen.reason", "body_too_large").HasCount(tt.wantRejected)
		})
	}
}

func TestStack_Deadline(t *testing.T) {
	t.Run("given no option when a request is served then its context has a 10s deadline", func(t *testing.T) {
		titentest.New(t)
		var deadline time.Duration
		h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			dl, _ := r.Context().Deadline()
			deadline = time.Until(dl)
			ok(w, r)
		}))

		serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil))

		assert.InDelta(t, float64(10*time.Second), float64(deadline), float64(time.Second))
	})

	t.Run("given a handler that gives up at the deadline without writing when served then answers 503", func(t *testing.T) {
		titentest.New(t)
		h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				ok(w, r)
			}
		}), server.WithRequestTimeout(200*time.Millisecond))
		start := time.Now()

		rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil))

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Less(t, time.Since(start), time.Second)
		assert.Equal(t, "request timed out", messageOf(rec))
	})
}

func TestRecoverPanic(t *testing.T) {
	t.Run("given a panicking handler when served then answers 500 without the panic value and records it", func(t *testing.T) {
		tt := titentest.New(t)
		mux := http.NewServeMux()
		mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("db password is hunter2") })

		rec := serve(t, newHandler(mux), httptest.NewRequest(http.MethodGet, "/boom", nil))

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		assert.Equal(t, "internal server error", messageOf(rec))
		assert.NotContains(t, rec.Body.String(), "hunter2")
		assert.Equal(t, "1", rec.Header().Get(titen.KeepHeader))
		tt.Span("GET /boom").IsError(true).HasEvent("exception").HasAttr("http.response.status_code", 500)
		tt.Metric("http.server.request.duration").Where("http.response.status_code", 500).HasCount(1)
		line := tt.Logs().Line("panic recovered")
		assert.Equal(t, "error", line["level"])
		assert.Contains(t, line["stack"], "TestRecoverPanic")
		assert.EqualValues(t, 500, tt.Logs().Line("request")["status"])
	})

	t.Run("given a handler panicking with ErrAbortHandler when served then the panic is re-raised", func(t *testing.T) {
		titentest.New(t)
		h := newHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))

		assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		})
	})
}

func TestStack_RequestID(t *testing.T) {
	type args struct {
		header string
		opts   []server.Option
	}
	tests := []struct {
		name   string
		args   args
		wantID func(t *testing.T, got string)
	}{
		{name: "given a valid incoming ID when served then it is kept", args: args{header: "req-123_abc"}, wantID: isID("req-123_abc")},
		{name: "given an ID with a space when served then a UUIDv7 replaces it", args: args{header: "has space"}, wantID: isUUIDv7},
		{name: "given an ID with a quote when served then a UUIDv7 replaces it", args: args{header: "inject\"quote"}, wantID: isUUIDv7},
		{name: "given an ID over 128 chars when served then a UUIDv7 replaces it", args: args{header: strings.Repeat("a", 129)}, wantID: isUUIDv7},
		{name: "given no ID when served then a UUIDv7 is generated", wantID: isUUIDv7},
		{
			name:   "given a generator when served without an ID then the generator names the request",
			args:   args{opts: []server.Option{server.WithRequestIDGenerator(func() string { return "ord-1" })}},
			wantID: isID("ord-1"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			var seen string
			h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen = server.RequestID(r.Context())
				ok(w, r)
			}), tt.args.opts...)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("X-Request-ID", tt.args.header)

			got := serve(t, h, req).Header().Get("X-Request-Id")

			tt.wantID(t, got)
			assert.Equal(t, got, seen)
			assert.Equal(t, got, tel.Logs().Line("request")["request_id"])
			span := tel.Span("GET")
			span.HasAttr(server.RequestIDAttr, got)
			assert.NotEqual(t, span.Raw().SpanContext().TraceID().String(), got)
		})
	}
}

func TestRequestID(t *testing.T) {
	t.Run("given an incoming ID when a handler logs then titen.RequestID and every line carry it once", func(t *testing.T) {
		tt := titentest.New(t)
		var fromCore string
		h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fromCore = titen.RequestID(r.Context())
			log.Info(r.Context(), "charging card")
			ok(w, r)
		}))
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Request-Id", "req-777")

		serve(t, h, req)

		raw, err := json.Marshal(tt.Logs().Line("request"))
		assert.NoError(t, err)
		assert.Equal(t, "req-777", fromCore)
		assert.Equal(t, "req-777", tt.Logs().Line("charging card")["request_id"])
		assert.Equal(t, 1, strings.Count(string(raw), `"request_id"`))
		assert.Contains(t, tt.Spans()[0].Attributes(), attribute.String(server.RequestIDAttr, "req-777"))
	})
}

func TestOtelLayer(t *testing.T) {
	t.Run("given a ServeMux pattern when served then it names the span, metric and log line", func(t *testing.T) {
		tt := titentest.New(t)
		mux := http.NewServeMux()
		mux.HandleFunc("GET /orders/{id}", ok)

		serve(t, newHandler(mux), httptest.NewRequest(http.MethodGet, "/orders/o_42", nil))

		tt.Span("GET /orders/{id}").HasAttr("http.route", "/orders/{id}").HasAttr("http.response.status_code", 200)
		tt.Metric("http.server.request.duration").Where("http.route", "/orders/{id}").HasCount(1)
		assert.Equal(t, "/orders/{id}", tt.Logs().Line("request")["route"])
	})

	t.Run("given a traced request when served then X-Trace-Id carries the span's trace ID", func(t *testing.T) {
		tt := titentest.New(t)
		mux := http.NewServeMux()
		mux.HandleFunc("GET /orders/{id}", ok)

		rec := serve(t, newHandler(mux), httptest.NewRequest(http.MethodGet, "/orders/o_42", nil))

		traceID := tt.Span("GET /orders/{id}").Raw().SpanContext().TraceID().String()
		assert.Equal(t, traceID, rec.Header().Get(server.TraceIDHeader))
		assert.Equal(t, traceID, tt.Logs().Line("request")["trace_id"], "the header matches the log line")
	})

	t.Run("given a router calling SetRoute when served then the route names the span", func(t *testing.T) {
		tt := titentest.New(t)
		h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			server.SetRoute(r.Context(), "/users/:id")
			ok(w, r)
		}))

		serve(t, h, httptest.NewRequest(http.MethodGet, "/users/7", nil))

		tt.Span("GET /users/:id").HasAttr("http.route", "/users/:id")
	})

	t.Run("given 200 made-up methods when served then they share one _OTHER series", func(t *testing.T) {
		tt := titentest.New(t)
		h := newHandler(http.HandlerFunc(ok))

		for i := range 200 {
			serve(t, h, httptest.NewRequest(fmt.Sprintf("M%dX", i), "/", nil))
		}

		m := tt.Metric("http.server.request.duration").Exists()
		assert.LessOrEqual(t, m.SeriesCount(), 2)
		m.Where("http.request.method", "_OTHER").HasCount(200)
		methods := map[any]int{}
		for _, l := range tt.Logs().Lines() {
			methods[l["method"]]++
		}
		assert.Equal(t, map[any]int{"_OTHER": 200}, methods)
	})
}

func TestStack_CanonicalLog(t *testing.T) {
	t.Run("given a request with log.Add fields when served then one line carries them and no secrets", func(t *testing.T) {
		tt := titentest.New(t)
		mux := http.NewServeMux()
		mux.HandleFunc("POST /orders", func(w http.ResponseWriter, r *http.Request) {
			log.Add(r.Context(), log.Str("order_id", "o_1"), log.Stringer("amount", stringer("125000.50")))
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("created"))
		})
		req := httptest.NewRequest(http.MethodPost, "/orders?token=sekret-query", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer sekret-token")
		req.RemoteAddr = "203.0.113.9:4242"

		serve(t, newHandler(mux), req)

		line := tt.Logs().Line("request")
		span := tt.Span("POST /orders")
		assert.Equal(t, "info", line["level"])
		assert.Equal(t, "POST", line["method"])
		assert.Equal(t, "/orders", line["route"])
		assert.EqualValues(t, 201, line["status"])
		assert.EqualValues(t, 7, line["bytes"])
		assert.Equal(t, "203.0.113.9", line["client_ip"])
		assert.Equal(t, "o_1", line["order_id"])
		assert.Equal(t, "125000.50", line["amount"])
		assert.Equal(t, span.Raw().SpanContext().TraceID().String(), line["trace_id"])
		assert.Contains(t, line, "duration_ms")
		span.HasAttr(server.RequestIDAttr, line["request_id"]).LacksAttr("http.request.header.authorization")
		tt.Logs().Lacks("sekret-token").Lacks("sekret-query").Lacks("Authorization")
		assert.Len(t, tt.Logs().Lines(), 1)
	})

	type args struct {
		status int
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a 200 when logged then the line is info", args: args{status: 200}, want: "info"},
		{name: "given a 404 when logged then the line is warn", args: args{status: 404}, want: "warn"},
		{name: "given a 503 when logged then the line is error", args: args{status: 503}, want: "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.args.status) }))

			serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil))

			assert.Equal(t, tt.want, tel.Logs().Line("request")["level"])
		})
	}
}

func TestResponseWriter_WriteHeader(t *testing.T) {
	keep := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		titen.KeepTrace(r.Context())
		ok(w, r)
	})

	type args struct {
		handler    http.HandlerFunc
		tracestate string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given a 5xx when written then KeepHeader is set",
			args: args{handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }},
			want: "1",
		},
		{
			name: "given a 200 on a dropped trace when written then KeepHeader is not set",
			args: args{handler: ok},
		},
		{
			name: "given a trace an upstream asked to keep when written then KeepHeader is set",
			args: args{handler: ok, tracestate: "titen=k"},
			want: "1",
		},
		{
			name: "given a handler that keeps its trace when written then KeepHeader is set",
			args: args{handler: keep},
			want: "1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			titentest.New(t)
			tel, err := titen.Setup(context.Background(), titen.WithoutExporters(), titen.WithoutRuntimeMetrics(),
				titen.WithLogWriter(io.Discard), titen.WithSampling(titen.SamplingConfig{Mode: titen.SamplingTail, Ratio: 0.0001}))
			assert.NoError(t, err)
			t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
			req.Header.Set("Tracestate", tt.args.tracestate)

			rec := serve(t, newHandler(tt.args.handler), req)

			assert.Equal(t, tt.want, rec.Header().Get(titen.KeepHeader))
		})
	}
}

func TestClientIP(t *testing.T) {
	type args struct {
		opts       []server.Option
		remoteAddr string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given no trusted proxies when X-Forwarded-For is sent then the TCP peer is the client",
			args: args{remoteAddr: "10.1.2.3:5555"},
			want: "10.1.2.3",
		},
		{
			name: "given a trusted peer when X-Forwarded-For is sent then the rightmost untrusted hop is the client",
			args: args{opts: []server.Option{server.WithTrustedProxies("10.0.0.0/8")}, remoteAddr: "10.1.2.3:5555"},
			want: "1.2.3.4",
		},
		{
			name: "given every hop but the first trusted when X-Forwarded-For is sent then the first hop is the client",
			args: args{opts: []server.Option{server.WithTrustedProxies("10.0.0.0/8", "1.2.3.4")}, remoteAddr: "10.1.2.3:5555"},
			want: "6.6.6.6",
		},
		{
			name: "given an untrusted peer when X-Forwarded-For is sent then the peer is the client",
			args: args{opts: []server.Option{server.WithTrustedProxies("10.0.0.0/8")}, remoteAddr: "8.8.8.8:1"},
			want: "8.8.8.8",
		},
		{
			name: "given an invalid trusted proxy when X-Forwarded-For is sent then the list is ignored",
			args: args{opts: []server.Option{server.WithTrustedProxies("10.0.0.0/8", "nope")}, remoteAddr: "10.1.2.3:5555"},
			want: "10.1.2.3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			var got, header string
			h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = server.ClientIP(r.Context())
				header = r.Header.Get(server.ClientIPHeader)
				ok(w, r)
			}), tt.args.opts...)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.args.remoteAddr
			req.Header.Set("X-Forwarded-For", "6.6.6.6, 1.2.3.4")
			req.Header.Set(server.ClientIPHeader, "9.9.9.9")

			serve(t, h, req)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want, header)
			assert.Equal(t, tt.want, tel.Logs().Line("request")["client_ip"])
			tel.Span("GET").HasAttr("client.address", tt.want)
		})
	}
}

func TestStack_LimitInFlight(t *testing.T) {
	t.Run("given every slot busy when another request arrives then it is shed fast with 503 and slots come back", func(t *testing.T) {
		tt := titentest.New(t)
		release := make(chan struct{})
		var started sync.WaitGroup
		started.Add(2)
		var calls atomic.Int64
		h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) <= 2 {
				started.Done()
				<-release
			}
			ok(w, r)
		}), server.WithMaxInFlight(2))
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil)) })
		}
		started.Wait()
		start := time.Now()

		rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil))

		elapsed := time.Since(start)
		close(release)
		wg.Wait()
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Equal(t, "1", rec.Header().Get("Retry-After"))
		assert.Less(t, elapsed, 200*time.Millisecond)
		assert.Equal(t, "1", rec.Header().Get(titen.KeepHeader))
		tt.Metric("titen.http.server.rejected").Where("titen.reason", "overloaded").HasCount(1)
		assert.Equal(t, http.StatusOK, serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil)).Code)
	})

	t.Run("given a request in flight when the gauge is read then it counts one, then zero after", func(t *testing.T) {
		tt := titentest.New(t)
		inside, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		h := newHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(inside)
			<-release
			ok(w, r)
		}))

		go func() {
			serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
			close(done)
		}()

		<-inside
		tt.Metric("http.server.active_requests").Exists().HasCount(1)
		close(release)
		<-done
		tt.Metric("http.server.active_requests").HasCount(0)
	})
}

func TestMiddleware(t *testing.T) {
	t.Run("given a plain handler when wrapped then it runs instrumented with security headers", func(t *testing.T) {
		tt := titentest.New(t)
		var instrumented bool
		h := server.Middleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			instrumented = server.Instrumented(r.Context())
			ok(w, r)
		}))

		rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/", nil))

		assert.True(t, instrumented)
		assert.False(t, server.Instrumented(context.Background()))
		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		tt.Span("GET")
	})
}

func TestServer_Handler(t *testing.T) {
	t.Run("given DefaultServeMux when /debug/pprof is requested on the public handler then it is hidden", func(t *testing.T) {
		titentest.New(t)
		h := server.New(http.DefaultServeMux, server.WithoutAdmin()).Handler()

		rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))

		assert.Equal(t, http.StatusNotFound, rec.Code)
	})
}

// isID checks that the request ID is want.
func isID(want string) func(t *testing.T, got string) {
	return func(t *testing.T, got string) {
		t.Helper()

		assert.Equal(t, want, got)
	}
}

// isUUIDv7 checks that the request ID is a generated UUIDv7.
func isUUIDv7(t *testing.T, got string) {
	t.Helper()

	id, err := uuid.FromString(got)
	assert.NoError(t, err)
	assert.Equal(t, byte(7), id.Version())
}
