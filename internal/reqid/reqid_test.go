// Testify, table-driven.
package reqid_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/reqid"
)

func TestValid(t *testing.T) {
	t.Parallel()

	type args struct {
		id string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given one character when Valid called then reports true", args: args{id: "a"}, want: true},
		{name: "given a UUID when Valid called then reports true", args: args{id: "0199c6f2-7f3e-7c1a-9d4b-1a2b3c4d5e6f"}, want: true},
		{name: "given dots, colons and underscores when Valid called then reports true", args: args{id: "trace:1.2_x"}, want: true},
		{name: "given MaxLen characters when Valid called then reports true", args: args{id: strings.Repeat("a", reqid.MaxLen)}, want: true},
		{name: "given an empty ID when Valid called then reports false"},
		{name: "given a space when Valid called then reports false", args: args{id: "has space"}},
		{name: "given a newline when Valid called then reports false", args: args{id: "new\nline"}},
		{name: "given a quote when Valid called then reports false", args: args{id: `quote"`}},
		{name: "given non-ASCII letters when Valid called then reports false", args: args{id: "ünï"}},
		{name: "given more than MaxLen characters when Valid called then reports false", args: args{id: strings.Repeat("a", reqid.MaxLen+1)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, reqid.Valid(tt.args.id))
		})
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()

	gen := func() string { return "gen-1" }
	unsafeGen := func() string { return "bad id\n" }

	type args struct {
		incoming string
		gen      func() string
	}
	tests := []struct {
		name string
		args args
		want assert.ValueAssertionFunc
	}{
		{name: "given a valid incoming ID when Resolve called then keeps it", args: args{incoming: "in-1", gen: gen}, want: equalTo("in-1")},
		{name: "given an invalid incoming ID when Resolve called then uses the generator", args: args{incoming: "bad id", gen: gen}, want: equalTo("gen-1")},
		{name: "given a generator returning an unsafe ID when Resolve called then falls back to a UUIDv7", args: args{gen: unsafeGen}, want: uuidV7},
		{name: "given no generator when Resolve called then returns a UUIDv7", want: uuidV7},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := reqid.Resolve(tt.args.incoming, tt.args.gen)

			tt.want(t, got)
		})
	}
}

func equalTo(want string) assert.ValueAssertionFunc {
	return func(t assert.TestingT, got any, _ ...any) bool { return assert.Equal(t, want, got) }
}

func uuidV7(t assert.TestingT, got any, _ ...any) bool {
	id, _ := got.(string)

	return assert.Len(t, id, 36) && assert.Equal(t, byte('7'), id[14])
}
