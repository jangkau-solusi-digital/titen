package client

import (
	"context"
	"io"
	"sync/atomic"
)

var _ io.ReadCloser = (*body)(nil)

// body enforces the size limit and releases the call's contexts when closed.
type body struct {
	rc            io.ReadCloser
	cancelAttempt context.CancelFunc
	cancelTotal   context.CancelFunc
	release       func()      // ends the logical request for Shutdown, once
	n             int64       // bytes read so far
	max           int64       // limit in bytes; < 0 means unlimited
	closed        atomic.Bool // Close may be called more than once
}

// Read implements io.Reader, returning ErrResponseTooLarge once the body passes the limit.
func (b *body) Read(p []byte) (int, error) {
	if b.max < 0 {
		return b.rc.Read(p)
	}
	if b.n > b.max {
		return 0, ErrResponseTooLarge
	}

	// Read at most one byte past the limit: enough to detect an oversized body without buffering it.
	if room := b.max - b.n + 1; int64(len(p)) > room {
		p = p[:room]
	}

	n, err := b.rc.Read(p)
	b.n += int64(n)
	if b.n > b.max {
		return n - int(b.n-b.max), ErrResponseTooLarge
	}

	return n, err
}

// Close closes the response body, releases the attempt and total timers, and ends the logical request (the
// connection is back in the pool before Shutdown sees the request finish).
func (b *body) Close() error {
	err := b.rc.Close()
	b.cancelAttempt()
	b.cancelTotal()

	if b.closed.CompareAndSwap(false, true) {
		b.release()
	}

	return err
}
