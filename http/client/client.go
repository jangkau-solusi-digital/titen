package client

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// New returns an *http.Client whose Transport is Transport(opts...). It sets no http.Client.Timeout: timeouts are
// context deadlines (WithTimeout), so they compose with the caller's context. Redirects follow net/http defaults.
func New(opts ...Option) *http.Client {
	return &http.Client{Transport: Transport(opts...)}
}

// Transport returns titen's RoundTripper chain, for third-party SDKs that accept an *http.Client or RoundTripper.
func Transport(opts ...Option) http.RoundTripper {
	cfg := newConfig(opts)

	base := cfg.base
	if base == nil {
		base = BaseTransport()
	}

	t := &transport{
		cfg:      cfg,
		base:     base,
		next:     otelhttp.NewTransport(attemptTransport{next: base}, otelhttp.WithSpanNameFormatter(spanName)),
		limiter:  cfg.rateLimiter(),
		limitKey: cfg.rateLimitKeyFunc(),
	}
	if !cfg.retryOff || !cfg.breakerOff {
		t.hosts = newHostRegistry(cfg)
	}
	if cfg.coalesce != nil {
		t.coalescer = newCoalescer(*cfg.coalesce, cfg.maxResponseBytes)
	}

	return t
}

// BaseTransport returns a new *http.Transport with titen's defaults: dial 5s, TLS handshake 5s, response header
// 10s, 32 idle connections per host (512 total), idle timeout 90s, HTTP/2, TLS 1.2 minimum, proxy from environment.
// Use it to tweak a field and pass the result to WithTransport.
func BaseTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: DefaultDialTimeout, KeepAlive: 30 * time.Second}

	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   DefaultTLSHandshakeTimeout,
		ResponseHeaderTimeout: DefaultResponseHeaderTimeout,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          DefaultMaxIdleConns,
		MaxIdleConnsPerHost:   DefaultMaxIdleConnsPerHost,
		IdleConnTimeout:       DefaultIdleConnTimeout,
		ForceAttemptHTTP2:     true, // a custom TLSClientConfig turns HTTP/2 off unless forced
	}
}

// spanName follows semconv: "{method} {url.template}" when the caller set a route with WithRoute, otherwise just
// the method ("HTTP" for unknown methods).
func spanName(_ string, r *http.Request) string {
	method := methodAttr(r.Method)
	if method == otherValue {
		method = "HTTP"
	}

	if route := routeOf(r); route != "" {
		return method + " " + route
	}

	return method
}

// methodAttr bounds http.request.method to the known methods (semconv).
func methodAttr(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodTrace, http.MethodConnect:
		return m
	case "":
		return http.MethodGet
	}

	return otherValue
}
