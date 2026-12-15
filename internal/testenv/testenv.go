package testenv

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// Environment variables that point tests at the local services, and their defaults (the ports CI publishes).
const (
	PostgresEnv     = "TITEN_TEST_PG_DSN"
	RedisEnv        = "TITEN_TEST_REDIS_ADDR"
	KafkaEnv        = "TITEN_TEST_KAFKA_BROKERS"
	DefaultPostgres = "postgres://bench:bench@127.0.0.1:55432/titen?sslmode=disable" //nolint:gosec // local test database only
	DefaultRedis    = "127.0.0.1:56379"
	DefaultKafka    = "127.0.0.1:59092"
)

// Probe timeouts: a missing service costs a test a few seconds, not a hang.
const (
	dialTimeout    = time.Second
	connectTimeout = 3 * time.Second
)

// PostgresDSN returns the test Postgres DSN and skips tb when connect (pgx.Connect fits) can't open a session with
// it: a server that is down, or one that is up but isn't the test database (wrong role or database), both skip.
func PostgresDSN[C interface{ Close(context.Context) error }](
	tb testing.TB, connect func(context.Context, string) (C, error),
) string {
	tb.Helper()

	dsn := lookup(PostgresEnv, DefaultPostgres)

	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()

	conn, err := connect(ctx, dsn)
	if err != nil {
		tb.Skipf("testenv: test Postgres unreachable (%v); start it or set %s", err, PostgresEnv)
	}
	_ = conn.Close(ctx)

	return dsn
}

// RedisAddr returns the test Redis/Valkey host:port and skips tb when nothing listens there.
func RedisAddr(tb testing.TB) string {
	tb.Helper()

	addr := lookup(RedisEnv, DefaultRedis)
	probe(tb, "Redis", addr, RedisEnv)

	return addr
}

// KafkaBrokers returns the test seed brokers (comma-separated in the variable) and skips tb when the first one
// doesn't accept connections.
func KafkaBrokers(tb testing.TB) []string {
	tb.Helper()

	var brokers []string
	for b := range strings.SplitSeq(lookup(KafkaEnv, DefaultKafka), ",") {
		if b = strings.TrimSpace(b); b != "" {
			brokers = append(brokers, b)
		}
	}
	if len(brokers) == 0 {
		tb.Skipf("testenv: %s lists no broker", KafkaEnv)
	}
	probe(tb, "Kafka", brokers[0], KafkaEnv)

	return brokers
}

func lookup(env, def string) string {
	if v := strings.TrimSpace(os.Getenv(env)); v != "" {
		return v
	}

	return def
}

// probe skips tb unless addr accepts a TCP connection.
func probe(tb testing.TB, service, addr, env string) {
	tb.Helper()

	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		tb.Skipf("testenv: no %s at %s (%v); start it or set %s", service, addr, err, env)
	}
	_ = conn.Close()
}
