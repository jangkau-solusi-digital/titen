// Testify, table-driven and sub-tests.
package guard_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/guard"
)

var errLimited = errors.New("limited")

func TestLogThrottle_Allow(t *testing.T) {
	t.Parallel()

	now := time.Unix(100, 0)

	t.Run("given nothing logged yet when Allow called then allows", func(t *testing.T) {
		t.Parallel()

		var l guard.LogThrottle

		assert.True(t, l.Allow(now))
	})

	t.Run("given a line logged half a second ago when Allow called then refuses", func(t *testing.T) {
		t.Parallel()

		var l guard.LogThrottle
		l.Allow(now)

		assert.False(t, l.Allow(now.Add(500*time.Millisecond)))
	})

	t.Run("given a line logged a second ago when Allow called then allows", func(t *testing.T) {
		t.Parallel()

		var l guard.LogThrottle
		l.Allow(now)

		assert.True(t, l.Allow(now.Add(time.Second)))
	})
}

func TestLifecycle_Close(t *testing.T) {
	t.Parallel()

	t.Run("given a call in flight when closed then refuses new calls and drains after the release", func(t *testing.T) {
		t.Parallel()

		var l guard.Lifecycle
		l.Acquire()

		drained := l.Close()

		assert.False(t, l.Acquire())
		assert.Equal(t, 1, l.InFlight())
		assert.False(t, isClosed(drained))
		l.Release()
		assert.True(t, isClosed(drained))
	})

	t.Run("given an idle lifecycle when closed twice then returns the same drained channel", func(t *testing.T) {
		t.Parallel()

		var l guard.Lifecycle

		first := l.Close()
		second := l.Close()

		assert.Equal(t, first, second)
		assert.True(t, isClosed(first))
	})

	t.Run("given an open lifecycle when a call is acquired then counts it in flight", func(t *testing.T) {
		t.Parallel()

		var l guard.Lifecycle

		got := l.Acquire()

		assert.True(t, got)
		assert.Equal(t, 1, l.InFlight())
	})
}

func TestWaitForSlot(t *testing.T) {
	t.Parallel()

	failOpen := func(error) error { return nil }
	failClosed := func(err error) error { return err }

	type args struct {
		allow     func() guard.AllowFunc
		onErr     func(error) error
		timeout   time.Duration
		cancelled bool
	}
	tests := []struct {
		name     string
		args     args
		wantErr  assert.ErrorAssertionFunc
		maxDelay time.Duration
	}{
		{
			name:     "given a limiter that allows on the third ask when waiting then returns nil",
			args:     args{allow: allowAfter(2), onErr: failOpen},
			wantErr:  assert.NoError,
			maxDelay: time.Second,
		},
		{
			name:     "given the next slot past the deadline when waiting then gives up at once",
			args:     args{allow: never(time.Second), onErr: failOpen, timeout: 50 * time.Millisecond},
			wantErr:  wantErrIs(errLimited),
			maxDelay: 40 * time.Millisecond,
		},
		{
			name:     "given a failing limiter when onErr fails open then returns nil",
			args:     args{allow: failing(), onErr: failOpen},
			wantErr:  assert.NoError,
			maxDelay: time.Second,
		},
		{
			name:     "given a failing limiter when onErr fails closed then returns the limiter error",
			args:     args{allow: failing(), onErr: failClosed},
			wantErr:  wantErrIs(assert.AnError),
			maxDelay: time.Second,
		},
		{
			name:     "given a cancelled caller when the limiter fails then never fails open",
			args:     args{allow: failing(), onErr: failOpen, cancelled: true},
			wantErr:  wantErrIs(context.Canceled),
			maxDelay: time.Second,
		},
		{
			name:     "given a caller cancelled while waiting when no slot comes then returns limited",
			args:     args{allow: never(time.Hour), onErr: failOpen, cancelled: true},
			wantErr:  wantErrIs(errLimited),
			maxDelay: time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := callerContext(t, tt.args.timeout, tt.args.cancelled)
			start := time.Now()

			err := guard.WaitForSlot(ctx, tt.args.allow(), errLimited, tt.args.onErr)

			tt.wantErr(t, err)
			assert.Less(t, time.Since(start), tt.maxDelay)
		})
	}
}

func TestWaited(t *testing.T) {
	t.Parallel()

	type args struct {
		d   time.Duration
		err error
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given no wait and no error when Waited called then reports false"},
		{name: "given a real wait when Waited called then reports true", args: args{d: 10 * time.Millisecond}, want: true},
		{name: "given an error when Waited called then reports true", args: args{err: errLimited}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, guard.Waited(tt.args.d, tt.args.err))
		})
	}
}

func allowAfter(refusals int) func() guard.AllowFunc {
	return func() guard.AllowFunc {
		calls := 0

		return func(context.Context) (bool, time.Duration, error) {
			calls++
			return calls > refusals, 0, nil
		}
	}
}

func never(retryAfter time.Duration) func() guard.AllowFunc {
	return func() guard.AllowFunc {
		return func(context.Context) (bool, time.Duration, error) { return false, retryAfter, nil }
	}
}

func failing() func() guard.AllowFunc {
	return func() guard.AllowFunc {
		return func(context.Context) (bool, time.Duration, error) { return false, 0, assert.AnError }
	}
}

func callerContext(t *testing.T, timeout time.Duration, cancelled bool) context.Context {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		t.Cleanup(cancel)
	}

	if cancelled {
		cancel()
	}

	return ctx
}

func wantErrIs(target error) assert.ErrorAssertionFunc {
	return func(t assert.TestingT, err error, _ ...any) bool { return assert.ErrorIs(t, err, target) }
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
