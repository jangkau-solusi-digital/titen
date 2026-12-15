// No t.Parallel: titentest swaps the global telemetry providers and logger.
package grpcserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestHealthService_Check(t *testing.T) {
	t.Run("given a failing readiness check when health is checked then the server and its services are NOT_SERVING", func(t *testing.T) {
		tt := titentest.New(t)

		failing := errors.New("dial 10.0.0.5:5432: connection refused")
		conn := startBuf(t, newServer(grpcserver.WithReadinessCheck("postgres", func(context.Context) error { return failing })), nil)

		st, err := healthCheck(testCtx(t), conn, "")
		assert.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_NOT_SERVING, st, "a failing check makes the server NOT_SERVING")

		st, err = healthCheck(testCtx(t), conn, "titen.test.Echo")
		assert.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_NOT_SERVING, st, "registered services report the server's status")

		_, err = healthCheck(testCtx(t), conn, "no.such.Service")
		assert.Equal(t, codes.NotFound, status.Code(err))

		for _, l := range tt.Logs().Lines() {
			assert.NotEqual(t, "rpc", l["message"], "health checks don't write canonical lines")
		}

		tt.Logs().Has("message", "readiness changed")
		assert.Empty(t, tt.SpansNamed("grpc.health.v1.Health/Check"), "health checks aren't traced")
	})
}

func TestHealthService_List(t *testing.T) {
	t.Run("given passing checks when health is listed then every service is listed and SERVING", func(t *testing.T) {
		titentest.New(t)
		conn := startBuf(t, newServer(), nil)

		st, err := healthCheck(testCtx(t), conn, "")
		assert.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_SERVING, st)

		list, err := healthpb.NewHealthClient(conn).List(testCtx(t), &healthpb.HealthListRequest{})
		assert.NoError(t, err)
		assert.Contains(t, list.GetStatuses(), "")
		assert.Contains(t, list.GetStatuses(), "titen.test.Echo")
		assert.Contains(t, list.GetStatuses(), "grpc.health.v1.Health")
	})
}

func TestHealthService_Watch(t *testing.T) {
	t.Run("given an unknown service when watched then SERVICE_UNKNOWN is sent and the watch stays open", func(t *testing.T) {
		titentest.New(t)
		conn := startBuf(t, newServer(), nil)

		ctx, cancel := context.WithCancel(testCtx(t))
		defer cancel()

		w, err := healthpb.NewHealthClient(conn).Watch(ctx, &healthpb.HealthCheckRequest{Service: "no.such.Service"})
		assert.NoError(t, err)

		resp, err := w.Recv()
		assert.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_SERVICE_UNKNOWN, resp.GetStatus(), "unknown services don't end the watch")
	})
}

func TestWithoutHealthService(t *testing.T) {
	t.Run("given WithoutHealthService when health is checked then the call is Unimplemented", func(t *testing.T) {
		titentest.New(t)
		conn := startBuf(t, newServer(grpcserver.WithoutHealthService()), nil)

		_, err := healthCheck(testCtx(t), conn, "")
		assert.Equal(t, codes.Unimplemented, status.Code(err))
	})
}

func healthCheck(ctx context.Context, conn *grpc.ClientConn, service string) (healthpb.HealthCheckResponse_ServingStatus, error) {
	resp, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{Service: service})
	return resp.GetStatus(), err
}
