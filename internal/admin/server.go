package admin

import (
	"context"
	"errors"
	"io"
	stdlog "log"
	"net"
	"net/http"
	"net/http/pprof"
	"strings"
	"time"

	"github.com/jangkau-solusi-digital/titen/internal/envelope"
	"github.com/jangkau-solusi-digital/titen/log"
)

// StopBudget caps how long the admin server gets to stop, carved out of the server's shutdown budget.
const StopBudget = time.Second

var _ io.Writer = errorLog{}

// Config configures the admin HTTP server.
type Config struct {
	// Metrics is served at /metrics when set (for example a Prometheus exporter handler).
	Metrics http.Handler

	// ErrorLog receives net/http's internal errors (default: a warn line "admin server error").
	ErrorLog *stdlog.Logger

	// Addr is the listen address.
	Addr string

	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	IdleTimeout       time.Duration
	MaxHeaderBytes    int
}

// Server is the admin HTTP server.
type Server struct {
	srv *http.Server
}

// errorLog routes net/http's internal errors of the admin server to the log.
type errorLog struct{}

// NewServer returns the admin server, answering /readyz from ready. Nothing listens until Serve.
func NewServer(cfg Config, ready *Readiness) *Server {
	if cfg.ErrorLog == nil {
		cfg.ErrorLog = stdlog.New(errorLog{}, "", 0)
	}

	return &Server{srv: &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux(cfg.Metrics, ready),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		// pprof profile/trace stream for up to the requested seconds (30 by default), so no write timeout here.
		IdleTimeout:    cfg.IdleTimeout,
		MaxHeaderBytes: cfg.MaxHeaderBytes,
		ErrorLog:       cfg.ErrorLog,
	}}
}

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.srv.Addr }

// Handler returns the admin handler, for tests.
func (s *Server) Handler() http.Handler { return s.srv.Handler }

// Serve serves on ln until Shutdown; it returns nil after a clean shutdown.
func (s *Server) Serve(ln net.Listener) error {
	if err := s.srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

// Shutdown stops the server within StopBudget (and never past ctx), closing connections after it. Once the
// caller's budget is spent ctx is already done and Close runs at once, so the server's own shutdown never overruns.
func (s *Server) Shutdown(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, StopBudget)
	defer cancel()

	if err := s.srv.Shutdown(ctx); err != nil {
		_ = s.srv.Close()
	}
}

// Write implements io.Writer for http.Server.ErrorLog.
func (errorLog) Write(p []byte) (int, error) {
	log.Warn(context.Background(), "admin server error", log.Str("error", strings.TrimSpace(string(p))))
	return len(p), nil
}

func mux(metrics http.Handler, ready *Readiness) *http.ServeMux {
	m := http.NewServeMux()

	m.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		writeProbe(w, http.StatusOK, envelope.Body{Message: "alive", Data: map[string]any{"status": statusUp}})
	})

	m.HandleFunc("GET /readyz", ready.serveReady)

	m.HandleFunc("/debug/pprof/", pprof.Index)
	m.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	m.HandleFunc("/debug/pprof/profile", pprof.Profile)
	m.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	m.HandleFunc("/debug/pprof/trace", pprof.Trace)

	if metrics != nil {
		m.Handle("/metrics", metrics)
	}

	return m
}
