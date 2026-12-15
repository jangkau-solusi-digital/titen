package retry

import (
	"sync"
	"time"
)

// Budget limits retries to BudgetMin + BudgetRatio × requests per fixed BudgetWindow, so a struggling dependency
// doesn't get several times its normal traffic. Keep one per dependency (per host, per topic, per consumer):
// a budget shared by unrelated dependencies lets one of them spend the others' retries. It is safe for
// concurrent use.
type Budget struct {
	start    time.Time // start of the current window
	ratio    float64   // < 0 disables the budget
	requests int
	retries  int
	min      int
	window   time.Duration
	mu       sync.Mutex
}

// NewBudget returns the budget cfg describes (zero fields take their defaults). A negative BudgetRatio
// disables it: every retry is allowed.
func NewBudget(cfg Config) *Budget {
	cfg = cfg.WithDefaults()

	return &Budget{ratio: cfg.BudgetRatio, min: cfg.BudgetMin, window: cfg.BudgetWindow}
}

// Request counts one logical request (its first attempt) in the current window.
func (b *Budget) Request() {
	if b.ratio < 0 {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.rollLocked(time.Now())
	b.requests++
}

// AllowRetry spends one retry if the budget has room, and reports whether it did.
func (b *Budget) AllowRetry() bool {
	if b.ratio < 0 {
		return true
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.rollLocked(time.Now())
	if float64(b.retries) >= float64(b.min)+b.ratio*float64(b.requests) {
		return false
	}
	b.retries++

	return true
}

// rollLocked starts a new window once the current one is over.
func (b *Budget) rollLocked(now time.Time) {
	if now.Sub(b.start) < b.window {
		return
	}

	b.start = now
	b.requests = 0
	b.retries = 0
}
