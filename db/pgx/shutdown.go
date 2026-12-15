package titenpgx

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/weakmap"
)

// pools remembers each pool's shutdown state without keeping the pool alive. A pool closed with pool.Close and
// dropped loses its entry, and its metric callbacks are unregistered, when it is garbage collected.
var pools weakmap.Map[pgxpool.Pool, *poolState]

// poolState is what titenpgx remembers per pool. It never references the pool, so it can't keep it alive.
type poolState struct {
	reg     metric.Registration // nil for pools not built by NewPool
	closed  chan struct{}       // closed when pool.Close returns
	timeout time.Duration
	unreg   sync.Once
	start   sync.Once
}

// Shutdown closes pool without hanging: pgxpool.Pool.Close blocks until every acquired connection is released,
// possibly forever, so Shutdown runs it in the background and waits at most the shutdown timeout (WithShutdownTimeout
// at NewPool, default 5s) or ctx's deadline, whichever is sooner. New Acquire calls fail at once (pgxpool rejects
// them as soon as Close starts). On timeout it returns an error wrapping ctx's error and naming how many connections
// were still acquired; the close keeps running and finishes when they are released. Shutdown also unregisters the
// pool's metric callbacks. It is idempotent: a later call waits again for the same close.
//
// Pools not built by NewPool get the default timeout.
func Shutdown(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return nil
	}

	st := poolStateFor(pool)
	st.unregister()
	st.start.Do(func() {
		go func() {
			pool.Close()
			close(st.closed)
		}()
	})

	ctx, cancel := context.WithTimeout(ctx, st.timeout)
	defer cancel()

	select {
	case <-st.closed:
		return nil
	case <-ctx.Done():
		n := pool.Stat().AcquiredConns()

		return errs.Wrap(ctx.Err(), "titenpgx: shutdown: %d connections still acquired", n)
	}
}

func (s *poolState) unregister() {
	s.unreg.Do(func() {
		if s.reg != nil {
			_ = s.reg.Unregister()
		}
	})
}

// track registers st for pool and returns the state stored for it (an earlier one wins).
func track(pool *pgxpool.Pool, st *poolState) *poolState {
	st.closed = make(chan struct{})
	actual, _ := pools.LoadOrStore(pool, st, (*poolState).unregister)

	return actual
}

func poolStateFor(pool *pgxpool.Pool) *poolState {
	if st, ok := pools.Load(pool); ok {
		return st
	}

	return track(pool, &poolState{timeout: DefaultShutdownTimeout})
}
