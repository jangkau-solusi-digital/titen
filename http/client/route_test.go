// No t.Parallel: titentest swaps the global telemetry providers and logger.
package client_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// callMetrics are the per-call metrics that carry service.peer.name, http.request.method and url.template.
var callMetrics = []string{
	"http.client.request.duration",
	"titen.http.client.retry.attempts",
	"titen.http.client.ratelimit.wait",
}

func getWithRoute(t *testing.T, c *http.Client, route, rawURL string) {
	t.Helper()

	ctx := context.Background()
	if route != "" {
		ctx = client.WithRoute(ctx, route)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	assert.NoError(t, err)

	resp, err := c.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	assert.NoError(t, resp.Body.Close())
}

func TestWithName(t *testing.T) {
	t.Run("given a name when calls are made then every metric, span and log line carries it", func(t *testing.T) {
		tt := titentest.New(t)
		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})

		c := client.New(client.WithName("payments"), fastRetry, client.WithRateLimit(1000, 10))
		getWithRoute(t, c, "", s.URL+"/charges/ch_1")

		for _, name := range append(callMetrics, "titen.http.client.breaker.state") {
			m := tt.Metric(name).Exists()
			for _, p := range m.Points() {
				assert.Equal(t, "payments", p.Attrs["service.peer.name"], name)
			}
		}

		for _, sp := range tt.SpansNamed("GET") {
			v, ok := attr(sp, "service.peer.name")
			assert.True(t, ok)
			assert.Equal(t, "payments", v)
		}

		assert.Equal(t, "payments", tt.Logs().Line("http request")["service_peer_name"])
		assert.Equal(t, "payments", tt.Logs().Line("http request retry")["service_peer_name"])
	})

	t.Run("given no name when calls are made then service.peer.name is the host", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)
		u, err := url.Parse(s.URL)
		assert.NoError(t, err)

		get(t, client.New(), s.URL+"/ping")

		tt.Metric("http.client.request.duration").Where("service.peer.name", u.Hostname()).HasCount(1)
		tt.Metric("titen.http.client.breaker.state").Where("service.peer.name", u.Hostname()).Exists()
	})
}

func TestWithRoute(t *testing.T) {
	t.Run("given a route template when calls are made then it names spans and labels metrics", func(t *testing.T) {
		tt := titentest.New(t)
		s := newServer(t, func(n int64, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})

		c := client.New(client.WithName("users"), fastRetry, client.WithRateLimit(1000, 10))
		getWithRoute(t, c, "/users/{id}", s.URL+"/users/u_42?token=secret")

		spans := tt.SpansNamed("GET /users/{id}")
		assert.Len(t, spans, 2, "the span name is method and template, one span per attempt")
		v, ok := attr(spans[0], "url.template")
		assert.True(t, ok)
		assert.Equal(t, "/users/{id}", v)

		for _, name := range callMetrics {
			m := tt.Metric(name).Exists()
			for _, p := range m.Points() {
				assert.Equal(t, "/users/{id}", p.Attrs["url.template"], name)
				assert.Equal(t, "GET", p.Attrs["http.request.method"], name)
				for k, val := range p.Attrs {
					assert.NotContains(t, val, "u_42", "%s attribute %s holds the raw path", name, k)
				}
			}
		}

		l := tt.Logs().Line("http request")
		assert.Equal(t, "/users/{id}", l["url_template"])
		tt.Logs().Lacks("secret")
	})

	t.Run("given a route template when the breaker rejects a call then the rejection carries it", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusInternalServerError)
		c := client.New(client.WithName("ledger"), client.WithoutRetry(), client.WithBreaker(breaker.Config{MinRequests: 1}))

		getWithRoute(t, c, "/entries", s.URL+"/entries")
		getWithRoute(t, c, "/entries", s.URL+"/entries")

		rej := tt.Metric("titen.http.client.breaker.rejections").Exists().HasCount(1)
		p := rej.Points()[0].Attrs
		assert.Equal(t, "ledger", p["service.peer.name"])
		assert.Equal(t, "GET", p["http.request.method"])
		assert.Equal(t, "/entries", p["url.template"])

		state := tt.Metric("titen.http.client.breaker.state").Exists()
		for _, pt := range state.Points() {
			assert.NotContains(t, pt.Attrs, "url.template", "breaker state is per downstream, not per route")
		}
	})

	t.Run("given no route template when calls are made then neither a template nor the path is recorded", func(t *testing.T) {
		tt := titentest.New(t)
		s := statusServer(t, http.StatusOK)

		get(t, client.New(), s.URL+"/users/u_42")

		assert.Len(t, tt.SpansNamed("GET"), 1, "without a template the span is named after the method")
		for _, p := range tt.Metric("http.client.request.duration").Exists().Points() {
			assert.NotContains(t, p.Attrs, "url.template")
			assert.NotContains(t, p.Attrs, "url.path")
		}
	})
}
