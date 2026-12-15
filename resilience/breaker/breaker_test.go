package breaker

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func setupBreakerTest(t *testing.T, cfg Config) (*Breaker, func() []string) {
	t.Helper()

	var (
		mu      sync.Mutex
		changes []string
	)

	b := New("inventory", cfg, func(from, to State) {
		mu.Lock()
		defer mu.Unlock()
		changes = append(changes, from.String()+"->"+to.String())
	})

	return b, func() []string {
		mu.Lock()
		defer mu.Unlock()

		return append([]string(nil), changes...)
	}
}

func TestBreaker_Allow(t *testing.T) {
	t.Parallel()

	tripping := Config{MinRequests: 2, OpenTimeout: 50 * time.Millisecond, HalfOpenRequests: 1}

	t.Run("given a new breaker when calls succeed then stays closed", func(t *testing.T) {
		t.Parallel()

		b, changes := setupBreakerTest(t, tripping)

		done, err := b.Allow()
		done(nil)

		assert.NoError(t, err)
		assert.Equal(t, Closed, b.State())
		assert.Empty(t, changes())
	})

	t.Run("given failures above the ratio when another call comes then rejects it with ErrOpen", func(t *testing.T) {
		t.Parallel()

		b, changes := setupBreakerTest(t, tripping)
		fail(b, 2)

		_, err := b.Allow()

		assert.ErrorIs(t, err, ErrOpen)
		assert.EqualError(t, err, "breaker: open for inventory (open)")
		assert.Equal(t, Open, b.State())
		assert.Equal(t, []string{"closed->open"}, changes())
	})

	t.Run("given an open breaker when the timeout passes and the probe succeeds then closes", func(t *testing.T) {
		t.Parallel()

		b, changes := setupBreakerTest(t, tripping)
		fail(b, 2)
		time.Sleep(60 * time.Millisecond)

		done, err := b.Allow()
		done(nil)

		assert.NoError(t, err)
		assert.Equal(t, Closed, b.State())
		assert.Equal(t, []string{"closed->open", "open->half-open", "half-open->closed"}, changes())
	})

	t.Run("given excluded outcomes when they are reported then never open the breaker", func(t *testing.T) {
		t.Parallel()

		b, _ := setupBreakerTest(t, Config{MinRequests: 2})

		for range 10 {
			done, _ := b.Allow()
			done(fmt.Errorf("caller cancelled: %w", ErrExcluded))
		}

		assert.Equal(t, Closed, b.State())
	})
}

func TestBreaker_Name(t *testing.T) {
	t.Parallel()

	b, _ := setupBreakerTest(t, Config{})

	assert.Equal(t, "inventory", b.Name())
}

func TestSet_Get(t *testing.T) {
	t.Parallel()

	t.Run("given a key asked twice when Get called then returns the same breaker", func(t *testing.T) {
		t.Parallel()

		s := NewSet(2, func(key string) *Breaker { return New(key, Config{}, nil) })

		first := s.Get("a")

		assert.Same(t, first, s.Get("a"))
		assert.Equal(t, 1, s.Len())
	})

	t.Run("given a full set when a new key comes then returns no breaker", func(t *testing.T) {
		t.Parallel()

		built := 0
		s := NewSet(2, func(key string) *Breaker {
			built++
			return New(key, Config{}, nil)
		})
		s.Get("a")
		s.Get("b")

		got := s.Get("c")

		assert.Nil(t, got)
		assert.Equal(t, 2, s.Len())
		assert.Equal(t, 2, built)
	})
}

func fail(b *Breaker, n int) {
	for range n {
		done, err := b.Allow()
		if err == nil {
			done(assert.AnError)
		}
	}
}
