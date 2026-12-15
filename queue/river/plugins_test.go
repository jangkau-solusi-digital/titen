package titenriver_test

import (
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/riverqueue/rivercontrib/otelriver"
	"github.com/stretchr/testify/assert"

	titenriver "github.com/jangkau-solusi-digital/titen/queue/river"
)

func TestConfig(t *testing.T) {
	t.Parallel()

	existing := &otelriver.Middleware{}

	type args struct {
		cfg *river.Config
	}
	tests := []struct {
		name             string
		args             args
		wantCooldown     time.Duration
		wantPollInterval time.Duration
		wantPlugins      int
		wantFirstPlugin  rivertype.Plugin
	}{
		{
			name:             "given no config when building one then the fast fetch defaults and both plugins are set",
			wantCooldown:     5 * time.Millisecond,
			wantPollInterval: 100 * time.Millisecond,
			wantPlugins:      2,
		},
		{
			name:             "given a slow cooldown and a plugin when building the config then they are kept and polling never undercuts the cooldown",
			args:             args{cfg: &river.Config{FetchCooldown: 300 * time.Millisecond, Plugins: []rivertype.Plugin{existing}}},
			wantCooldown:     300 * time.Millisecond,
			wantPollInterval: 300 * time.Millisecond,
			wantPlugins:      3,
			wantFirstPlugin:  existing,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := titenriver.Config(tt.args.cfg)

			assert.Equal(t, tt.wantCooldown, cfg.FetchCooldown)
			assert.Equal(t, tt.wantPollInterval, cfg.FetchPollInterval)
			assert.NotNil(t, cfg.Logger)
			if assert.Len(t, cfg.Plugins, tt.wantPlugins) {
				assert.IsType(t, &otelriver.Middleware{}, cfg.Plugins[len(cfg.Plugins)-1])
				if tt.wantFirstPlugin != nil {
					assert.Same(t, tt.wantFirstPlugin, cfg.Plugins[0])
				}
			}
		})
	}
}

func TestPlugins(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []titenriver.Option
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{
			name: "given no options when building plugins then titen's middleware and otelriver are returned",
			want: 2,
		},
		{
			name: "given WithoutRiverMetrics when building plugins then only titen's middleware is returned",
			args: args{opts: []titenriver.Option{titenriver.WithoutRiverMetrics()}},
			want: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Len(t, titenriver.Plugins(tt.args.opts...), tt.want)
		})
	}
}
