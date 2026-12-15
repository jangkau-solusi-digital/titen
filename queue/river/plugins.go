package titenriver

import (
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/riverqueue/rivercontrib/otelriver"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/jangkau-solusi-digital/titen/log"
)

// Config adds Plugins(opts...) to cfg.Plugins and fills in titen's defaults where cfg leaves them zero:
// FetchCooldown (DefaultFetchCooldown), FetchPollInterval (DefaultFetchPollInterval, never below the cooldown)
// and Logger (titen's logger, so River's own lines are JSON like yours). It returns cfg, or a new config when
// cfg is nil. Use it for every client, insert-only ones included, and call it after titen.Setup.
//
//	client, err := river.NewClient(riverpgxv5.New(pool), titenriver.Config(&river.Config{
//		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 50}},
//		Workers: workers,
//	}))
func Config(cfg *river.Config, opts ...Option) *river.Config {
	if cfg == nil {
		cfg = &river.Config{}
	}

	cfg.Plugins = append(cfg.Plugins, Plugins(opts...)...)

	if cfg.FetchCooldown == 0 {
		cfg.FetchCooldown = DefaultFetchCooldown
	}

	if cfg.FetchPollInterval == 0 {
		cfg.FetchPollInterval = max(DefaultFetchPollInterval, cfg.FetchCooldown)
	}

	if cfg.Logger == nil {
		cfg.Logger = log.Slog()
	}

	return cfg
}

// Plugins returns titen's River middleware followed by otelriver for River's own metrics (left out with
// WithoutRiverMetrics), ready for river.Config.Plugins. Plugins rather than Middleware, because otelriver's
// queue-fetch metrics come from a hook, which River installs only for plugins. Call it after titen.Setup:
// otelriver binds the global MeterProvider when it's built.
func Plugins(opts ...Option) []rivertype.Plugin {
	cfg := newConfig(opts)

	plugins := []rivertype.Plugin{&middleware{cfg: cfg}}
	if cfg.riverMetrics {
		plugins = append(plugins, newRiverMetrics())
	}

	return plugins
}

// newRiverMetrics returns otelriver with tracing turned off (titen's insert and job spans already cover what its
// spans would show, so they would only double every trace) and its metric attributes bounded to kind, queue and
// status (see riverMetricAttrs).
func newRiverMetrics() *otelriver.Middleware {
	return otelriver.NewMiddleware(&otelriver.MiddlewareConfig{
		DurationUnit:   "s",
		MeterProvider:  globalBoundedMeterProvider(),
		TracerProvider: noop.NewTracerProvider(),
	})
}
