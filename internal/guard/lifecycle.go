package guard

import "sync"

// Lifecycle counts in-flight calls and refuses new ones once closed. A mutex rather than a WaitGroup: Add after
// Wait has started is not allowed, and Shutdown must also observe the count. The zero value is ready to use.
type Lifecycle struct {
	drained chan struct{} // made by Close; closed when n reaches 0 after that
	n       int
	mu      sync.Mutex
	closed  bool
}

// Acquire registers a new call; false once Close was called.
func (l *Lifecycle) Acquire() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.closed {
		return false
	}

	l.n++

	return true
}

// Release ends a call registered with Acquire.
func (l *Lifecycle) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.n--
	if l.closed && l.n == 0 {
		// n can only reach 0 once after Close: Acquire refuses new calls.
		close(l.drained)
	}
}

// Close refuses new calls (idempotent) and returns a channel closed once no call is in flight.
func (l *Lifecycle) Close() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.closed {
		return l.drained
	}

	l.closed = true
	l.drained = make(chan struct{})
	if l.n == 0 {
		close(l.drained)
	}

	return l.drained
}

// InFlight returns the number of calls still running.
func (l *Lifecycle) InFlight() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.n
}
