// No t.Parallel: titentest swaps the global telemetry providers and logger.
package grpcserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/metadata"

	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestWithPayloadLogging(t *testing.T) {
	t.Run("given secrets in messages and metadata when logged then they are redacted and credentials dropped", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(grpcserver.WithPayloadLogging(grpcserver.PayloadLogConfig{
			Metadata:   []string{"user-agent", "x-api-key", "authorization"},
			RedactKeys: []string{"email"},
		})), nil)

		ctx := metadata.AppendToOutgoingContext(testCtx(t), "authorization", "Bearer s3cr3t", "x-api-key", "k_live_1")
		_, err := echo(ctx, conn, map[string]any{"user": "sekar", "password": "hunter2", "email": "a@b.co"})
		assert.NoError(t, err)

		line := tt.Logs().Line("rpc")
		assert.Equal(t, map[string]any{"user": "sekar", "password": "[REDACTED]", "email": "[REDACTED]"}, line["request_message"])
		assert.Equal(t, line["request_message"], line["response_message"])

		md, ok := line["request_metadata"].(map[string]any)
		assert.True(t, ok)
		assert.Contains(t, md["user_agent"], "grpc-go")
		assert.Equal(t, "[REDACTED]", md["x_api_key"], "sensitive names are redacted")
		assert.NotContains(t, md, "authorization", "credentials are never logged, even when listed")

		tt.Logs().Lacks("hunter2").Lacks("s3cr3t").Lacks("k_live_1")
	})

	t.Run("given a message over MaxBytes when logged then it is cut and flagged", func(t *testing.T) {
		tt := titentest.New(t)
		conn := startBuf(t, newServer(grpcserver.WithPayloadLogging(grpcserver.PayloadLogConfig{MaxBytes: 32})), nil)

		_, err := echo(testCtx(t), conn, map[string]any{"note": strings.Repeat("x", 100)})
		assert.NoError(t, err)

		line := tt.Logs().Line("rpc")
		assert.Equal(t, true, line["request_message_truncated"])
		assert.Len(t, line["request_message"], 32)
	})

	t.Run("given dev mode and no option when a call is logged then the request message is on the line", func(t *testing.T) {
		tt := titentest.New(t)
		t.Setenv("TITEN_ENV", "dev")
		conn := startBuf(t, newServer(), nil)

		_, err := echo(testCtx(t), conn, map[string]any{"a": "b"})
		assert.NoError(t, err)
		assert.Contains(t, tt.Logs().Line("rpc"), "request_message", "on in dev mode")
	})
}
