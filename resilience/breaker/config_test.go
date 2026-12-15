package breaker

import (
	"fmt"
	"testing"
	"time"

	"github.com/sony/gobreaker/v2"
	"github.com/stretchr/testify/assert"
)

func TestConfig_WithDefaults(t *testing.T) {
	t.Parallel()

	type args struct {
		cfg Config
	}
	tests := []struct {
		name string
		args args
		want Config
	}{
		{
			name: "given an empty config when defaults applied then fills every field",
			want: Config{FailureRatio: 0.5, MinRequests: 20, Window: 10 * time.Second, OpenTimeout: 30 * time.Second, HalfOpenRequests: 3},
		},
		{
			name: "given a set field when defaults applied then keeps it",
			args: args{cfg: Config{MinRequests: 5}},
			want: Config{FailureRatio: 0.5, MinRequests: 5, Window: 10 * time.Second, OpenTimeout: 30 * time.Second, HalfOpenRequests: 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.cfg.WithDefaults())
		})
	}
}

func TestConfig_settings(t *testing.T) {
	t.Parallel()

	type args struct {
		cfg Config
	}
	tests := []struct {
		name             string
		args             args
		wantMaxRequests  uint32
		wantInterval     time.Duration
		wantBucketPeriod time.Duration
		wantTimeout      time.Duration
	}{
		{
			name:             "given the defaults when settings built then uses a rolling window of 1s buckets",
			args:             args{cfg: Config{}.WithDefaults()},
			wantMaxRequests:  3,
			wantInterval:     10 * time.Second,
			wantBucketPeriod: time.Second,
			wantTimeout:      30 * time.Second,
		},
		{
			name:             "given a window shorter than a second when settings built then buckets never exceed the window",
			args:             args{cfg: Config{Window: 500 * time.Millisecond}.WithDefaults()},
			wantMaxRequests:  3,
			wantInterval:     500 * time.Millisecond,
			wantBucketPeriod: 500 * time.Millisecond,
			wantTimeout:      30 * time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.args.cfg.settings("example.com", nil)

			assert.Equal(t, "example.com", got.Name)
			assert.Equal(t, tt.wantMaxRequests, got.MaxRequests)
			assert.Equal(t, tt.wantInterval, got.Interval)
			assert.Equal(t, tt.wantBucketPeriod, got.BucketPeriod)
			assert.Equal(t, tt.wantTimeout, got.Timeout)
		})
	}
}

func TestConfig_settings_ReadyToTrip(t *testing.T) {
	t.Parallel()

	type args struct {
		requests uint32
		failures uint32
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given fewer than 20 requests when all fail then does not trip", args: args{requests: 19, failures: 19}},
		{name: "given 20 requests when exactly half fail then trips", args: args{requests: 20, failures: 10}, want: true},
		{name: "given 20 requests when under half fail then does not trip", args: args{requests: 20, failures: 9}},
		{name: "given 40 requests when half fail then trips", args: args{requests: 40, failures: 20}, want: true},
		{name: "given 40 requests when under half fail then does not trip", args: args{requests: 40, failures: 19}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := Config{}.WithDefaults().settings("x", nil)

			got := s.ReadyToTrip(gobreaker.Counts{Requests: tt.args.requests, TotalFailures: tt.args.failures})

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConfig_settings_IsExcluded(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given ErrExcluded when checked then reports true", args: args{err: ErrExcluded}, want: true},
		{name: "given a wrapped ErrExcluded when checked then reports true", args: args{err: fmt.Errorf("caller gave up: %w", ErrExcluded)}, want: true},
		{name: "given another error when checked then reports false", args: args{err: assert.AnError}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := Config{}.WithDefaults().settings("x", nil)

			assert.Equal(t, tt.want, s.IsExcluded(tt.args.err))
		})
	}
}

func TestConfig_settings_OnStateChange(t *testing.T) {
	t.Parallel()

	t.Run("given no callback when the state changes then does nothing", func(t *testing.T) {
		t.Parallel()

		s := Config{}.WithDefaults().settings("x", nil)

		assert.NotPanics(t, func() { s.OnStateChange("x", gobreaker.StateClosed, gobreaker.StateOpen) })
	})

	t.Run("given a callback when the state changes then reports titen states", func(t *testing.T) {
		t.Parallel()

		var got []State
		s := Config{}.WithDefaults().settings("x", func(from, to State) { got = append(got, from, to) })

		s.OnStateChange("x", gobreaker.StateHalfOpen, gobreaker.StateOpen)

		assert.Equal(t, []State{HalfOpen, Open}, got)
	})
}

func TestState_String(t *testing.T) {
	t.Parallel()

	type args struct {
		state State
	}
	tests := []struct {
		name      string
		args      args
		want      string
		wantValue int64
		wantFrom  gobreaker.State
	}{
		{name: "given Closed when named then matches gobreaker and is 0", args: args{state: Closed}, want: "closed", wantFrom: gobreaker.StateClosed},
		{name: "given HalfOpen when named then matches gobreaker and is 1", args: args{state: HalfOpen}, want: "half-open", wantValue: 1, wantFrom: gobreaker.StateHalfOpen},
		{name: "given Open when named then matches gobreaker and is 2", args: args{state: Open}, want: "open", wantValue: 2, wantFrom: gobreaker.StateOpen},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.state.String())
			assert.Equal(t, tt.wantFrom.String(), tt.args.state.String())
			assert.Equal(t, tt.wantValue, int64(tt.args.state))
			assert.Equal(t, tt.args.state, stateOf(tt.wantFrom))
		})
	}
}
