// Testify, table-driven and sub-tests. Like log_test.go these tests install a capturing base logger, so they are
// not parallel; TestWithStack touches no global and is.
package log_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/log"
)

type (
	pkgFrame      uintptr
	pkgStackTrace []pkgFrame
)

type pkgError struct{ pcs []uintptr }

type pcsError struct{ pcs []uintptr }

func (pkgError) Error() string { return "pkg error" }

func (e pkgError) StackTrace() pkgStackTrace {
	out := make(pkgStackTrace, len(e.pcs))
	for i, pc := range e.pcs {
		out[i] = pkgFrame(pc)
	}

	return out
}

func (pcsError) Error() string { return "pcs error" }

func (e pcsError) Stack() []uintptr { return e.pcs }

func TestError(t *testing.T) {
	t.Run("given an error field when Error writes then adds a stack starting at the caller", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)

		log.Error(context.Background(), "failed", log.Err(assert.AnError))

		stack := stackOf(t, buf)
		first, _, _ := strings.Cut(stack, "\n")
		assert.True(t, strings.HasPrefix(first, "log_test.TestError.func1 "), stack)
		assert.Contains(t, first, "log/stack_test.go:")
		assert.NotContains(t, stack, "zerolog")
		assert.NotContains(t, stack, "runtime.")
	})

	t.Run("given an error created with WithStack when logged later then the stack points where it was created", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		err := fmt.Errorf("checkout: %w", failingRepository())

		log.Error(context.Background(), "failed", log.Err(err))

		first, _, _ := strings.Cut(stackOf(t, buf), "\n")
		assert.True(t, strings.HasPrefix(first, "log_test.failingRepository "), first)
	})

	t.Run("given a deep call stack when Error writes then keeps at most 32 frames", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)

		recurse(100, func() { log.Error(context.Background(), "failed", log.Err(assert.AnError)) })

		assert.Len(t, strings.Split(stackOf(t, buf), "\n"), 32)
	})

	t.Run("given stacks turned off when Error writes then omits the stack", func(t *testing.T) {
		t.Cleanup(log.Replace(log.Base()))
		t.Cleanup(func() { log.Setup(log.Config{Writer: io.Discard}) })
		buf := &syncBuf{}
		log.Setup(log.Config{Writer: buf, Stack: new(false)})

		log.Error(context.Background(), "failed", log.Err(assert.AnError))

		assert.NotContains(t, lastLine(t, buf), "stack")
	})
}

func TestError_ForeignStacks(t *testing.T) {
	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
	}{
		{name: "given a pkg/errors-style StackTrace when logged then uses its frames", args: args{err: pkgError{pcs: capturePCs()}}},
		{name: "given a Stack() []uintptr error when logged then uses its frames", args: args{err: pcsError{pcs: capturePCs()}}},
		{name: "given a joined error when one part has a stack then uses its frames", args: args{err: errors.Join(assert.AnError, pcsError{pcs: capturePCs()})}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := setupLogTest(t, zerolog.InfoLevel)

			log.Error(context.Background(), "failed", log.Err(tt.args.err))

			first, _, _ := strings.Cut(stackOf(t, buf), "\n")
			assert.True(t, strings.HasPrefix(first, "log_test.capturePCs "), first)
		})
	}
}

func TestLevel_Stack(t *testing.T) {
	type args struct {
		write func(ctx context.Context)
	}
	tests := []struct {
		name      string
		args      args
		wantStack bool
	}{
		{
			name: "given an error field when written at warn then omits the stack",
			args: args{write: func(ctx context.Context) { log.Warn(ctx, "warn", log.Err(assert.AnError)) }},
		},
		{
			name: "given no error field when written at error then omits the stack",
			args: args{write: func(ctx context.Context) { log.Error(ctx, "no error attached") }},
		},
		{
			name: "given a named error field when written at error then omits the stack",
			args: args{write: func(ctx context.Context) { log.Error(ctx, "named", log.NamedErr("cause", assert.AnError)) }},
		},
		{
			name:      "given an error field when written with Level at error then adds the stack",
			args:      args{write: func(ctx context.Context) { log.Level(ctx, log.ErrorLevel, "level", log.Err(assert.AnError)) }},
			wantStack: true,
		},
		{
			name: "given an error field when written with Level at info then omits the stack",
			args: args{write: func(ctx context.Context) { log.Level(ctx, log.InfoLevel, "level", log.Err(assert.AnError)) }},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := setupLogTest(t, zerolog.DebugLevel)

			tt.args.write(context.Background())

			_, got := lastLine(t, buf)["stack"]
			assert.Equal(t, tt.wantStack, got)
		})
	}
}

func TestWithStack(t *testing.T) {
	t.Parallel()

	stacked := failingRepository()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want error
	}{
		{name: "given nil when WithStack called then returns nil"},
		{name: "given an error with a stack when WithStack called then returns it as is", args: args{err: stacked}, want: stacked},
		{name: "given a stack deeper in the chain when WithStack called then returns the error as is", args: args{err: fmt.Errorf("outer: %w", stacked)}, want: fmt.Errorf("outer: %w", stacked)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, log.WithStack(tt.args.err))
		})
	}

	t.Run("given a plain error when WithStack wraps it then errors.Is and Error() see through", func(t *testing.T) {
		t.Parallel()

		got := fmt.Errorf("checkout: %w", failingRepository())

		var pathErr *fs.PathError
		assert.ErrorIs(t, got, fs.ErrNotExist)
		assert.NotErrorAs(t, got, &pathErr)
		assert.Equal(t, "checkout: load order: file does not exist", got.Error())
		assert.Equal(t, fs.ErrNotExist, errors.Unwrap(errors.Unwrap(stacked)))
	})
}

func TestAppendBag(t *testing.T) {
	t.Run("given a plain error in the bag when the summary is written then omits the stack", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		ctx := log.NewBag(context.Background())
		log.Add(ctx, log.Err(assert.AnError))

		log.AppendBag(ctx, log.Summary(ctx, zerolog.ErrorLevel)).Msg("request")

		assert.NotContains(t, lastLine(t, buf), "stack")
	})

	t.Run("given an error with an origin stack in the bag when the summary is written then shows where it was created", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		ctx := log.NewBag(context.Background())
		log.Add(ctx, log.Err(failingRepository()))

		log.AppendBag(ctx, log.Summary(ctx, zerolog.ErrorLevel)).Msg("request")

		assert.Contains(t, lastLine(t, buf)["stack"], "failingRepository")
	})
}

func BenchmarkErrorLine(b *testing.B) {
	b.Cleanup(log.Replace(log.New(log.Config{Writer: io.Discard})))

	ctx := context.Background()
	plain := errors.New("boom")
	stacked := failingRepository()

	cases := []struct {
		err  error
		name string
		lvl  zerolog.Level
	}{
		{name: "info_no_stack", lvl: log.InfoLevel, err: plain},
		{name: "error_call_site", lvl: log.ErrorLevel, err: plain},
		{name: "error_origin", lvl: log.ErrorLevel, err: stacked},
	}

	for _, bc := range cases {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()

			for b.Loop() {
				log.Level(ctx, bc.lvl, "failed", log.Err(bc.err))
			}
		})
	}
}

//go:noinline
func failingRepository() error {
	return log.WithStack(fmt.Errorf("load order: %w", fs.ErrNotExist))
}

//go:noinline
func capturePCs() []uintptr {
	pcs := make([]uintptr, 32)

	return pcs[:runtime.Callers(1, pcs)]
}

func recurse(n int, fn func()) {
	if n == 0 {
		fn()
		return
	}

	recurse(n-1, fn)
}

func stackOf(t *testing.T, buf *syncBuf) string {
	t.Helper()

	s, _ := lastLine(t, buf)["stack"].(string)

	return s
}
