package otelx_test

import (
	"context"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

func TestContextErrorType(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name   string
		args   args
		want   string
		wantOK bool
	}{
		{
			name:   "given a wrapped deadline when classified then reports timeout",
			args:   args{err: fmt.Errorf("query: %w", context.DeadlineExceeded)},
			want:   "timeout",
			wantOK: true,
		},
		{
			name:   "given a network timeout when classified then reports timeout",
			args:   args{err: &net.OpError{Op: "read", Err: timeoutError{}}},
			want:   "timeout",
			wantOK: true,
		},
		{
			name:   "given a canceled context when classified then reports canceled",
			args:   args{err: context.Canceled},
			want:   "canceled",
			wantOK: true,
		},
		{
			name: "given any other error when classified then leaves it to the caller",
			args: args{err: assert.AnError},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := otelx.ContextErrorType(tt.args.err)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return false }
