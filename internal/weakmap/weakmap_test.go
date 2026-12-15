// Testify, sub-tests. An internal test: the collection case counts the map's entries directly.
package weakmap

import (
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type object struct{ _ [16]byte }

func setupMapTest(t *testing.T) *Map[object, *int] {
	t.Helper()

	return &Map[object, *int]{}
}

func TestMap_LoadOrStore(t *testing.T) {
	t.Parallel()

	t.Run("given an empty map when LoadOrStore called then stores the value", func(t *testing.T) {
		t.Parallel()

		m := setupMapTest(t)
		key, val := &object{}, new(int)

		got, loaded := m.LoadOrStore(key, val, nil)

		assert.False(t, loaded)
		assert.Same(t, val, got)
		runtime.KeepAlive(key)
	})

	t.Run("given a stored key when LoadOrStore called again then the earlier value wins", func(t *testing.T) {
		t.Parallel()

		m := setupMapTest(t)
		key, first := &object{}, new(int)
		m.LoadOrStore(key, first, nil)

		got, loaded := m.LoadOrStore(key, new(int), nil)

		assert.True(t, loaded)
		assert.Same(t, first, got)
		runtime.KeepAlive(key)
	})

	t.Run("given a stored key when it is collected then the entry is removed and onCollect runs", func(t *testing.T) {
		t.Parallel()

		m := setupMapTest(t)
		collected := make(chan *int, 1)
		val := new(int)
		m.LoadOrStore(&object{}, val, func(v *int) { collected <- v })

		got := awaitCollect(collected)

		assert.Same(t, val, got)
		assert.Zero(t, entries(m))
	})
}

func TestMap_Load(t *testing.T) {
	t.Parallel()

	t.Run("given a stored key when Load called then returns its value", func(t *testing.T) {
		t.Parallel()

		m := setupMapTest(t)
		key, val := &object{}, new(int)
		m.LoadOrStore(key, val, nil)

		got, ok := m.Load(key)

		assert.True(t, ok)
		assert.Same(t, val, got)
		runtime.KeepAlive(key)
	})

	t.Run("given an unknown key when Load called then reports false", func(t *testing.T) {
		t.Parallel()

		m := setupMapTest(t)

		got, ok := m.Load(&object{})

		assert.False(t, ok)
		assert.Nil(t, got)
	})
}

func awaitCollect(collected <-chan *int) *int {
	deadline := time.After(5 * time.Second)
	for {
		runtime.GC()
		select {
		case v := <-collected:
			return v
		case <-deadline:
			return nil
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func entries(m *Map[object, *int]) int {
	n := 0
	m.m.Range(func(any, any) bool { n++; return true })

	return n
}
