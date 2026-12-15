// Testify, table-driven. Tests that read the environment use t.Setenv, which the testing package refuses in
// parallel tests, so only TestDefault runs in parallel.
package envx_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/envx"
)

func TestAddr(t *testing.T) {
	type args struct {
		env string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a bare port when Addr called then returns it as :port", args: args{env: " 8081 "}, want: ":8081"},
		{name: "given a full address when Addr called then returns it unchanged", args: args{env: "0.0.0.0:7000"}, want: "0.0.0.0:7000"},
		{name: "given an empty variable when Addr called then returns empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TITEN_TEST_ADDR", tt.args.env)

			got := envx.Addr("TITEN_TEST_ADDR")

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFillDuration(t *testing.T) {
	type args struct {
		current time.Duration
		env     string
	}
	tests := []struct {
		name string
		args args
		want time.Duration
	}{
		{name: "given an unset value when the variable holds a duration then fills it", args: args{env: "7s"}, want: 7 * time.Second},
		{name: "given a value set by an option when the variable holds a duration then keeps the option", args: args{current: time.Second, env: "7s"}, want: time.Second},
		{name: "given an unset value when the variable is negative then leaves it unset", args: args{env: "-1s"}},
		{name: "given an unset value when the variable is garbage then leaves it unset", args: args{env: "soon"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TITEN_TEST_DUR", tt.args.env)
			got := tt.args.current

			envx.FillDuration(&got, "TITEN_TEST_DUR")

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFillInt(t *testing.T) {
	type args struct {
		current int
		env     string
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{name: "given an unset value when the variable holds a number then fills it", args: args{env: "3"}, want: 3},
		{name: "given a value set by an option when the variable holds a number then keeps the option", args: args{current: 9, env: "3"}, want: 9},
		{name: "given an unset value when the variable is garbage then leaves it unset", args: args{env: "many"}},
		{name: "given an unset value when the variable is zero then leaves it unset", args: args{env: "0"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TITEN_TEST_INT", tt.args.env)
			got := tt.args.current

			envx.FillInt(&got, "TITEN_TEST_INT")

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStr(t *testing.T) {
	t.Setenv("TITEN_TEST_STR", "  value  ")

	got := envx.Str("TITEN_TEST_STR")

	assert.Equal(t, "value", got)
}

func TestDefault(t *testing.T) {
	t.Parallel()

	type args struct {
		current time.Duration
		def     time.Duration
	}
	tests := []struct {
		name string
		args args
		want time.Duration
	}{
		{name: "given an unset value when Default called then sets the default", args: args{def: time.Minute}, want: time.Minute},
		{name: "given a negative value when Default called then sets the default", args: args{current: -time.Second, def: time.Minute}, want: time.Minute},
		{name: "given a set value when Default called then keeps it", args: args{current: time.Second, def: time.Minute}, want: time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.args.current

			envx.Default(&got, tt.args.def)

			assert.Equal(t, tt.want, got)
		})
	}
}
