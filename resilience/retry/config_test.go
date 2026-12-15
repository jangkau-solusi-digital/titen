package retry_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

func TestConfig_WithDefaults(t *testing.T) {
	t.Parallel()

	type args struct {
		cfg retry.Config
	}
	tests := []struct {
		name string
		args args
		want retry.Config
	}{
		{
			name: "given an empty config when defaults applied then fills every field",
			want: retry.Config{
				BudgetRatio: 0.2, MaxAttempts: 3, BaseDelay: 100 * time.Millisecond, MaxDelay: 2 * time.Second,
				MaxRetryAfter: 10 * time.Second, BudgetMin: 10, BudgetWindow: 10 * time.Second,
			},
		},
		{
			name: "given a negative ratio and one attempt when defaults applied then keeps them",
			args: args{cfg: retry.Config{BudgetRatio: -1, MaxAttempts: 1}},
			want: retry.Config{
				BudgetRatio: -1, MaxAttempts: 1, BaseDelay: 100 * time.Millisecond, MaxDelay: 2 * time.Second,
				MaxRetryAfter: 10 * time.Second, BudgetMin: 10, BudgetWindow: 10 * time.Second,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.cfg.WithDefaults())
		})
	}
}

func TestConfig_Backoff(t *testing.T) {
	t.Parallel()

	type args struct {
		cfg     retry.Config
		attempt int
	}
	tests := []struct {
		name        string
		args        args
		wantCeiling time.Duration
		wantSpread  bool
	}{
		{name: "given the defaults when the first retry waits then stays within 100ms", args: args{cfg: retry.Config{}.WithDefaults()}, wantCeiling: 100 * time.Millisecond, wantSpread: true},
		{name: "given the defaults when the third retry waits then stays within 400ms", args: args{cfg: retry.Config{}.WithDefaults(), attempt: 2}, wantCeiling: 400 * time.Millisecond, wantSpread: true},
		{name: "given the defaults when the sixth retry waits then is capped at 2s", args: args{cfg: retry.Config{}.WithDefaults(), attempt: 5}, wantCeiling: 2 * time.Second, wantSpread: true},
		{name: "given a huge attempt when backing off then never overflows the cap", args: args{cfg: retry.Config{}.WithDefaults(), attempt: 100}, wantCeiling: 2 * time.Second, wantSpread: true},
		{name: "given no delays configured when backing off then never waits", args: args{attempt: 3}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			lo, hi := backoffRange(tt.args.cfg, tt.args.attempt)

			assert.GreaterOrEqual(t, lo, time.Duration(0))
			assert.LessOrEqual(t, hi, tt.wantCeiling)
			assert.Equal(t, tt.wantSpread, hi > tt.wantCeiling/2)
		})
	}
}

func TestConfig_CapRetryAfter(t *testing.T) {
	t.Parallel()

	type args struct {
		d time.Duration
	}
	tests := []struct {
		name string
		args args
		want time.Duration
	}{
		{name: "given a short Retry-After when capped then keeps it", args: args{d: 3 * time.Second}, want: 3 * time.Second},
		{name: "given a long Retry-After when capped then caps it at 10s", args: args{d: time.Minute}, want: 10 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, retry.Config{}.WithDefaults().CapRetryAfter(tt.args.d))
		})
	}
}

func backoffRange(cfg retry.Config, attempt int) (lo, hi time.Duration) {
	lo = time.Duration(1 << 62)
	for range 2000 {
		d := cfg.Backoff(attempt)
		lo, hi = min(lo, d), max(hi, d)
	}

	return lo, hi
}
