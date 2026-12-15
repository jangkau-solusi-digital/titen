package grpcserver

import (
	"context"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen/internal/admin"
)

// watchInterval is how often Watch re-evaluates readiness. Results are cached for as long, so a watcher never runs
// the checks more often than a probe would.
const watchInterval = time.Second

var _ healthpb.HealthServer = (*healthService)(nil)

// healthService is grpc.health.v1 driven by the server's readiness: every registered service, and the server as a
// whole (""), is SERVING when the readiness checks pass and NOT_SERVING while one fails or the server drains.
type healthService struct {
	healthpb.UnimplementedHealthServer
	ready    *admin.Readiness
	services func() map[string]grpc.ServiceInfo
	stopped  chan struct{}
	stopOnce sync.Once
}

func newHealthService(ready *admin.Readiness, services func() map[string]grpc.ServiceInfo) *healthService {
	return &healthService{ready: ready, services: services, stopped: make(chan struct{})}
}

// Check answers the status of one service ("" for the whole server); unknown services get NOT_FOUND.
func (h *healthService) Check(ctx context.Context, req *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
	if !h.known(req.GetService()) {
		return nil, status.Error(codes.NotFound, "unknown service")
	}

	return &healthpb.HealthCheckResponse{Status: h.status(ctx)}, nil
}

// List answers the status of the whole server ("") and of every registered service.
func (h *healthService) List(ctx context.Context, _ *healthpb.HealthListRequest) (*healthpb.HealthListResponse, error) {
	st := h.status(ctx)
	out := &healthpb.HealthListResponse{Statuses: map[string]*healthpb.HealthCheckResponse{
		"": {Status: st},
	}}

	for name := range h.services() {
		out.Statuses[name] = &healthpb.HealthCheckResponse{Status: st}
	}

	return out, nil
}

// Watch sends the status right away and again on every change, until the caller leaves or the server shuts down.
// An unknown service is reported as SERVICE_UNKNOWN without ending the call, as the protocol asks.
func (h *healthService) Watch(req *healthpb.HealthCheckRequest, stream grpc.ServerStreamingServer[healthpb.HealthCheckResponse]) error {
	ctx := stream.Context()
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()

	last := healthpb.HealthCheckResponse_ServingStatus(-1)

	for {
		st := healthpb.HealthCheckResponse_SERVICE_UNKNOWN
		if h.known(req.GetService()) {
			st = h.status(ctx)
		}

		if st != last {
			if err := stream.Send(&healthpb.HealthCheckResponse{Status: st}); err != nil {
				return err
			}

			last = st
		}

		select {
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		case <-h.stopped:
			return status.Error(codes.Unavailable, "server shutting down")
		case <-ticker.C:
		}
	}
}

// stop ends every Watch call, so a graceful stop doesn't wait for watchers that never leave on their own.
func (h *healthService) stop() { h.stopOnce.Do(func() { close(h.stopped) }) }

func (h *healthService) status(ctx context.Context) healthpb.HealthCheckResponse_ServingStatus {
	if h.ready.Ready(ctx) {
		return healthpb.HealthCheckResponse_SERVING
	}

	return healthpb.HealthCheckResponse_NOT_SERVING
}

func (h *healthService) known(service string) bool {
	if service == "" {
		return true
	}

	_, ok := h.services()[service]

	return ok
}
