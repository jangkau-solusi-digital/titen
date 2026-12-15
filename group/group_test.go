// Testify, sub-tests: each case arranges different tasks.
package group_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/group"
)

func setupGroupTest(t *testing.T) (*group.Group, context.Context) {
	t.Helper()

	return group.WithContext(context.Background())
}

func TestGroup_Go(t *testing.T) {
	t.Parallel()

	t.Run("given a panicking task when waited then returns a PanicError and cancels the others", func(t *testing.T) {
		t.Parallel()

		g, ctx := setupGroupTest(t)
		var cancelled atomic.Bool
		g.Go("panics", func(context.Context) error { panic("nil map") })
		g.Go("waits", func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				cancelled.Store(true)
			case <-time.After(2 * time.Second):
			}

			return nil
		})

		err := g.Wait()

		var pe *titen.PanicError
		assert.ErrorAs(t, err, &pe)
		assert.True(t, cancelled.Load())
		assert.Error(t, ctx.Err())
	})

	t.Run("given a failing task when waited then returns its error", func(t *testing.T) {
		t.Parallel()

		g, _ := setupGroupTest(t)
		g.Go("a", func(context.Context) error { return assert.AnError })

		err := g.Wait()

		assert.ErrorIs(t, err, assert.AnError)
	})

	t.Run("given a limit of two when ten tasks run then at most two run at once", func(t *testing.T) {
		t.Parallel()

		g, _ := setupGroupTest(t)
		g.SetLimit(2)
		var running, peak atomic.Int32

		for range 10 {
			g.Go("task", trackPeak(&running, &peak))
		}
		err := g.Wait()

		assert.NoError(t, err)
		assert.LessOrEqual(t, peak.Load(), int32(2))
	})
}

func TestGroup_TryGo(t *testing.T) {
	t.Parallel()

	t.Run("given a free slot when TryGo called then starts the task", func(t *testing.T) {
		t.Parallel()

		g, _ := setupGroupTest(t)
		g.SetLimit(1)

		started := g.TryGo("task", func(context.Context) error { return nil })

		assert.True(t, started)
		assert.NoError(t, g.Wait())
	})

	t.Run("given a full group when TryGo called then refuses without blocking", func(t *testing.T) {
		t.Parallel()

		g, _ := setupGroupTest(t)
		g.SetLimit(1)
		release := make(chan struct{})
		g.Go("busy", func(context.Context) error {
			<-release
			return nil
		})

		started := g.TryGo("task", func(context.Context) error { return nil })
		close(release)

		assert.False(t, started)
		assert.NoError(t, g.Wait())
	})
}

func trackPeak(running, peak *atomic.Int32) func(context.Context) error {
	return func(context.Context) error {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}

		time.Sleep(5 * time.Millisecond)
		running.Add(-1)

		return nil
	}
}
