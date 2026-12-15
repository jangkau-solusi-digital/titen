package weakmap

import (
	"runtime"
	"sync"
	"weak"
)

// Map maps *K to V without keeping the K values alive. An entry is removed once its key is garbage collected.
// V is compared on removal, so it must be comparable (use a pointer for mutable state). The zero Map is ready to use.
type Map[K any, V comparable] struct {
	m sync.Map // weak.Pointer[K] → V; weak pointers stay comparable after their target is collected
}

type entry[K any, V comparable] struct {
	key weak.Pointer[K]
	val V
}

// Load returns the value stored for key.
func (m *Map[K, V]) Load(key *K) (V, bool) {
	v, ok := m.m.Load(weak.Make(key))
	if !ok {
		var zero V

		return zero, false
	}

	return v.(V), true
}

// LoadOrStore returns the value already stored for key, or stores v and returns it. loaded reports which.
// When v is stored, onCollect (if not nil) runs with v after key is garbage collected and the entry removed;
// it must not reference key, or key is never collected.
func (m *Map[K, V]) LoadOrStore(key *K, v V, onCollect func(V)) (actual V, loaded bool) {
	wk := weak.Make(key)
	if prev, ok := m.m.LoadOrStore(wk, v); ok {
		return prev.(V), true
	}

	runtime.AddCleanup(key, func(e entry[K, V]) {
		m.m.CompareAndDelete(e.key, e.val)
		if onCollect != nil {
			onCollect(e.val)
		}
	}, entry[K, V]{key: wk, val: v})

	return v, false
}
