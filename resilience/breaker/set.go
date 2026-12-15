package breaker

import "sync"

// Set is a bounded collection of breakers, one per key (host, topic, tenant). Breakers are built on first use;
// once maxKeys keys exist, new keys get no breaker, so a flood of distinct keys can't grow memory or metric
// series without limit. It is safe for concurrent use.
type Set struct {
	build   func(key string) *Breaker
	entries map[string]*Breaker
	maxKeys int
	mu      sync.RWMutex
}

// NewSet returns an empty set holding at most maxKeys breakers, each made by build (typically New with an
// onChange that records the key's state gauge).
func NewSet(maxKeys int, build func(key string) *Breaker) *Set {
	return &Set{build: build, maxKeys: maxKeys, entries: make(map[string]*Breaker)}
}

// Get returns key's breaker, building it on first use, or nil when the set is full and key is new: callers go
// ahead without a breaker then.
func (s *Set) Get(key string) *Breaker {
	s.mu.RLock()
	b, ok := s.entries[key]
	s.mu.RUnlock()

	if ok {
		return b
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if b, ok = s.entries[key]; ok {
		return b
	}
	if len(s.entries) >= s.maxKeys {
		return nil
	}

	b = s.build(key)
	s.entries[key] = b

	return b
}

// Len returns how many breakers the set holds.
func (s *Set) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return len(s.entries)
}
