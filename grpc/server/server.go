package grpcserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"google.golang.org/grpc"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/admin"
	"github.com/jangkau-solusi-digital/titen/log"
)

// Server is a gRPC server plus its admin HTTP server. It implements grpc.ServiceRegistrar, so generated
// RegisterXServer functions take it directly.
type Server struct {
	grpc   *grpc.Server
	admin  *admin.Server
	ready  *admin.Readiness
	health *healthService
	cfg    config
}

// New builds the gRPC server with titen's interceptors and stats handler, the health service and (in dev mode)
// reflection, and configures the admin server. Nothing listens until Run. Call it after titen.Setup so the
// server's telemetry uses the configured providers, and register your services before Run.
func New(opts ...Option) *Server {
	s := &Server{cfg: newConfig(opts)}
	s.ready = admin.NewReadiness(s.cfg.checks)
	s.grpc = grpc.NewServer(s.serverOptions()...)

	if !s.cfg.noHealth {
		s.health = newHealthService(s.ready, s.grpc.GetServiceInfo)
		healthpb.RegisterHealthServer(s.grpc, s.health)
	}

	if s.cfg.reflection {
		reflection.Register(s.grpc)
	}

	if !s.cfg.noAdmin {
		s.admin = admin.NewServer(admin.Config{Addr: s.cfg.adminAddr, Metrics: s.cfg.metrics}, s.ready)
	}

	return s
}

// RegisterService registers a service and its implementation, like grpc.Server.RegisterService. Generated code
// calls it: pb.RegisterOrdersServer(srv, impl).
func (s *Server) RegisterService(desc *grpc.ServiceDesc, impl any) {
	s.grpc.RegisterService(desc, impl)
}

// GRPCServer returns the underlying *grpc.Server (escape hatch, e.g. for GetServiceInfo or a channelz service).
func (s *Server) GRPCServer() *grpc.Server { return s.grpc }

// AdminHandler returns the admin server's handler (/livez, /readyz, /debug/pprof, /metrics), for tests.
// It is nil with WithoutAdmin.
func (s *Server) AdminHandler() http.Handler {
	if s.admin == nil {
		return nil
	}

	return s.admin.Handler()
}

// Run listens on the gRPC and admin addresses and serves until ctx is cancelled or a listener fails.
// On cancellation it drains: the health service and /readyz report not serving at once, Run waits the drain delay
// (5s) so load balancers and clients move away, then stops gracefully, giving calls in flight up to the budget
// (25s) before cutting them, and stops the admin server inside the same budget. It returns nil after a clean
// shutdown, and context.DeadlineExceeded (joined) when calls were still running at the end of the budget. An
// invalid option (a bad WithTrustedProxies CIDR) is returned at once, before anything listens.
func (s *Server) Run(ctx context.Context) error {
	if s.cfg.err != nil {
		return s.cfg.err
	}

	errc, err := s.listen(ctx)
	if err != nil {
		return err
	}

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errc:
	}

	stopCtx := context.WithoutCancel(ctx)
	s.ready.SetDraining()

	if serveErr == nil {
		s.waitDrainDelay(stopCtx)
	}

	shErr := s.shutdown(stopCtx)
	log.Info(stopCtx, "grpc server stopped", log.Err(shErr))

	return errors.Join(serveErr, shErr)
}

// serverOptions are titen's grpc.NewServer options; the user's WithServerOption come last, so they win.
func (s *Server) serverOptions() []grpc.ServerOption {
	unary, stream := newChain(&s.cfg).interceptors()

	opts := []grpc.ServerOption{
		grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithFilter(
			filters.None(filters.HealthCheck(), filters.ServicePrefix("grpc.reflection.")),
		))),
		unary,
		stream,
		grpc.ConnectionTimeout(DefaultConnectionTimeout),
		grpc.MaxRecvMsgSize(s.cfg.maxRecvMsgSize),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle:     DefaultMaxConnectionIdle,
			MaxConnectionAge:      DefaultMaxConnectionAge,
			MaxConnectionAgeGrace: DefaultMaxConnectionAgeGrace,
			Time:                  DefaultKeepaliveTime,
			Timeout:               DefaultKeepaliveTimeout,
		}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             DefaultKeepaliveMinTime,
			PermitWithoutStream: true,
		}),
	}

	return append(opts, s.cfg.serverOpts...)
}

// listen binds both listeners and starts serving; serve errors arrive on the returned channel.
func (s *Server) listen(ctx context.Context) (<-chan error, error) {
	var lc net.ListenConfig

	ln, err := lc.Listen(ctx, "tcp", s.cfg.addr)
	if err != nil {
		return nil, errs.Wrap(err, "grpc server")
	}

	errc := make(chan error, 2)
	go func() { errc <- s.grpc.Serve(ln) }()

	adminAddr := ""
	if s.admin != nil {
		adm, err := lc.Listen(ctx, "tcp", s.cfg.adminAddr)
		if err != nil {
			s.grpc.Stop()
			return nil, errors.Join(errs.Wrap(err, "grpc server: admin"), <-errc)
		}

		adminAddr = adm.Addr().String()
		go func() { errc <- s.admin.Serve(adm) }()
	}

	log.Info(ctx, "grpc server listening", log.Str("addr", ln.Addr().String()), log.Str("admin_addr", adminAddr))

	return errc, nil
}

// waitDrainDelay keeps serving while health reports NOT_SERVING, so balancers stop sending new calls first.
func (s *Server) waitDrainDelay(ctx context.Context) {
	log.Info(ctx, "grpc server draining", log.Dur("drain_delay_ms", s.cfg.drainDelay))

	t := time.NewTimer(s.cfg.drainDelay)
	defer t.Stop()
	<-t.C
}

// shutdown stops the gRPC server gracefully within the budget (cutting calls after it), then the admin server and
// readiness inside what is left of the same budget.
func (s *Server) shutdown(ctx context.Context) error {
	shCtx, cancel := context.WithTimeout(ctx, s.cfg.shutdownTimeout)
	defer cancel()

	if s.health != nil {
		s.health.stop() // Watch calls never end on their own and would hold the graceful stop
	}

	err := s.gracefulStop(shCtx)

	if s.admin != nil {
		s.admin.Shutdown(shCtx)
	}

	s.ready.Stop()

	return err
}

// gracefulStop waits for calls in flight until ctx is done, then cuts the rest with Stop.
func (s *Server) gracefulStop(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.grpc.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.grpc.Stop()
		<-done

		return ctx.Err()
	}
}
