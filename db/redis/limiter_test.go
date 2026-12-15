package titenredis

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

func TestGCRAParams(t *testing.T) {
	t.Parallel()

	type args struct {
		limit ratelimit.Limit
	}
	tests := []struct {
		name         string
		args         args
		wantEmission time.Duration
		wantWindow   time.Duration
	}{
		{
			name:         "given 50 per second with a burst of 10 when computing GCRA then one token every 20ms and a 200ms window",
			args:         args{limit: ratelimit.PerSecond(50, 10)},
			wantEmission: 20 * time.Millisecond,
			wantWindow:   200 * time.Millisecond,
		},
		{
			name:         "given 30 per minute with no burst when computing GCRA then the burst is raised to 1",
			args:         args{limit: ratelimit.PerMinute(30, 0)},
			wantEmission: 2 * time.Second,
			wantWindow:   2 * time.Second,
		},
		{
			name:         "given a zero rate when computing GCRA then tokens never arrive",
			args:         args{limit: ratelimit.PerSecond(0, 5)},
			wantEmission: neverInterval,
			wantWindow:   neverInterval,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			emission, window := gcraParams(tt.args.limit)

			assert.Equal(t, tt.wantEmission, emission)
			assert.Equal(t, tt.wantWindow, window)
		})
	}
}

func TestLimiter_Allow(t *testing.T) {
	t.Parallel()

	uniqueKey := func(prefix string) string { return prefix + strconv.FormatInt(time.Now().UnixNano(), 36) }

	t.Run("given steady load well under the rate when allowing then nothing is rejected", func(t *testing.T) {
		t.Parallel()

		l := NewLimiter(newTestClient(t), ratelimit.PerSecond(500, 100))
		key := uniqueKey("steady-")

		rejected := 0
		for range 200 {
			res, err := l.Allow(context.Background(), key)
			assert.NoError(t, err)
			if !res.Allowed {
				rejected++
			}
			time.Sleep(10 * time.Millisecond)
		}

		assert.Zero(t, rejected)
	})

	t.Run("given a stored TAT far in the future when allowing then a clock step back starts a fresh bucket", func(t *testing.T) {
		t.Parallel()

		rdb := newTestClient(t)
		l := NewLimiter(rdb, ratelimit.PerSecond(10, 5))
		key := uniqueKey("clock-")
		tm, err := rdb.Time(context.Background()).Result()
		assert.NoError(t, err)
		future := float64(tm.Unix()-1483228800) + 60
		assert.NoError(t, rdb.Set(context.Background(), DefaultKeyPrefix+key, strconv.FormatFloat(future, 'f', 6, 64), time.Minute).Err())

		res, err := l.Allow(context.Background(), key)

		assert.NoError(t, err)
		assert.True(t, res.Allowed)
	})

	t.Run("given a burst of 3 when ten calls arrive at once then exactly 3 are allowed", func(t *testing.T) {
		t.Parallel()

		l := NewLimiter(newTestClient(t), ratelimit.PerSecond(1, 3))
		key := uniqueKey("burst-")

		allowed := 0
		for range 10 {
			res, err := l.Allow(context.Background(), key)
			assert.NoError(t, err)
			if res.Allowed {
				allowed++
			}
		}

		assert.Equal(t, 3, allowed)
	})

	t.Run("given two replicas sharing a key when the burst is spent then both see the same limit", func(t *testing.T) {
		t.Parallel()

		rdb := newTestClient(t)
		key := uniqueKey("ip-")
		podA := NewLimiter(rdb, ratelimit.PerMinute(1, 2))
		podB := NewLimiter(rdb, ratelimit.PerMinute(1, 2))
		for _, l := range []*Limiter{podA, podB} {
			res, err := l.Allow(context.Background(), key)
			assert.NoError(t, err)
			assert.True(t, res.Allowed)
		}

		res, err := podA.Allow(context.Background(), key)

		assert.NoError(t, err)
		assert.False(t, res.Allowed)
		assert.Greater(t, res.RetryAfter, 50*time.Second)
		n, err := rdb.Exists(context.Background(), DefaultKeyPrefix+key).Result()
		assert.NoError(t, err)
		assert.Equal(t, int64(1), n)
	})

	t.Run("given an unreachable store when allowing then the error names the limiter", func(t *testing.T) {
		t.Parallel()

		rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 100 * time.Millisecond})
		t.Cleanup(func() { _ = rdb.Close() })

		_, err := NewLimiter(rdb, ratelimit.PerSecond(1, 1), WithKeyPrefix("x:")).Allow(context.Background(), "k")

		assert.ErrorContains(t, err, "titenredis: rate limit")
	})
}
