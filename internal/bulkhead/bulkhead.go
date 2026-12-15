package bulkhead

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// MaxWait is how long a request waits for a free slot before it is shed.
const MaxWait = 20 * time.Millisecond

// Bulkhead is a semaphore on in-flight requests.
type Bulkhead struct {
	sem        chan struct{}
	activeOnce sync.Once
}

// New returns a bulkhead with n slots.
func New(n int) *Bulkhead { return &Bulkhead{sem: make(chan struct{}, n)} }

// Acquire takes a slot, waiting at most MaxWait (and never past ctx). It reports whether it got one; a caller that
// got one must Release it.
func (b *Bulkhead) Acquire(ctx context.Context) bool {
	select {
	case b.sem <- struct{}{}:
		return true
	default:
	}

	t := time.NewTimer(MaxWait)
	defer t.Stop()

	select {
	case b.sem <- struct{}{}:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

// Release frees a slot taken by Acquire.
func (b *Bulkhead) Release() { <-b.sem }

// InFlight returns the slots in use right now.
func (b *Bulkhead) InFlight() int { return len(b.sem) }

// ReportActive registers an observable up-down counter (http.server.active_requests, rpc.server.active_requests...)
// reporting InFlight, once. Dashboards plot it next to the limit to show how close a pod is to shedding load. Call
// it on the first request, so a bulkhead that never serves reports nothing.
func (b *Bulkhead) ReportActive(scope, name, description string) {
	b.activeOnce.Do(func() {
		_, err := otel.GetMeterProvider().Meter(scope).Int64ObservableUpDownCounter(name,
			metric.WithDescription(description),
			metric.WithUnit("{request}"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				o.Observe(int64(b.InFlight()))
				return nil
			}),
		)
		if err != nil {
			otel.Handle(err)
		}
	})
}
