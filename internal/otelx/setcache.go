package otelx

import (
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel/attribute"
)

// OtherValue replaces an attribute value that is invalid or past a cardinality cap, as semconv does for unknown
// values.
const OtherValue = "_OTHER"

// SetCache caches one attribute.Set per key, so a hot path doesn't rebuild the set on every record, and caps how
// many keys it holds, so a metric's series count stays bounded. Past the cap, or for a key build rejects, Get
// returns the fallback set. It is safe for concurrent use.
type SetCache[K comparable] struct {
	other attribute.Set
	clone func(K) K
	sets  sync.Map // K → attribute.Set
	n     atomic.Int32
	limit int32
}

// NewSetCache returns a cache of at most limit sets that falls back to other. clone, which may be nil, copies a
// key before it is stored, so a key holding a substring of a larger string doesn't keep that string alive.
func NewSetCache[K comparable](limit int32, other attribute.Set, clone func(K) K) *SetCache[K] {
	return &SetCache[K]{limit: limit, other: other, clone: clone}
}

// Get returns the cached set of key. On a miss under the cap it stores what build returns; build reports false to
// reject the key, which then gets the fallback set and takes no slot.
func (c *SetCache[K]) Get(key K, build func(K) (attribute.Set, bool)) attribute.Set {
	if set, ok := c.sets.Load(key); ok {
		return set.(attribute.Set)
	}

	if c.n.Add(1) > c.limit {
		c.n.Add(-1)

		return c.other
	}

	set, ok := build(key)
	if !ok {
		c.n.Add(-1)

		return c.other
	}

	if c.clone != nil {
		key = c.clone(key)
	}

	stored, loaded := c.sets.LoadOrStore(key, set)
	if loaded {
		c.n.Add(-1)
	}

	return stored.(attribute.Set)
}

// Len returns how many sets the cache holds.
func (c *SetCache[K]) Len() int { return int(c.n.Load()) }
