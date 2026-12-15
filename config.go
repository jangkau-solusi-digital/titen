package titen

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/jangkau-solusi-digital/titen/internal/tailsample"
)

// Defaults applied by Setup when neither an option nor the environment sets a value.
const (
	defaultEnvironment      = "production"
	defaultShutdownTimeout  = 5 * time.Second
	defaultRatio            = 0.1
	defaultSlowThreshold    = time.Second
	defaultMaxSpansPerTrace = 1000
	defaultMaxTraces        = 10000
	defaultDecisionTTL      = 10 * time.Second
)

// newConfig applies opts, then fills every unset value from the environment or the defaults.
func newConfig(opts []Option) config {
	c := config{}
	for _, o := range opts {
		o(&c)
	}

	c.resolveIdentity()
	c.resolveLogging()

	if c.shutdown <= 0 {
		c.shutdown = envDuration("TITEN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout)
	}

	c.sampling = c.sampling.withDefaults()

	return c
}

// resolveIdentity fills the environment and service name.
func (c *config) resolveIdentity() {
	if c.environment == "" {
		c.environment = envOr("TITEN_ENV", defaultEnvironment)
	}

	if c.serviceName == "" {
		c.serviceName = os.Getenv("OTEL_SERVICE_NAME")
	}

	if c.serviceName == "" && len(os.Args) > 0 {
		c.serviceName = baseName(os.Args[0])
	}
}

// resolveLogging fills the log level, the stack switch and the format (pretty in dev mode, JSON elsewhere).
func (c *config) resolveLogging() {
	if c.logLevel == nil {
		lvl := parseLevel(envOr("TITEN_LOG_LEVEL", os.Getenv("LOG_LEVEL")))
		c.logLevel = &lvl
	}

	if c.logStack == nil {
		on := envBool("TITEN_LOG_STACK", true)
		c.logStack = &on
	}

	if c.logFormat == "" {
		c.logFormat = logFormat(os.Getenv("TITEN_LOG_FORMAT"), c.environment)
	}
}

// withDefaults fills unset sampling fields from the environment or the defaults.
func (s SamplingConfig) withDefaults() SamplingConfig {
	s.Mode = samplingMode(s.Mode)

	if s.Ratio <= 0 {
		s.Ratio = envRatio("TITEN_SAMPLING_RATIO", defaultRatio)
	}

	s.Ratio = min(s.Ratio, 1)

	if s.SlowThreshold <= 0 {
		s.SlowThreshold = envDuration("TITEN_SLOW_THRESHOLD", defaultSlowThreshold)
	}

	if s.MaxSpansPerTrace <= 0 {
		s.MaxSpansPerTrace = defaultMaxSpansPerTrace
	}

	if s.MaxTraces <= 0 {
		s.MaxTraces = defaultMaxTraces
	}

	if s.DecisionTTL <= 0 {
		s.DecisionTTL = defaultDecisionTTL
	}

	return s
}

// tailConfig converts the resolved sampling settings for the tail sampler.
func (s SamplingConfig) tailConfig() tailsample.Config {
	return tailsample.Config{
		Ratio:            s.Ratio,
		SlowThreshold:    s.SlowThreshold,
		MaxSpansPerTrace: s.MaxSpansPerTrace,
		MaxTraces:        s.MaxTraces,
		DecisionTTL:      s.DecisionTTL,
	}
}

// logFormat parses v (json or pretty, any case), falling back to pretty in dev mode and JSON elsewhere.
func logFormat(v, env string) LogFormat {
	switch f := LogFormat(strings.ToLower(strings.TrimSpace(v))); f {
	case LogJSON, LogPretty:
		return f
	}

	if IsDev(env) {
		return LogPretty
	}

	return LogJSON
}

// IsDev reports whether env names a local/dev environment.
func IsDev(env string) bool {
	switch strings.ToLower(env) {
	case "local", "dev", "development":
		return true
	}

	return false
}

// samplingMode returns m, else TITEN_SAMPLING, falling back to tail sampling for unknown values.
func samplingMode(m SamplingMode) SamplingMode {
	if m == "" {
		m = SamplingMode(strings.ToLower(envOr("TITEN_SAMPLING", string(SamplingTail))))
	}

	switch m {
	case SamplingTail, SamplingRatio, SamplingCollector:
		return m
	default:
		return SamplingTail
	}
}

// parseLevel parses a level name, falling back to info for empty or unknown names.
func parseLevel(s string) zerolog.Level {
	lvl, err := zerolog.ParseLevel(strings.ToLower(s))
	if err != nil || lvl == zerolog.NoLevel {
		return zerolog.InfoLevel
	}

	return lvl
}

// envOr returns the trimmed value of key, or def when it is empty.
func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}

	return def
}

// envBool parses key as a boolean, or returns def when it is unset or invalid.
func envBool(key string, def bool) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(key)))
	if err != nil {
		return def
	}

	return v
}

// envDuration parses key as a positive duration, or returns def.
func envDuration(key string, def time.Duration) time.Duration {
	d, err := time.ParseDuration(os.Getenv(key))
	if err != nil || d <= 0 {
		return def
	}

	return d
}

// envRatio parses key as a ratio in [0, 1], or returns def.
func envRatio(key string, def float64) float64 {
	v, err := strconv.ParseFloat(os.Getenv(key), 64)
	if err != nil || v < 0 || v > 1 {
		return def
	}

	return v
}

// baseName returns the last element of a slash- or backslash-separated path.
func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}

	return p
}
