package retry

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestBudget_AllowRetry(t *testing.T) {
	t.Parallel()

	type args struct {
		cfg      Config
		requests int
		asks     int
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{
			name: "given the default budget when 50 requests ask twice each then allows 10 plus 20 percent",
			args: args{requests: 50, asks: 100},
			want: 20,
		},
		{
			name: "given a ratio of one half when 4 requests ask ten retries then allows 1 plus half of 4",
			args: args{cfg: Config{BudgetRatio: 0.5, BudgetMin: 1, BudgetWindow: time.Minute}, requests: 4, asks: 10},
			want: 3,
		},
		{
			name: "given a disabled budget when 100 retries ask then allows them all",
			args: args{cfg: Config{BudgetRatio: -1}, requests: 1, asks: 100},
			want: 100,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			b := NewBudget(tt.args.cfg)
			for range tt.args.requests {
				b.Request()
			}

			got := countAllowed(b, tt.args.asks)

			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("given a spent budget when the window rolls then refills the minimum", func(t *testing.T) {
		t.Parallel()

		b := NewBudget(Config{BudgetMin: 1, BudgetWindow: time.Minute})
		b.AllowRetry()
		b.start = b.start.Add(-2 * time.Minute)

		assert.True(t, b.AllowRetry())
		assert.False(t, b.AllowRetry())
	})
}

func countAllowed(b *Budget, asks int) int {
	allowed := 0
	for range asks {
		if b.AllowRetry() {
			allowed++
		}
	}

	return allowed
}
