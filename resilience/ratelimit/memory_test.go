package ratelimit

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func setupMemoryTest(t *testing.T, limit Limit, opts ...MemoryOption) (*Memory, *time.Time) {
	t.Helper()

	now := time.Unix(0, 0)
	m := NewMemory(limit, opts...)
	m.now = func() time.Time { return now }

	return m, &now
}

func TestMemory_Allow(t *testing.T) {
	t.Parallel()

	t.Run("given a fresh key when the burst is used then allows each event", func(t *testing.T) {
		t.Parallel()

		m, _ := setupMemoryTest(t, PerSecond(1, 2))

		first, err1 := m.Allow(context.Background(), "ip")
		second, err2 := m.Allow(context.Background(), "ip")

		assert.NoError(t, err1)
		assert.NoError(t, err2)
		assert.True(t, first.Allowed)
		assert.True(t, second.Allowed)
	})

	t.Run("given an exhausted burst when another event comes then rejects it with a retry-after", func(t *testing.T) {
		t.Parallel()

		m, _ := setupMemoryTest(t, PerSecond(1, 2))
		_, _ = m.Allow(context.Background(), "ip")
		_, _ = m.Allow(context.Background(), "ip")

		got, err := m.Allow(context.Background(), "ip")

		assert.NoError(t, err)
		assert.False(t, got.Allowed)
		assert.Positive(t, got.RetryAfter)
		assert.Equal(t, 1, got.RetryAfterSeconds())
	})

	t.Run("given an exhausted key when another key asks then allows it", func(t *testing.T) {
		t.Parallel()

		m, _ := setupMemoryTest(t, PerSecond(1, 1))
		_, _ = m.Allow(context.Background(), "ip")

		got, _ := m.Allow(context.Background(), "other-ip")

		assert.True(t, got.Allowed)
	})

	t.Run("given rejected events when a second passes then allows again", func(t *testing.T) {
		t.Parallel()

		m, now := setupMemoryTest(t, PerSecond(1, 1))
		_, _ = m.Allow(context.Background(), "k")
		for range 5 {
			_, _ = m.Allow(context.Background(), "k")
		}
		*now = now.Add(time.Second)

		got, _ := m.Allow(context.Background(), "k")

		assert.True(t, got.Allowed)
	})

	t.Run("given more keys than the bound when allowed then keeps at most the bound", func(t *testing.T) {
		t.Parallel()

		m, _ := setupMemoryTest(t, PerSecond(1, 1), WithMaxKeys(100))

		for i := range 1000 {
			_, _ = m.Allow(context.Background(), strconv.Itoa(i))
		}

		assert.LessOrEqual(t, m.Len(), 100)
	})

	t.Run("given an idle key when the idle TTL passes then forgets it", func(t *testing.T) {
		t.Parallel()

		m, now := setupMemoryTest(t, PerSecond(1, 1), WithIdleTTL(time.Minute))
		_, _ = m.Allow(context.Background(), "old")
		*now = now.Add(2 * time.Minute)

		_, _ = m.Allow(context.Background(), "new")

		assert.Equal(t, 1, m.Len())
	})

	t.Run("given concurrent callers when allowed then stays within the key bound", func(t *testing.T) {
		t.Parallel()

		m := NewMemory(PerSecond(1000, 1000), WithMaxKeys(50))
		var wg sync.WaitGroup

		for i := range 32 {
			wg.Go(func() {
				for j := range 500 {
					_, _ = m.Allow(context.Background(), strconv.Itoa((i*j)%200))
				}
			})
		}
		wg.Wait()

		assert.LessOrEqual(t, m.Len(), 50)
	})
}

func TestNewMemory(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []MemoryOption
	}
	tests := []struct {
		name        string
		args        args
		wantMaxKeys int
		wantIdleTTL time.Duration
	}{
		{name: "given no options when built then bounds 100,000 keys idle for 10 minutes", wantMaxKeys: 100_000, wantIdleTTL: 10 * time.Minute},
		{name: "given options when built then uses them", args: args{opts: []MemoryOption{WithMaxKeys(5), WithIdleTTL(time.Second)}}, wantMaxKeys: 5, wantIdleTTL: time.Second},
		{name: "given non-positive options when built then keeps the defaults", args: args{opts: []MemoryOption{WithMaxKeys(0), WithIdleTTL(-time.Second)}}, wantMaxKeys: 100_000, wantIdleTTL: 10 * time.Minute},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := NewMemory(PerSecond(1, 1), tt.args.opts...)

			assert.Equal(t, tt.wantMaxKeys, got.maxKeys)
			assert.Equal(t, tt.wantIdleTTL, got.idleTTL)
		})
	}
}

func TestPerMinute(t *testing.T) {
	t.Parallel()

	got := PerMinute(30, 1)

	assert.InDelta(t, 0.5, got.Rate, 1e-9)
	assert.Equal(t, 1, got.Burst)
}

func TestResult_RetryAfterSeconds(t *testing.T) {
	t.Parallel()

	type args struct {
		retryAfter time.Duration
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{name: "given no wait when rounded then returns at least 1", want: 1},
		{name: "given part of a second when rounded then rounds up to 1", args: args{retryAfter: 10 * time.Millisecond}, want: 1},
		{name: "given 1.5 seconds when rounded then rounds up to 2", args: args{retryAfter: 1500 * time.Millisecond}, want: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, Result{RetryAfter: tt.args.retryAfter}.RetryAfterSeconds())
		})
	}
}
