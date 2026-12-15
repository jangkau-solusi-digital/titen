package retry_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

func TestSleep(t *testing.T) {
	t.Parallel()

	type args struct {
		d         time.Duration
		cancelled bool
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given a short wait when sleeping then reports true", args: args{d: time.Millisecond}, want: true},
		{name: "given no wait when sleeping then reports true", want: true},
		{name: "given a cancelled context when sleeping long then reports false at once", args: args{d: time.Hour, cancelled: true}},
		{name: "given a cancelled context when not waiting then reports false", args: args{cancelled: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			if tt.args.cancelled {
				cancel()
			}

			assert.Equal(t, tt.want, retry.Sleep(ctx, tt.args.d))
		})
	}
}

func TestPastDeadline(t *testing.T) {
	t.Parallel()

	type args struct {
		timeout time.Duration
		d       time.Duration
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given a 1s deadline when waiting a minute then reports true", args: args{timeout: time.Second, d: time.Minute}, want: true},
		{name: "given a 1s deadline when waiting a millisecond then reports false", args: args{timeout: time.Second, d: time.Millisecond}},
		{name: "given no deadline when waiting an hour then reports false", args: args{d: time.Hour}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			if tt.args.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.args.timeout)
				t.Cleanup(cancel)
			}

			assert.Equal(t, tt.want, retry.PastDeadline(ctx, tt.args.d))
		})
	}
}
