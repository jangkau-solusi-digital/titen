// Testify, table-driven and sub-tests.
package admin_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/admin"
)

func setupReadinessTest(t *testing.T, checks ...admin.Check) *admin.Readiness {
	t.Helper()

	r := admin.NewReadiness(checks)
	t.Cleanup(r.Stop)

	return r
}

func TestReadiness_Ready(t *testing.T) {
	t.Parallel()

	up := admin.Check{Name: "db", Fn: func(context.Context) error { return nil }}
	down := admin.Check{Name: "db", Fn: func(context.Context) error { return assert.AnError }}

	t.Run("given passing checks when Ready called then reports true", func(t *testing.T) {
		t.Parallel()

		r := setupReadinessTest(t, up)

		assert.True(t, r.Ready(context.Background()))
		assert.False(t, r.Draining())
	})

	t.Run("given passing checks when draining then reports false", func(t *testing.T) {
		t.Parallel()

		r := setupReadinessTest(t, up)
		r.SetDraining()

		assert.False(t, r.Ready(context.Background()))
		assert.True(t, r.Draining())
	})

	t.Run("given a failing check when Ready called then reports false", func(t *testing.T) {
		t.Parallel()

		r := setupReadinessTest(t, down)

		assert.False(t, r.Ready(context.Background()))
	})
}

func TestServer_Handler(t *testing.T) {
	t.Parallel()

	checks := []admin.Check{
		{Name: "redis", Fn: func(context.Context) error { return nil }},
		{Name: "db", Fn: func(context.Context) error { return assert.AnError }},
	}

	type args struct {
		path string
	}
	tests := []struct {
		name     string
		args     args
		wantCode int
		wantBody string
	}{
		{
			name:     "given a running server when /livez requested then answers alive without checks",
			args:     args{path: "/livez"},
			wantCode: http.StatusOK,
			wantBody: `{"message":"alive","data":{"status":"up"},"errors":[]}`,
		},
		{
			name:     "given a failing check when /readyz requested then lists checks by name without their errors",
			args:     args{path: "/readyz"},
			wantCode: http.StatusServiceUnavailable,
			wantBody: `{"message":"not ready","data":{"status":"down","checks":{"db":"down","redis":"up"}},"errors":[{"key":"db","message":"check failed"}]}`,
		},
		{
			name:     "given a metrics handler when /metrics requested then serves it",
			args:     args{path: "/metrics"},
			wantCode: http.StatusTeapot,
			wantBody: `{"metrics":true}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := admin.NewServer(admin.Config{Metrics: teapot()}, setupReadinessTest(t, checks...)).Handler()

			code, body := get(h, tt.args.path)

			assert.Equal(t, tt.wantCode, code)
			assert.JSONEq(t, tt.wantBody, body)
			assert.NotContains(t, body, assert.AnError.Error())
		})
	}

	t.Run("given a draining server when /readyz requested then answers draining", func(t *testing.T) {
		t.Parallel()

		r := setupReadinessTest(t, checks[0])
		r.SetDraining()
		h := admin.NewServer(admin.Config{}, r).Handler()

		code, body := get(h, "/readyz")

		assert.Equal(t, http.StatusServiceUnavailable, code)
		assert.JSONEq(t, `{"message":"draining","data":{"status":"down"},"errors":[{"key":"server","message":"shutting down"}]}`, body)
	})

	t.Run("given passing checks when /readyz requested then answers ready", func(t *testing.T) {
		t.Parallel()

		h := admin.NewServer(admin.Config{}, setupReadinessTest(t, checks[0])).Handler()

		code, body := get(h, "/readyz")

		assert.Equal(t, http.StatusOK, code)
		assert.JSONEq(t, `{"message":"ready","data":{"status":"up","checks":{"redis":"up"}},"errors":[]}`, body)
	})

	t.Run("given a running server when /debug/pprof/ requested then serves pprof", func(t *testing.T) {
		t.Parallel()

		h := admin.NewServer(admin.Config{}, setupReadinessTest(t)).Handler()

		code, _ := get(h, "/debug/pprof/")

		assert.Equal(t, http.StatusOK, code)
	})
}

func TestServer_Serve(t *testing.T) {
	t.Parallel()

	srv := admin.NewServer(admin.Config{Addr: "127.0.0.1:0"}, setupReadinessTest(t))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NoError(t, err)
	served := make(chan error, 1)

	go func() { served <- srv.Serve(ln) }()
	resp, err := http.Get("http://" + ln.Addr().String() + "/livez")
	assert.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	srv.Shutdown(context.Background())

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NoError(t, <-served)
	assert.Equal(t, "127.0.0.1:0", srv.Addr())
}

func teapot() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte(`{"metrics":true}`))
	})
}

func get(h http.Handler, path string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

	return rec.Code, rec.Body.String()
}
