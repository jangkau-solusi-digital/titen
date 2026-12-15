package admin

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/alexliesenfeld/health"

	"github.com/jangkau-solusi-digital/titen/internal/envelope"
	"github.com/jangkau-solusi-digital/titen/log"
)

// CheckTimeout bounds each readiness check, below a typical probe timeoutSeconds.
const CheckTimeout = time.Second

// Probe statuses in the data of /livez and /readyz.
const (
	statusDown = "down"
	statusUp   = "up"
)

// Check is a named readiness check.
type Check struct {
	Fn   func(ctx context.Context) error
	Name string
}

// NewReadiness returns a readiness tracker for checks. Stop it when the server stops.
func NewReadiness(checks []Check) *Readiness {
	opts := []health.CheckerOption{
		health.WithCacheDuration(time.Second),
		health.WithTimeout(2 * CheckTimeout),
		health.WithStatusListener(logChange),
	}

	for _, c := range checks {
		opts = append(opts, health.WithCheck(health.Check{Name: c.Name, Check: c.Fn, Timeout: CheckTimeout}))
	}

	return &Readiness{checker: health.NewChecker(opts...)}
}

// SetDraining marks the server as shutting down: from now on it is never ready.
func (r *Readiness) SetDraining() { r.draining.Store(true) }

// Draining reports whether SetDraining was called.
func (r *Readiness) Draining() bool { return r.draining.Load() }

// Ready reports whether the server should get traffic: not draining and every check passing.
func (r *Readiness) Ready(ctx context.Context) bool {
	return !r.Draining() && r.checker.Check(ctx).Status == health.StatusUp
}

// Stop stops the checker.
func (r *Readiness) Stop() { r.checker.Stop() }

// serveReady answers /readyz: 200 when every check passes, 503 while draining or when one fails.
func (r *Readiness) serveReady(w http.ResponseWriter, req *http.Request) {
	if r.Draining() {
		writeProbe(w, http.StatusServiceUnavailable, envelope.Body{
			Message: "draining",
			Data:    map[string]any{"status": statusDown},
			Errors:  []envelope.Error{{Key: "server", Message: "shutting down"}},
		})

		return
	}

	res := r.checker.Check(req.Context())
	checks, errs := checkStatuses(res)

	if res.Status != health.StatusUp {
		writeProbe(w, http.StatusServiceUnavailable, envelope.Body{
			Message: "not ready",
			Data:    map[string]any{"status": statusDown, "checks": checks},
			Errors:  errs,
		})

		return
	}

	writeProbe(w, http.StatusOK, envelope.Body{Message: "ready", Data: map[string]any{"status": statusUp, "checks": checks}})
}

// checkStatuses lists every check as up or down, and the failed ones as errors sorted by name, without their
// error text.
func checkStatuses(res health.CheckerResult) (map[string]string, []envelope.Error) {
	checks := make(map[string]string, len(res.Details))

	var errs []envelope.Error

	for name, c := range res.Details {
		if c.Status == health.StatusUp {
			checks[name] = statusUp
			continue
		}

		checks[name] = statusDown
		errs = append(errs, envelope.Error{Key: name, Message: "check failed"})
	}

	slices.SortFunc(errs, func(a, b envelope.Error) int { return strings.Compare(a.Key, b.Key) })

	return checks, errs
}

// logChange logs a readiness change with the errors of the failing checks, which /readyz never exposes.
func logChange(ctx context.Context, state health.CheckerState) {
	var failed []string

	for name, c := range state.CheckState {
		if c.Result != nil {
			failed = append(failed, name+": "+c.Result.Error())
		}
	}

	slices.Sort(failed)

	lvl := log.WarnLevel
	if state.Status == health.StatusUp {
		lvl = log.InfoLevel
	}

	log.Level(ctx, lvl, "readiness changed", log.Str("status", string(state.Status)), log.Strs("failed_checks", failed))
}

// writeProbe writes a probe response that no cache may keep.
func writeProbe(w http.ResponseWriter, code int, b envelope.Body) {
	w.Header().Set("Cache-Control", "no-store")
	envelope.Write(w, code, b)
}
