package titenredis

import (
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// ScopeName is the instrumentation scope of titenredis' own metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/db/redis"

// Bounds that keep metric attributes from growing without limit.
const (
	otherValue    = otelx.OtherValue // replaces an invalid command name, or any new one past maxCommands
	pipelineOp    = "PIPELINE"       // db.operation.name of a pipeline or transaction
	maxCommands   = 256              // distinct command names per client on operation metrics
	maxCommandLen = 32
)

// Defaults applied by NewClient and NewLimiter.
const (
	// DefaultURL is used when neither WithURL nor REDIS_URL is set, so local development needs no setup.
	DefaultURL = "redis://127.0.0.1:6379/0"
	// DefaultDialTimeout makes an unreachable server fail fast, at startup and on reconnect.
	DefaultDialTimeout = 5 * time.Second
	// DefaultReadTimeout keeps a stuck server from holding a request much longer than a slow command takes.
	DefaultReadTimeout = 3 * time.Second
	// DefaultWriteTimeout is the write side of DefaultReadTimeout.
	DefaultWriteTimeout = 3 * time.Second
	// DefaultMaxRetries retries a dropped connection or a failover without hammering a dead server. It is set
	// explicitly because go-redis reads 0 as 3.
	DefaultMaxRetries = 2
	// DefaultShutdownTimeout bounds Shutdown, so a blocked command can't hang the process.
	DefaultShutdownTimeout = 5 * time.Second
	// DefaultKeyPrefix keeps the limiter's keys from colliding with your own data.
	DefaultKeyPrefix = "titen:rl:"
)

// Option configures NewClient.
type Option func(*config)

// LimiterOption configures NewLimiter.
type LimiterOption func(*limiterConfig)

// config collects NewClient's settings. Pointers distinguish "not set" from an explicit zero.
type config struct {
	customize       func(*redis.Options)
	maxRetries      *int
	url             string
	name            string // db.client.connection.pool.name; "" means the server address
	poolSize        int
	dialTimeout     time.Duration
	readTimeout     time.Duration
	writeTimeout    time.Duration
	shutdownTimeout time.Duration
	statement       bool
}

// limiterConfig collects NewLimiter's settings.
type limiterConfig struct {
	prefix string
}
