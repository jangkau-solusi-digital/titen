package cron

import (
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/queue/cron/internal/mocks/gocronmock"
)

func TestNewConfig(t *testing.T) {
	t.Parallel()

	jakarta := time.FixedZone("WIB", 7*60*60)

	type args struct {
		opts func(t *testing.T) []Option
	}
	type view struct {
		location         *time.Location
		shutdownTimeout  time.Duration
		hasLocker        bool
		hasElector       bool
		schedulerOptions int
	}
	tests := []struct {
		name string
		args args
		want view
	}{
		{
			name: "given no options when building the config then it runs in UTC with a 5s shutdown and no lock",
			args: args{opts: func(*testing.T) []Option { return nil }},
			want: view{location: time.UTC, shutdownTimeout: 5 * time.Second, schedulerOptions: 4},
		},
		{
			name: "given every option when building the config then each is applied after titen's own",
			args: args{opts: func(t *testing.T) []Option {
				t.Helper()

				return []Option{
					WithLocation(jakarta),
					WithShutdownTimeout(time.Second),
					WithLocker(gocronmock.NewLocker(t)),
					WithElector(gocronmock.NewElector(t)),
					WithSchedulerOptions(gocron.WithLogger(gocron.NewLogger(gocron.LogLevelError))),
				}
			}},
			want: view{location: jakarta, shutdownTimeout: time.Second, hasLocker: true, hasElector: true, schedulerOptions: 7},
		},
		{
			name: "given a negative shutdown timeout when building the config then the default stays",
			args: args{opts: func(*testing.T) []Option { return []Option{WithShutdownTimeout(-1)} }},
			want: view{location: time.UTC, shutdownTimeout: DefaultShutdownTimeout, schedulerOptions: 4},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := newConfig(tt.args.opts(t))

			assert.Equal(t, tt.want, view{
				location:         cfg.location,
				shutdownTimeout:  cfg.shutdownTimeout,
				hasLocker:        cfg.locker != nil,
				hasElector:       cfg.elector != nil,
				schedulerOptions: len(cfg.schedulerOptions()),
			})
		})
	}
}
