package ratelimit

import (
	"container/list"
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Defaults for the memory limiter. Each one is covered by a test that fails if it changes.
const (
	// DefaultMaxKeys covers the distinct clients a busy pod sees in DefaultIdleTTL, while keeping a flood of
	// spoofed keys to tens of megabytes.
	DefaultMaxKeys = 100_000

	// DefaultIdleTTL is long enough that a client pausing between bursts keeps its bucket, short enough that
	// one-off keys don't sit around.
	DefaultIdleTTL = 10 * time.Minute
)

var _ Limiter = (*Memory)(nil)

// Memory is an in-process Limiter with one token bucket per key. It only limits the process it runs in.
type Memory struct {
	now     func() time.Time
	buckets map[string]*list.Element
	lru     *list.List
	limit   Limit
	maxKeys int
	idleTTL time.Duration
	mu      sync.Mutex
}

// bucket is one key's token bucket and its place in the LRU.
type bucket struct {
	lastSeen time.Time
	limiter  *rate.Limiter
	key      string
}

// NewMemory returns an in-memory limiter applying limit to every key.
func NewMemory(limit Limit, opts ...MemoryOption) *Memory {
	m := &Memory{
		now:     time.Now,
		buckets: make(map[string]*list.Element),
		lru:     list.New(),
		limit:   limit,
		maxKeys: DefaultMaxKeys,
		idleTTL: DefaultIdleTTL,
	}
	for _, o := range opts {
		o(m)
	}

	return m
}

// Allow implements Limiter. It never returns an error.
func (m *Memory) Allow(_ context.Context, key string) (Result, error) {
	now := m.now()

	m.mu.Lock()
	b := m.bucketLocked(key, now)
	r := b.limiter.ReserveN(now, 1)
	m.mu.Unlock()

	if !r.OK() { // burst 0: nothing can ever pass
		return Result{Allowed: false, Remaining: 0, RetryAfter: time.Second}, nil
	}

	if wait := r.DelayFrom(now); wait > 0 {
		r.CancelAt(now) // don't consume a token for a rejected event
		return Result{Allowed: false, Remaining: 0, RetryAfter: wait}, nil
	}

	return Result{Allowed: true, Remaining: int(b.limiter.TokensAt(now))}, nil
}

// Len reports how many keys are currently tracked.
func (m *Memory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	return len(m.buckets)
}

// bucketLocked returns the bucket for key, creating it and evicting stale or excess buckets as needed.
func (m *Memory) bucketLocked(key string, now time.Time) *bucket {
	if el, ok := m.buckets[key]; ok {
		b := el.Value.(*bucket)
		b.lastSeen = now
		m.lru.MoveToFront(el)

		return b
	}

	m.evictLocked(now)

	b := &bucket{key: key, lastSeen: now, limiter: rate.NewLimiter(rate.Limit(m.limit.Rate), m.limit.Burst)}
	m.buckets[key] = m.lru.PushFront(b)

	return b
}

// evictLocked drops idle buckets from the back of the LRU, then the oldest ones while over the key bound.
func (m *Memory) evictLocked(now time.Time) {
	for back := m.lru.Back(); back != nil; back = m.lru.Back() {
		b := back.Value.(*bucket)
		if now.Sub(b.lastSeen) < m.idleTTL && m.lru.Len() < m.maxKeys {
			return
		}

		m.lru.Remove(back)
		delete(m.buckets, b.key)
	}
}
