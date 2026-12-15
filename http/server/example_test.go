package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// A complete service: telemetry first, then the server, which serves until SIGTERM and then drains. This is the
// README's main.go.
func Example() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "server stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		log.Add(r.Context(), log.Str("order_id", r.PathValue("id"))) // on the request's log line
		server.WriteResponse(w, http.StatusOK, server.Response{Message: "ok"})
	})

	srv := server.New(mux,
		server.WithReadinessCheck("db", func(context.Context) error {
			return nil // ping your database here
		}),
	)

	return srv.Run(ctx) // :8080 + admin :9090 until SIGTERM, then drains
}

// New wraps any http.Handler; Handler returns the wrapped handler, handy with httptest.
func ExampleNew() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("pong")) })

	srv := server.New(mux, server.WithAddr(":8081"), server.WithRequestTimeout(3*time.Second))

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ping", nil))
	fmt.Println(rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	// Output: 200 pong no-store
}

// Middleware gives you the same stack for your own http.Server.
func ExampleMiddleware() {
	h := server.Middleware()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	fmt.Println(rec.Code, rec.Header().Get("X-Frame-Options"))
	// Output: 204 DENY
}

// WithRateLimit is the quick, per-replica limit.
func ExampleWithRateLimit() {
	h := server.New(http.NotFoundHandler(), server.WithRateLimit(1, 1)).Handler()

	for range 2 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		fmt.Printf("%d Retry-After=%q\n", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Output:
	// 404 Retry-After=""
	// 429 Retry-After="1"
}

// WithRateLimiter takes any ratelimit.Limiter. In production that is usually a shared store, so the limit holds
// across replicas, for example titenredis.NewLimiter(rdb, ratelimit.PerMinute(600, 50)) from the redis module.
// Here an in-memory limiter keyed by API key stands in for it.
func ExampleWithRateLimiter() {
	limiter := ratelimit.NewMemory(ratelimit.PerMinute(600, 50))

	srv := server.New(http.NotFoundHandler(),
		server.WithRateLimiter(limiter),
		server.WithRateLimitKey(func(r *http.Request) string { return r.Header.Get("X-Api-Key") }),
		server.WithRateLimitFailClosed(), // a store outage answers 503 instead of letting everything through
	)
	_ = srv
}

// WithBodyLogging puts allowlisted headers and redacted, truncated bodies on the canonical log line. It is on by
// default in dev mode; here it is forced on, with an extra key to redact and a bigger cap.
func ExampleWithBodyLogging() {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		ctx := log.With(r.Context(), log.Str("tenant", "acme")) // also lands on the request's line
		log.Add(ctx, log.Str("user_id", "u_1"))

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"..."}`)) // logged as "[REDACTED]"
	})

	srv := server.New(mux, server.WithBodyLogging(server.BodyLogConfig{
		Headers:    []string{"User-Agent", "Content-Type", "X-Tenant-Id"},
		RedactKeys: []string{"email"},
		MaxBytes:   8 << 10,
	}))
	_ = srv
}

// WriteResponse answers in the same shape as titen's own endpoints and errors, so clients parse one body everywhere.
func ExampleWriteResponse() {
	rec := httptest.NewRecorder()
	server.WriteResponse(rec, http.StatusCreated, server.Response{
		Message: "order created",
		Data:    map[string]string{"id": "o_1"},
	})

	fmt.Print(rec.Code, " ", rec.Body.String())
	// Output: 201 {"message":"order created","data":{"id":"o_1"},"errors":[]}
}

// WriteError lists per-field problems in errors.
func ExampleWriteError() {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.WriteError(w, r, http.StatusUnprocessableEntity, "invalid request",
			server.ResponseError{Key: "email", Message: "must be an email"})
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/signup", nil))

	fmt.Print(rec.Code, " ", rec.Body.String())
	// Output: 422 {"message":"invalid request","data":{},"errors":[{"key":"email","message":"must be an email"}]}
}

// Behind a load balancer, trust its network so the client IP (and the rate limit key) comes from
// X-Forwarded-For instead of being the balancer's address.
func ExampleWithTrustedProxies() {
	h := server.New(
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			fmt.Println(server.ClientIP(r.Context()))
		}),
		server.WithTrustedProxies("10.0.0.0/8"),
	).Handler()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.1.2.3:41000"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	h.ServeHTTP(httptest.NewRecorder(), req)
	// Output: 203.0.113.7
}

// WithCORS lets browser apps on the listed origins call the API; every other origin gets no CORS headers.
func ExampleWithCORS() {
	h := server.New(http.NotFoundHandler(), server.WithCORS("https://app.example.com")).Handler()

	for _, origin := range []string{"https://app.example.com", "https://evil.example.com"} {
		req := httptest.NewRequest(http.MethodGet, "/orders", nil)
		req.Header.Set("Origin", origin)

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		fmt.Printf("%s -> %q\n", origin, rec.Header().Get("Access-Control-Allow-Origin"))
	}
	// Output:
	// https://app.example.com -> "https://app.example.com"
	// https://evil.example.com -> ""
}

// WithDrain fits the shutdown to your platform: here a 10s drain delay for a slow load balancer and 20s for
// in-flight requests, inside a 30s terminationGracePeriodSeconds.
func ExampleWithDrain() {
	srv := server.New(http.NotFoundHandler(), server.WithDrain(10*time.Second, 20*time.Second))
	_ = srv // srv.Run(ctx) returns at most 30s after ctx is cancelled
}
