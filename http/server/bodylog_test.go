// No t.Parallel: titentest swaps the global telemetry providers and logger, and some cases set
// TITEN_ENV with t.Setenv.
package server_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// login reads a JSON body and answers with a JSON body holding a token.
func login(w http.ResponseWriter, r *http.Request) {
	if _, err := io.ReadAll(r.Body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
	}

	ctx := log.With(r.Context(), log.Str("tenant", "acme"))
	log.Add(ctx, log.Str("user_id", "u_1"))
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"user":"sekar","access_token":"tok-123","expires_in":3600}`))
}

// echoText answers with the request body as text/plain.
func echoText(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write(b)
}

func jsonPost(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	return req
}

func setupBodyLogTest(t *testing.T, env string, h http.HandlerFunc, opts ...server.Option) (*titentest.T, http.Handler) {
	t.Helper()

	t.Setenv("TITEN_ENV", env)

	return titentest.New(t), newHandler(h, opts...)
}

func TestStack_CaptureBodies(t *testing.T) {
	t.Run("given production and no option when a request is logged then no bodies or headers are on the line", func(t *testing.T) {
		tt, h := setupBodyLogTest(t, "production", login)

		serve(t, h, jsonPost(`{"password":"hunter2"}`))

		line := tt.Logs().Line("request")
		assert.NotContains(t, line, "request_body")
		assert.NotContains(t, line, "response_body")
		assert.NotContains(t, line, "request_headers")
	})

	t.Run("given dev mode when a request is logged then the request body is on the line", func(t *testing.T) {
		tt, h := setupBodyLogTest(t, "local", login)

		serve(t, h, jsonPost(`{"password":"hunter2"}`))

		assert.Contains(t, tt.Logs().Line("request"), "request_body")
	})

	t.Run("given secrets in headers and bodies when logged then they are redacted and the client sees the real body", func(t *testing.T) {
		tt, h := setupBodyLogTest(t, "production", login, server.WithBodyLogging(server.BodyLogConfig{
			Headers: []string{"User-Agent", "Authorization", "Cookie", "X-Api-Key", "X-Tenant"},
		}))
		req := jsonPost("{\n \"email\": \"a@b.co\",\n \"password\": \"hunter2\"\n}")
		req.Header.Set("User-Agent", "curl/8.9")
		req.Header.Set("Authorization", "Bearer sekret-bearer")
		req.Header.Set("Cookie", "session=sekret-cookie")
		req.Header.Set("X-Api-Key", "sekret-key")
		req.Header.Set("X-Tenant", "acme")

		rec := serve(t, h, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"user":"sekar","access_token":"tok-123","expires_in":3600}`, rec.Body.String())
		line := tt.Logs().Line("request")
		assert.Equal(t, map[string]any{"user_agent": "curl/8.9", "x_api_key": "[REDACTED]", "x_tenant": "acme"}, line["request_headers"])
		assert.Equal(t, map[string]any{"email": "a@b.co", "password": "[REDACTED]"}, line["request_body"])
		assert.Equal(t, map[string]any{"user": "sekar", "access_token": "[REDACTED]", "expires_in": 3600.0}, line["response_body"])
		assert.Equal(t, "u_1", line["user_id"])
		assert.Equal(t, "acme", line["tenant"])
		tt.Logs().Lacks("hunter2").Lacks("tok-123").Lacks("sekret-bearer").Lacks("sekret-cookie").Lacks("sekret-key")
		assert.Len(t, tt.Logs().Lines(), 1)
	})

	t.Run("given bodies over the cap when logged then they are cut and flagged while the client gets everything", func(t *testing.T) {
		tt, h := setupBodyLogTest(t, "production", echoText, server.WithBodyLogging(server.BodyLogConfig{MaxBytes: 16}))
		big := `{"name":"` + strings.Repeat("x", 100) + `"}`

		rec := serve(t, h, jsonPost(big))

		assert.Equal(t, big, rec.Body.String())
		line := tt.Logs().Line("request")
		assert.Equal(t, big[:16], line["request_body"])
		assert.Equal(t, true, line["request_body_truncated"])
		assert.Equal(t, big[:16], line["response_body"])
		assert.Equal(t, true, line["response_body_truncated"])
	})

	t.Run("given a form with a pin when logged then the pin is redacted and the handler still parses it", func(t *testing.T) {
		var pin string
		tt, h := setupBodyLogTest(t, "production", func(w http.ResponseWriter, r *http.Request) {
			pin = r.PostFormValue("pin")
			w.WriteHeader(http.StatusNoContent)
		}, server.WithBodyLogging(server.BodyLogConfig{}))
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(url.Values{"user": {"sekar"}, "pin": {"123456"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		serve(t, h, req)

		assert.Equal(t, "123456", pin)
		assert.Equal(t, "pin=[REDACTED]&user=sekar", tt.Logs().Line("request")["request_body"])
		tt.Logs().Lacks("123456")
	})

	t.Run("given an unread request and a binary response when logged then neither body is on the line", func(t *testing.T) {
		tt, h := setupBodyLogTest(t, "production", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
		}, server.WithBodyLogging(server.BodyLogConfig{}))

		serve(t, h, jsonPost(`{"a":1}`))

		line := tt.Logs().Line("request")
		assert.NotContains(t, line, "request_body")
		assert.NotContains(t, line, "response_body")
	})

	t.Run("given a multipart upload when logged then the request body is not on the line", func(t *testing.T) {
		tt, h := setupBodyLogTest(t, "production", echoText, server.WithBodyLogging(server.BodyLogConfig{}))
		upload := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("--x\r\n"))
		upload.Header.Set("Content-Type", "multipart/form-data; boundary=x")

		serve(t, h, upload)

		assert.NotContains(t, tt.Logs().Line("request"), "request_body")
	})

	t.Run("given a chunked body over the limit when captured then the handler still sees MaxBytesError", func(t *testing.T) {
		_, h := setupBodyLogTest(t, "production", login, server.WithBodyLogging(server.BodyLogConfig{}), server.WithMaxBodyBytes(8))
		chunked := jsonPost(`{"a":"0123456789"}`)
		chunked.ContentLength = -1

		rec := serve(t, h, chunked)

		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	})

	t.Run("given a streaming handler when captured then flushes reach the client", func(t *testing.T) {
		var flushErr error
		_, h := setupBodyLogTest(t, "production", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			for range 3 {
				_, _ = w.Write([]byte("data: tick\n\n"))
				flushErr = errors.Join(flushErr, http.NewResponseController(w).Flush())
			}
		}, server.WithBodyLogging(server.BodyLogConfig{}))

		rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/events", nil))

		assert.NoError(t, flushErr)
		assert.True(t, rec.Flushed)
		assert.Equal(t, strings.Repeat("data: tick\n\n", 3), rec.Body.String())
	})
}
