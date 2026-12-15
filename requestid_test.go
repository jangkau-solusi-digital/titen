// Testify, table-driven. An internal test: it also covers the fallback ID generator.
package titen

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWithRequestID(t *testing.T) {
	t.Parallel()

	type args struct {
		id string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given an ID when stored then RequestID returns it", args: args{id: "0192f1e2-7c3a-7cc1-9a4e-2f6f0b8c1d23"}, want: "0192f1e2-7c3a-7cc1-9a4e-2f6f0b8c1d23"},
		{name: "given an empty ID when stored then RequestID returns empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := WithRequestID(context.Background(), tt.args.id)

			assert.Equal(t, tt.want, RequestID(ctx))
		})
	}

	t.Run("given an empty ID when stored then leaves the context untouched", func(t *testing.T) {
		t.Parallel()

		got := WithRequestID(context.Background(), "")

		assert.Equal(t, context.Background(), got)
	})
}

func TestNewRequestID(t *testing.T) {
	t.Parallel()

	t.Run("given two calls when IDs are generated then each is a distinct UUIDv7", func(t *testing.T) {
		t.Parallel()

		first, second := NewRequestID(), NewRequestID()

		assert.Len(t, first, 36)
		assert.Equal(t, byte('7'), first[14])
		assert.NotEqual(t, first, second)
	})
}

func TestFallbackRequestID(t *testing.T) {
	t.Parallel()

	t.Run("given a thousand calls when IDs are generated then none repeats", func(t *testing.T) {
		t.Parallel()

		seen := map[string]bool{}

		for range 1000 {
			seen[fallbackRequestID()] = true
		}

		assert.Len(t, seen, 1000)
	})
}
