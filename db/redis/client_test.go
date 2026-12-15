// Tests using t.Setenv or titentest aren't parallel: both change process state (environment, global telemetry
// providers).
package titenredis

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestNewConfig(t *testing.T) {
	type args struct {
		env  string
		opts []Option
	}
	type view struct {
		url             string
		dialTimeout     time.Duration
		readTimeout     time.Duration
		writeTimeout    time.Duration
		maxRetries      int
		shutdownTimeout time.Duration
		statement       bool
	}
	tests := []struct {
		name string
		args args
		want view
	}{
		{
			name: "given no REDIS_URL and no options when building the config then every default applies",
			want: view{
				url: DefaultURL, dialTimeout: 5 * time.Second, readTimeout: 3 * time.Second, writeTimeout: 3 * time.Second,
				maxRetries: 2, shutdownTimeout: 5 * time.Second,
			},
		},
		{
			name: "given REDIS_URL when building the config then it is the address",
			args: args{env: "redis://cache:6380/3"},
			want: view{
				url: "redis://cache:6380/3", dialTimeout: 5 * time.Second, readTimeout: 3 * time.Second, writeTimeout: 3 * time.Second,
				maxRetries: 2, shutdownTimeout: 5 * time.Second,
			},
		},
		{
			name: "given REDIS_URL and WithURL when building the config then the option wins",
			args: args{env: "redis://cache:6380/3", opts: []Option{WithURL("redis://other:6379/1")}},
			want: view{
				url: "redis://other:6379/1", dialTimeout: 5 * time.Second, readTimeout: 3 * time.Second, writeTimeout: 3 * time.Second,
				maxRetries: 2, shutdownTimeout: 5 * time.Second,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("REDIS_URL", tt.args.env)

			cfg := newConfig(tt.args.opts)

			assert.Equal(t, tt.want, view{
				url: cfg.url, dialTimeout: cfg.dialTimeout, readTimeout: cfg.readTimeout, writeTimeout: cfg.writeTimeout,
				maxRetries: *cfg.maxRetries, shutdownTimeout: cfg.shutdownTimeout, statement: cfg.statement,
			})
		})
	}
}

func TestRedisOptions(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []Option
	}
	type view struct {
		addr           string
		maxRetries     int
		poolSize       int
		contextTimeout bool
	}
	tests := []struct {
		name    string
		args    args
		want    view
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "given the defaults when building go-redis options then context deadlines are on and retries are 2",
			args:    args{opts: []Option{WithURL(DefaultURL)}},
			want:    view{addr: "127.0.0.1:6379", maxRetries: 2, contextTimeout: true},
			wantErr: assert.NoError,
		},
		{
			name:    "given zero retries and a pool size when building go-redis options then 0 means none, not go-redis' 3",
			args:    args{opts: []Option{WithURL("redis://other:6379/1"), WithMaxRetries(0), WithPoolSize(7)}},
			want:    view{addr: "other:6379", maxRetries: -1, poolSize: 7, contextTimeout: true},
			wantErr: assert.NoError,
		},
		{
			name:    "given a non-redis URL when building go-redis options then it fails",
			args:    args{opts: []Option{WithURL("http://nope")}},
			wantErr: assert.Error,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ro, err := redisOptions(newConfig(tt.args.opts))

			tt.wantErr(t, err)
			if ro == nil {
				return
			}
			assert.Equal(t, tt.want, view{addr: ro.Addr, maxRetries: ro.MaxRetries, poolSize: ro.PoolSize, contextTimeout: ro.ContextTimeoutEnabled})
		})
	}
}

func TestNewClient(t *testing.T) {
	t.Run("given an unreachable address when creating the client then the ping fails fast and names the address", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		_, err := NewClient(ctx, WithURL("redis://127.0.0.1:1/0"), WithMaxRetries(0))

		assert.ErrorContains(t, err, "ping 127.0.0.1:1")
	})

	t.Run("given a traced request when setting a value then the span has no command arguments", func(t *testing.T) {
		tt := titentest.New(t)
		rdb := newTestClient(t)

		ctx, span := tt.TracerProvider.Tracer("test").Start(context.Background(), "request")
		err := rdb.Set(ctx, "otp:u1", "493817", time.Minute).Err()
		span.End()

		assert.NoError(t, err)
		for _, kv := range tt.Span("set").Raw().Attributes() {
			assert.NotContains(t, kv.Value.String(), "493817", "attribute %s", kv.Key)
		}
		assert.NoError(t, Check(rdb)(context.Background()))
	})

	t.Run("given commands, a miss, an error, a pipeline and a script when measuring then names and errors are bounded", func(t *testing.T) {
		tt := titentest.New(t)
		rdb := newTestClient(t, WithName("cache"))
		ctx := context.Background()

		assert.NoError(t, rdb.Set(ctx, "titen:test:k", "s3cr3t-value", time.Minute).Err())
		assert.ErrorIs(t, rdb.Get(ctx, "titen:test:missing").Err(), redis.Nil)
		assert.Error(t, rdb.LPush(ctx, "titen:test:k", "x").Err())
		_, err := rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
			p.Incr(ctx, "titen:test:n")
			p.Expire(ctx, "titen:test:n", time.Minute)
			return nil
		})
		assert.NoError(t, err)
		assert.NoError(t, redis.NewScript("return 1 -- titen "+t.Name()).Run(ctx, rdb, nil).Err())

		dur := tt.Metric("db.client.operation.duration").Where("db.client.connection.pool.name", "cache").Exists()
		dur.Where("db.operation.name", "SET").Where("db.system.name", "redis").Where("db.namespace", "9").HasCount(1)
		get := dur.Where("db.operation.name", "GET")
		get.HasCount(1)
		for _, p := range get.Points() {
			assert.NotContains(t, p.Attrs, "error.type")
		}
		dur.Where("db.operation.name", "LPUSH").Where("error.type", "WRONGTYPE").HasCount(1)
		dur.Where("db.operation.name", "PIPELINE").HasCount(1)
		for _, p := range dur.Where("db.operation.name", "EVALSHA").Points() {
			assert.NotContains(t, p.Attrs, "error.type")
		}
		for _, setup := range []string{"HELLO", "CLIENT", "AUTH", "SELECT"} {
			assert.Empty(t, dur.Where("db.operation.name", setup).Points())
		}
		for _, p := range dur.Points() {
			for k, v := range p.Attrs {
				assert.NotContains(t, v, "titen:test", "attribute %s", k)
			}
		}
		tt.Metric("db.client.connections.usage").Where("pool.name", "cache").Exists()
	})
}

func TestOperationName(t *testing.T) {
	t.Parallel()

	type args struct {
		cmd string
	}
	tests := []struct {
		name   string
		args   args
		want   string
		wantOK bool
	}{
		{name: "given a lower-case command when naming it then it is upper-cased", args: args{cmd: "get"}, want: "GET", wantOK: true},
		{name: "given a connection command when naming it then it is kept", args: args{cmd: "client"}, want: "CLIENT", wantOK: true},
		{name: "given a module command when naming it then the dot is kept", args: args{cmd: "json.set"}, want: "JSON.SET", wantOK: true},
		{name: "given an empty command when naming it then it is rejected"},
		{name: "given a command with a space when naming it then it is rejected", args: args{cmd: "a b"}},
		{name: "given a command with a newline when naming it then it is rejected", args: args{cmd: "x\n"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := operationName(tt.args.cmd)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestCommandHook_SetFor(t *testing.T) {
	t.Parallel()

	type args struct {
		cmd string
	}
	tests := []struct {
		name      string
		args      args
		want      string
		wantCount int
	}{
		{
			name:      "given the command cap is reached when a new command arrives then it is recorded as _OTHER",
			args:      args{cmd: "one.more"},
			want:      "_OTHER",
			wantCount: 256,
		},
		{
			name:      "given the command cap is reached when a known command arrives then it keeps its name",
			args:      args{cmd: "cmd0"},
			want:      "CMD0",
			wantCount: 256,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newCommandHook("cache", 0)
			for i := range maxCommands + 10 {
				h.setFor("cmd" + strconv.Itoa(i))
			}

			set := h.setFor(tt.args.cmd)
			got, _ := set.Value("db.operation.name")

			assert.Equal(t, tt.want, got.AsString())
			assert.Equal(t, tt.wantCount, h.sets.Len())
		})
	}
}

func TestShutdown(t *testing.T) {
	t.Parallel()

	t.Run("given a blocked command when shutting down then it reports busy connections within the timeout", func(t *testing.T) {
		t.Parallel()

		rdb, err := NewClient(context.Background(), WithURL(testURL(t)), WithShutdownTimeout(200*time.Millisecond),
			WithTimeouts(0, 5*time.Second, 0))
		assert.NoError(t, err)
		go func() { _ = rdb.BLPop(context.Background(), 2*time.Second, "titen:test:never").Err() }()
		time.Sleep(100 * time.Millisecond)

		start := time.Now()
		err = Shutdown(context.Background(), rdb)

		assert.ErrorContains(t, err, "connections still busy")
		assert.Less(t, time.Since(start), time.Second)
		assert.NoError(t, Shutdown(context.Background(), rdb))
	})

	t.Run("given an idle client when shutting down then it is closed", func(t *testing.T) {
		t.Parallel()

		rdb, err := NewClient(context.Background(), WithURL(testURL(t)))
		assert.NoError(t, err)

		assert.NoError(t, Shutdown(context.Background(), rdb))
		assert.Error(t, rdb.Ping(context.Background()).Err())
	})

	t.Run("given a nil client when shutting down then it is a no-op", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, Shutdown(context.Background(), nil))
	})
}
