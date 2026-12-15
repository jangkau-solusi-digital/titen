package retry

import (
	"math/rand/v2"
	"time"
)

// Defaults for every zero field of Config. Each one is covered by a test that fails if it changes.
const (
	DefaultMaxAttempts   = 3
	DefaultBaseDelay     = 100 * time.Millisecond
	DefaultMaxDelay      = 2 * time.Second
	DefaultMaxRetryAfter = 10 * time.Second
	DefaultBudgetRatio   = 0.2
	DefaultBudgetMin     = 10
	DefaultBudgetWindow  = 10 * time.Second
)

// maxBackoffShift keeps BaseDelay << attempt from overflowing.
const maxBackoffShift = 30

// Config is a retry policy. Zero fields keep the defaults documented on each field, so Config{} is a sensible
// production policy. Callers apply WithDefaults once, when they read their options.
type Config struct {
	// BudgetRatio limits retries to this share of requests in each BudgetWindow, on top of BudgetMin, so a
	// struggling dependency doesn't get 3× its normal traffic. Default 0.2 (20%). Negative disables the budget.
	BudgetRatio float64

	// MaxAttempts is the total number of attempts, the first included. Default 3. 1 disables retries.
	MaxAttempts int

	// BaseDelay and MaxDelay bound the exponential backoff with full jitter: attempt n waits a random duration in
	// [0, min(MaxDelay, BaseDelay·2ⁿ)]. Defaults 100ms and 2s.
	BaseDelay time.Duration
	MaxDelay  time.Duration

	// MaxRetryAfter caps a delay the dependency asked for (HTTP Retry-After), which replaces the backoff when
	// present. Default 10s. Callers without such a hint (Kafka) ignore it.
	MaxRetryAfter time.Duration

	// BudgetMin is how many retries per window are always allowed, so low traffic can still retry. Default 10.
	BudgetMin int

	// BudgetWindow is the budget's accounting window. Default 10s.
	BudgetWindow time.Duration
}

// WithDefaults returns c with every zero (or negative, where that means nothing) field set to its default.
// A negative BudgetRatio is kept: it disables the budget.
func (c Config) WithDefaults() Config {
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = DefaultMaxAttempts
	}
	if c.BaseDelay <= 0 {
		c.BaseDelay = DefaultBaseDelay
	}
	if c.MaxDelay <= 0 {
		c.MaxDelay = DefaultMaxDelay
	}
	if c.MaxRetryAfter <= 0 {
		c.MaxRetryAfter = DefaultMaxRetryAfter
	}
	if c.BudgetRatio == 0 {
		c.BudgetRatio = DefaultBudgetRatio
	}
	if c.BudgetMin <= 0 {
		c.BudgetMin = DefaultBudgetMin
	}
	if c.BudgetWindow <= 0 {
		c.BudgetWindow = DefaultBudgetWindow
	}

	return c
}

// Backoff returns how long to wait before retry number attempt+1 (attempt counts from 0, the first attempt): a
// random duration in [0, min(MaxDelay, BaseDelay·2^attempt)]. Full jitter spreads the retries of many clients
// evenly instead of in synchronized waves.
func (c Config) Backoff(attempt int) time.Duration {
	ceiling := c.MaxDelay
	if attempt >= 0 && attempt < maxBackoffShift {
		ceiling = min(c.MaxDelay, c.BaseDelay<<attempt)
	}

	if ceiling <= 0 {
		return 0
	}

	return rand.N(ceiling + 1) //nolint:gosec // G404: jitter, not security
}

// CapRetryAfter limits a delay the dependency asked for to MaxRetryAfter.
func (c Config) CapRetryAfter(d time.Duration) time.Duration {
	return min(d, c.MaxRetryAfter)
}
