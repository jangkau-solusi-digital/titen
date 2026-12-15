package titenredis

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/testenv"
)

// testURL is the local test Redis/Valkey, database 9.
func testURL(t *testing.T) string {
	t.Helper()

	return "redis://" + testenv.RedisAddr(t) + "/9"
}

// newTestClient connects to the test Redis with titen's client, shut down on cleanup.
func newTestClient(t *testing.T, opts ...Option) *redis.Client {
	t.Helper()

	rdb, err := NewClient(context.Background(), append([]Option{WithURL(testURL(t))}, opts...)...)
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(func() { _ = Shutdown(context.Background(), rdb) })

	return rdb
}
