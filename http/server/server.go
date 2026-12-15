package server

import (
	"context"
	"errors"
	stdlog "log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/admin"
	"github.com/jangkau-solusi-digital/titen/log"
)

// Server is a public HTTP server plus its admin server.
type Server struct {
	handler http.Handler
	srv     *http.Server
	admin   *admin.Server
	ready   *admin.Readiness
	cfg     config
}

// serverErrorLog routes net/http's internal errors (TLS handshakes, bad requests, superfluous writes) to zerolog.
type serverErrorLog struct{}

// New wraps handler with titen's middleware (see Middleware) and configures the servers. Nothing listens until Run.
// Call it after titen.Setup so the server's telemetry uses the configured providers.
func New(handler http.Handler, opts ...Option) *Server {
	s := &Server{cfg: newConfig(opts)}

	if handler == http.DefaultServeMux {
		// Importing net/http/pprof registers /debug/pprof on DefaultServeMux; never expose it on the public port.
		handler = hidePprof(handler)
	}

	s.handler = newStack(&s.cfg).wrap(handler)
	errLog := stdlog.New(serverErrorLog{}, "", 0)

	s.srv = &http.Server{
		Addr:              s.cfg.addr,
		Handler:           s.handler,
		ReadHeaderTimeout: s.cfg.readHeaderTimeout,
		ReadTimeout:       s.cfg.readTimeout,
		WriteTimeout:      s.cfg.writeTimeout,
		IdleTimeout:       s.cfg.idleTimeout,
		MaxHeaderBytes:    s.cfg.maxHeaderBytes,
		ErrorLog:          errLog,
	}

	if !s.cfg.noAdmin {
		s.ready = admin.NewReadiness(s.cfg.checks)
		s.admin = admin.NewServer(admin.Config{
			Metrics:           s.cfg.metrics,
			ErrorLog:          errLog,
			Addr:              s.cfg.adminAddr,
			ReadHeaderTimeout: s.cfg.readHeaderTimeout,
			ReadTimeout:       s.cfg.readTimeout,
			IdleTimeout:       s.cfg.idleTimeout,
			MaxHeaderBytes:    s.cfg.maxHeaderBytes,
		}, s.ready)
	}

	return s
}

// HTTPServer returns the public *http.Server (escape hatch, e.g. to set TLSConfig before Run).
func (s *Server) HTTPServer() *http.Server { return s.srv }

// Handler returns the handler wrapped in titen's middleware, for tests with httptest.
func (s *Server) Handler() http.Handler { return s.handler }

// AdminHandler returns the admin server's handler (/livez, /readyz, /debug/pprof, /metrics), for tests.
// It is nil with WithoutAdmin.
func (s *Server) AdminHandler() http.Handler {
	if s.admin == nil {
		return nil
	}

	return s.admin.Handler()
}

// Run listens on the public and admin addresses and serves until ctx is cancelled or a listener fails.
// On cancellation it drains: /readyz turns 503 at once, Run waits the drain delay (5s) so load balancers stop
// routing here, then shuts the public server down, giving in-flight requests up to the budget (25s), and stops the
// admin server and health checker inside the same budget. It returns nil after a clean shutdown, and
// context.DeadlineExceeded (joined) when requests were still running at the end of the budget. An invalid option
// (a bad WithTrustedProxies CIDR) is returned at once, before anything listens.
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
	if s.ready != nil {
		s.ready.SetDraining()
	}

	if serveErr == nil {
		s.waitDrainDelay(stopCtx)
	}

	shErr := s.shutdown(stopCtx)
	log.Info(stopCtx, "http server stopped", log.Err(shErr))

	return errors.Join(serveErr, shErr)
}

// listen binds both listeners and starts serving; serve errors arrive on the returned channel.
func (s *Server) listen(ctx context.Context) (<-chan error, error) {
	var lc net.ListenConfig

	pub, err := lc.Listen(ctx, "tcp", s.cfg.addr)
	if err != nil {
		return nil, errs.Wrap(err, "http server: listen")
	}

	errc := make(chan error, 2)
	go func() { errc <- serve(s.srv, pub) }()

	adminAddr := ""
	if s.admin != nil {
		adm, err := lc.Listen(ctx, "tcp", s.cfg.adminAddr)
		if err != nil {
			_ = s.srv.Close()
			return nil, errors.Join(errs.Wrap(err, "http server: admin listen"), <-errc)
		}

		adminAddr = adm.Addr().String()
		go func() { errc <- s.admin.Serve(adm) }()
	}

	log.Info(ctx, "http server listening", log.Str("addr", pub.Addr().String()), log.Str("admin_addr", adminAddr))

	return errc, nil
}

// waitDrainDelay keeps serving while /readyz reports 503, so load balancers stop sending new requests first.
func (s *Server) waitDrainDelay(ctx context.Context) {
	log.Info(ctx, "http server draining", log.Dur("drain_delay_ms", s.cfg.drainDelay))

	t := time.NewTimer(s.cfg.drainDelay)
	defer t.Stop()
	<-t.C
}

// shutdown stops the public server within the budget (cutting connections after it), then the admin server and
// the health checker inside what is left of the same budget.
func (s *Server) shutdown(ctx context.Context) error {
	shCtx, cancel := context.WithTimeout(ctx, s.cfg.shutdownTimeout)
	defer cancel()

	err := s.srv.Shutdown(shCtx)
	if err != nil {
		_ = s.srv.Close() // budget exhausted: cut the remaining connections
	}

	if s.admin != nil {
		// Carved out of the same budget, so Run still returns within drain delay + budget.
		s.admin.Shutdown(shCtx)
		s.ready.Stop()
	}

	return err
}

// Write implements io.Writer for http.Server.ErrorLog.
func (serverErrorLog) Write(p []byte) (int, error) {
	log.Warn(context.Background(), "http server error", log.Str("error", strings.TrimSpace(string(p))))
	return len(p), nil
}

func serve(srv *http.Server, ln net.Listener) error {
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return errs.Wrap(err, "http server: serve")
	}

	return nil
}

func hidePprof(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/debug/pprof") {
			http.NotFound(w, r)
			return
		}

		h.ServeHTTP(w, r)
	})
}
