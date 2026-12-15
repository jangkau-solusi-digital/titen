package admin

import (
	"sync/atomic"

	"github.com/alexliesenfeld/health"
)

// Readiness answers "should this instance get traffic?": no while draining, else only when every check passes.
type Readiness struct {
	checker  health.Checker
	draining atomic.Bool
}
