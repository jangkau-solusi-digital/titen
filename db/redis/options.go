package titenredis

import (
	"os"
	"time"

	"github.com/redis/go-redis/v9"
)

// WithKeyPrefix sets the prefix of the limiter's Redis keys (default "titen:rl:").
func WithKeyPrefix(prefix string) LimiterOption {
	return func(c *limiterConfig) { c.prefix = prefix }
}

// WithMaxRetries sets how many times a failed command is retried (default 2; 0 means no retries, unlike go-redis
// where 0 means 3).
func WithMaxRetries(n int) Option {
	return func(c *config) { c.maxRetries = &n }
}

// WithName names the client on metrics (db.client.connection.pool.name, also redisotel's pool.name), e.g. "cache"
// or "sessions", so dashboards show "[cache] GET" instead of an address. Default: the server address.
func WithName(name string) Option {
	return func(c *config) { c.name = name }
}

// WithOptions lets you change the *redis.Options after titen applied its defaults, right before the client is
// built. Use it for TLS, a username, or anything else titen has no option for.
func WithOptions(fn func(*redis.Options)) Option {
	return func(c *config) { c.customize = fn }
}

// WithPoolSize sets the connection pool size (default: go-redis' 10 per GOMAXPROCS).
func WithPoolSize(n int) Option {
	return func(c *config) { c.poolSize = n }
}

// WithShutdownTimeout bounds Shutdown (default 5s). A sooner ctx deadline wins.
func WithShutdownTimeout(d time.Duration) Option {
	return func(c *config) { c.shutdownTimeout = d }
}

// WithStatement records full commands, arguments included, on spans. Off by default: arguments are often values
// you don't want in traces (OTPs, tokens, personal data).
func WithStatement() Option {
	return func(c *config) { c.statement = true }
}

// WithTimeouts sets the dial, read and write timeouts (defaults 5s, 3s, 3s). Zero keeps a default.
func WithTimeouts(dial, read, write time.Duration) Option {
	return func(c *config) {
		c.dialTimeout, c.readTimeout, c.writeTimeout = dial, read, write
	}
}

// WithURL sets the server address as a redis:// or rediss:// URL (default: REDIS_URL, else
// redis://127.0.0.1:6379/0).
func WithURL(url string) Option {
	return func(c *config) { c.url = url }
}

// newConfig applies opts on top of the defaults.
func newConfig(opts []Option) config {
	c := config{}
	for _, o := range opts {
		o(&c)
	}

	if c.url == "" {
		c.url = os.Getenv("REDIS_URL")
	}

	if c.url == "" {
		c.url = DefaultURL
	}

	c.dialTimeout = orDefault(c.dialTimeout, DefaultDialTimeout)
	c.readTimeout = orDefault(c.readTimeout, DefaultReadTimeout)
	c.writeTimeout = orDefault(c.writeTimeout, DefaultWriteTimeout)
	c.shutdownTimeout = orDefault(c.shutdownTimeout, DefaultShutdownTimeout)

	if c.maxRetries == nil {
		n := DefaultMaxRetries
		c.maxRetries = &n
	}

	return c
}

// orDefault returns d, or def when d is not positive.
func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}

	return def
}
