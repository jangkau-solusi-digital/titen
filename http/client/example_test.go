package client_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// fetch is a typical call site: send, redact transport errors, turn non-2xx into errors, read the body.
func fetch(ctx context.Context, hc *http.Client, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}

	resp, err := hc.Do(req)
	if err != nil {
		return "", client.RedactError(err)
	}
	defer resp.Body.Close()

	if err := client.CheckStatus(resp); err != nil {
		return "", err
	}

	b, err := io.ReadAll(resp.Body)

	return string(b), err
}

// A complete program: telemetry first, then one named client for the downstream, shut down before telemetry.
// This is the README's main.go.
func Example() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		log.Error(ctx, "charge lookup failed", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	hc := client.New(client.WithName("payments")) // one per downstream, reused for every call
	defer func() { _ = client.Shutdown(context.WithoutCancel(ctx), hc) }()

	// Names the span "GET /v1/charges/{id}" and groups metrics by url.template.
	ctx = client.WithRoute(ctx, "/v1/charges/{id}")
	req, err := http.NewRequestWithContext(ctx,
		http.MethodGet,
		"https://payments.example.com/v1/charges/ch_1",
		nil,
	)
	if err != nil {
		return errs.Wrap(err, "build request")
	}

	resp, err := hc.Do(req)
	if err != nil {
		return errs.Wrap(client.RedactError(err), "get charge") // the raw URL may carry secrets
	}
	defer resp.Body.Close()

	if err := client.CheckStatus(resp); err != nil { // a non-2xx becomes a *client.StatusError
		return errs.Wrap(err, "get charge")
	}

	charge, err := io.ReadAll(resp.Body)
	if err != nil {
		return errs.Wrap(err, "read charge")
	}
	log.Info(ctx, "charge loaded", log.Int("bytes", len(charge)))

	return nil
}

// Example_callSite runs the typical call site against a test server.
func Example_callSite() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"ch_1","status":"paid"}`)
	}))
	defer srv.Close()

	// One client per downstream, built after titen.Setup and reused for every call.
	hc := client.New()
	defer func() { _ = client.Shutdown(context.Background(), hc) }()

	body, err := fetch(context.Background(), hc, srv.URL+"/v1/charges/ch_1")
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println(body)
	// Output: {"id":"ch_1","status":"paid"}
}

func ExampleNew() {
	hc := client.New(
		client.WithTimeout(2*time.Second, 6*time.Second), // per attempt, total
		client.WithMaxResponseBytes(1<<20),               // 1 MiB
	)

	// No http.Client.Timeout: timeouts are context deadlines, so they compose with the caller's.
	fmt.Println(hc.Timeout)
	// Output: 0s
}

func ExampleTransport() {
	// Third-party SDKs take an *http.Client or a RoundTripper. This SDK retries on its own, so titen doesn't.
	rt := client.Transport(client.WithoutRetry())
	sdkClient := &http.Client{Transport: rt}

	// The SDK client gets spans, metrics, the breaker and the timeouts. Shut the transport down on exit.
	defer func() { _ = client.ShutdownTransport(context.Background(), rt) }()

	fmt.Println(sdkClient.Transport != nil)
	// Output: true
}

func ExampleWithRetry() {
	hc := client.New(
		client.WithRetry(retry.Config{MaxAttempts: 4}),
		client.WithRetryStatuses(500, 502, 503, 504), // also retry 500; the server must be idempotent for that
	)

	// POST isn't retried unless it carries an idempotency key the server understands.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"https://psp.example.com/v1/charges", strings.NewReader(`{"amount":1000}`))
	req.Header.Set(client.IdempotencyKeyHeader, "order-42")

	_ = hc // hc.Do(req) now retries 5xx up to 4 attempts, resending the same body.
}

func ExampleWithRateLimit() {
	// 50 requests per second per host, bursts of 10. Callers wait for a slot, and get ErrRateLimited
	// only when no slot comes before their deadline.
	hc := client.New(client.WithName("partner"), client.WithRateLimit(50, 10))
	defer func() { _ = client.Shutdown(context.Background(), hc) }()

	_, err := fetch(context.Background(), hc, "https://partner.example.com/v1/quotes")
	if errors.Is(err, client.ErrRateLimited) {
		return
	}
}

func ExampleWithBreaker() {
	hc := client.New(client.WithBreaker(breaker.Config{
		MinRequests: 50,               // wait for more traffic before judging the host
		OpenTimeout: 10 * time.Second, // probe again sooner
	}))

	_, err := fetch(context.Background(), hc, "https://flaky.example.com/v1/quotes")
	if errors.Is(err, client.ErrCircuitOpen) {
		// The host is failing: serve a cached quote instead of waiting for a timeout.
		return
	}
}

func ExampleWithRateLimiter() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	// In production this is a shared store, for example titenredis.NewLimiter(rdb, limit), so the quota holds
	// across replicas. The memory limiter has the same interface.
	limiter := ratelimit.NewMemory(ratelimit.PerSecond(100, 10))

	hc := client.New(
		client.WithRateLimiter(limiter),
		client.WithRateLimitKey(func(r *http.Request) string {
			return r.URL.Host + "|" + r.Header.Get("X-Tenant") // one quota per tenant per downstream
		}),
	)

	body, err := fetch(context.Background(), hc, srv.URL)
	fmt.Println(body, err)
	// Output: ok <nil>
}

func ExampleCheckStatus() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"order not found"}`)
	}))
	defer srv.Close()

	_, err := fetch(context.Background(), client.New(), srv.URL+"/orders/1")

	var se *client.StatusError
	if errors.As(err, &se) {
		fmt.Println(se.StatusCode, se.Body)
	}
	// Output: 404 {"error":"order not found"}
}

func ExampleRedactError() {
	// What http.Client.Do returns when the connection fails: the raw URL, secrets included.
	err := &url.Error{
		Op:  "Get",
		URL: "https://api.example.com/v1/users?api_key=sk_live_123&page=2",
		Err: errors.New("connection refused"),
	}

	fmt.Println(client.RedactError(err))
	// Output: Get "https://api.example.com/v1/users?api_key=REDACTED&page=2": connection refused
}

func ExampleShutdown() {
	hc := client.New()

	// After the server has drained, before closing databases and telemetry.
	if err := client.Shutdown(context.Background(), hc); err != nil {
		fmt.Println("requests still in flight:", err)
	}

	_, err := fetch(context.Background(), hc, "https://api.example.com/")
	fmt.Println(errors.Is(err, client.ErrClientClosed))
	// Output: true
}

func ExampleWithCoalescing() {
	var upstream atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstream.Add(1)
		<-release // hold the first request so the others pile up behind it
		_, _ = w.Write([]byte("price=125000.50"))
	}))
	defer srv.Close()

	hc := client.New(client.WithCoalescing(client.CoalesceConfig{}))

	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { _, _ = fetch(context.Background(), hc, srv.URL+"/prices/sku-1") })
	}
	time.Sleep(100 * time.Millisecond) // let all five join the same flight
	close(release)
	wg.Wait()

	fmt.Println("upstream requests:", upstream.Load())

	// Output:
	// upstream requests: 1
}

func ExampleWithName() {
	// One client per downstream, named after it: metrics and spans read service.peer.name="payments"
	// instead of a hostname, so dashboards show "[payments][POST] /v1/charges".
	payments := client.New(client.WithName("payments"))
	defer func() { _ = client.Shutdown(context.Background(), payments) }()

	fmt.Println(payments.Transport != nil)
	// Output: true
}

func ExampleWithRoute() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.URL.Path)
	}))
	defer srv.Close()

	hc := client.New(client.WithName("users"))
	defer func() { _ = client.Shutdown(context.Background(), hc) }()

	// The template goes on spans (named "GET /users/{id}") and metrics as url.template; the real path is still
	// what gets sent.
	ctx := client.WithRoute(context.Background(), "/users/{id}")

	body, err := fetch(ctx, hc, srv.URL+"/users/u_42")
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	fmt.Println(body)
	// Output: /users/u_42
}

func ExampleWithoutRequestIDForwarding() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("X-Request-Id=" + r.Header.Get("X-Request-Id")))
	}))
	defer srv.Close()

	ctx := titen.WithRequestID(context.Background(), "req-42") // http/server does this for every request

	forwarded, _ := fetch(ctx, client.New(), srv.URL)
	private, _ := fetch(ctx, client.New(client.WithoutRequestIDForwarding()), srv.URL)

	fmt.Println(forwarded)
	fmt.Println(private)

	// Output:
	// X-Request-Id=req-42
	// X-Request-Id=
}
