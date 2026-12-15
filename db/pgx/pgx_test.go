// TestDefaultMaxConns isn't parallel: it changes GOMAXPROCS for the whole process.
package titenpgx_test

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
)

type configView struct {
	statementTimeout string
	maxConns         int32
	minConns         int32
	maxLifetime      time.Duration
	lifetimeJitter   time.Duration
	maxIdle          time.Duration
	healthCheck      time.Duration
	connectTimeout   time.Duration
}

func TestConfig(t *testing.T) {
	t.Parallel()

	errWithout := func(secret string) assert.ErrorAssertionFunc {
		return func(t assert.TestingT, err error, msgAndArgs ...any) bool {
			return assert.Error(t, err, msgAndArgs...) && assert.NotContains(t, err.Error(), secret, msgAndArgs...)
		}
	}

	type args struct {
		dsn  string
		opts []titenpgx.Option
	}
	tests := []struct {
		name    string
		args    args
		want    configView
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "given a plain DSN when building the config then titen's defaults apply",
			args: args{dsn: "postgres://u:p@db.example:5432/app"},
			want: configView{
				statementTimeout: "30000",
				maxConns:         int32(min(4*runtime.GOMAXPROCS(0), 32)),
				maxLifetime:      30 * time.Minute,
				lifetimeJitter:   5 * time.Minute,
				maxIdle:          5 * time.Minute,
				healthCheck:      30 * time.Second,
				connectTimeout:   5 * time.Second,
			},
			wantErr: assert.NoError,
		},
		{
			name: "given pool settings in the DSN when building the config then the DSN wins over the defaults",
			args: args{dsn: "postgres://u:p@db.example/app?statement_timeout=1500&connect_timeout=2" +
				"&pool_max_conns=7&pool_min_conns=1&pool_max_conn_lifetime=1h&pool_max_conn_lifetime_jitter=1m" +
				"&pool_max_conn_idle_time=2m&pool_health_check_period=10s"},
			want: configView{
				statementTimeout: "1500",
				maxConns:         7,
				minConns:         1,
				maxLifetime:      time.Hour,
				lifetimeJitter:   time.Minute,
				maxIdle:          2 * time.Minute,
				healthCheck:      10 * time.Second,
				connectTimeout:   2 * time.Second,
			},
			wantErr: assert.NoError,
		},
		{
			name: "given statement_timeout in options= when building the config then titen sets none",
			args: args{dsn: "postgres://u:p@db.example/app?options=-c%20statement_timeout%3D5s"},
			want: configView{
				maxConns:       int32(min(4*runtime.GOMAXPROCS(0), 32)),
				maxLifetime:    30 * time.Minute,
				lifetimeJitter: 5 * time.Minute,
				maxIdle:        5 * time.Minute,
				healthCheck:    30 * time.Second,
				connectTimeout: 5 * time.Second,
			},
			wantErr: assert.NoError,
		},
		{
			name: "given options and DSN settings when building the config then the options win",
			args: args{
				dsn: "postgres://u:p@db.example/app?statement_timeout=1500&pool_max_conns=7&connect_timeout=2",
				opts: []titenpgx.Option{
					titenpgx.WithStatementTimeout(0),
					titenpgx.WithMaxConns(3),
					titenpgx.WithMinConns(2),
					titenpgx.WithConnectTimeout(time.Second),
					titenpgx.WithConnMaxLifetime(time.Hour, 0),
					titenpgx.WithConnMaxIdleTime(time.Minute),
					titenpgx.WithHealthCheckPeriod(time.Minute),
				},
			},
			want: configView{
				statementTimeout: "0",
				maxConns:         3,
				minConns:         2,
				maxLifetime:      time.Hour,
				maxIdle:          time.Minute,
				healthCheck:      time.Minute,
				connectTimeout:   time.Second,
			},
			wantErr: assert.NoError,
		},
		{
			name:    "given an invalid DSN when building the config then it fails without the password in the error",
			args:    args{dsn: "postgres://u:hunter2@db.example/app?pool_max_conns=nope"},
			wantErr: errWithout("hunter2"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := titenpgx.Config(tt.args.dsn, tt.args.opts...)

			tt.wantErr(t, err)
			if cfg == nil {
				return
			}
			assert.Equal(t, tt.want, configView{
				statementTimeout: cfg.ConnConfig.RuntimeParams["statement_timeout"],
				maxConns:         cfg.MaxConns,
				minConns:         cfg.MinConns,
				maxLifetime:      cfg.MaxConnLifetime,
				lifetimeJitter:   cfg.MaxConnLifetimeJitter,
				maxIdle:          cfg.MaxConnIdleTime,
				healthCheck:      cfg.HealthCheckPeriod,
				connectTimeout:   cfg.ConnConfig.ConnectTimeout,
			})
			assert.NotNil(t, cfg.ConnConfig.Tracer)
		})
	}
}

func TestPoolName(t *testing.T) {
	t.Parallel()

	type args struct {
		dsn  string
		opts []titenpgx.Option
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given no pool name when naming the pool then it is host:port/database",
			args: args{dsn: "postgres://u:p@db.example:5432/app"},
			want: "db.example:5432/app",
		},
		{
			name: "given WithPoolName when naming the pool then the option wins",
			args: args{dsn: "postgres://u:p@db.example/app", opts: []titenpgx.Option{titenpgx.WithPoolName("primary")}},
			want: "primary",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := titenpgx.Config(tt.args.dsn, tt.args.opts...)

			assert.NoError(t, err)
			assert.Equal(t, tt.want, titenpgx.PoolName(cfg.ConnConfig, tt.args.opts...))
		})
	}
}

func TestDefaultMaxConns(t *testing.T) {
	type args struct {
		procs int
	}
	tests := []struct {
		name string
		args args
		want int32
	}{
		{
			name: "given 64 CPUs when computing the default then it is capped at 32",
			args: args{procs: 64},
			want: 32,
		},
		{
			name: "given 1 CPU when computing the default then it is 4 per CPU",
			args: args{procs: 1},
			want: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prev := runtime.GOMAXPROCS(tt.args.procs)
			t.Cleanup(func() { runtime.GOMAXPROCS(prev) })

			assert.Equal(t, tt.want, titenpgx.DefaultMaxConns())
		})
	}
}

func TestNewPool(t *testing.T) {
	t.Parallel()

	t.Run("given an unreachable server when creating the pool then it fails within the connect timeout", func(t *testing.T) {
		t.Parallel()

		start := time.Now()
		_, err := titenpgx.NewPool(context.Background(), "postgres://u:p@127.0.0.1:1/app?sslmode=disable",
			titenpgx.WithConnectTimeout(time.Second))

		assert.Error(t, err)
		assert.Less(t, time.Since(start), 3*time.Second)
	})

	t.Run("given no options when opening a session then the 30s statement timeout and default max conns apply", func(t *testing.T) {
		t.Parallel()

		pool := newPool(t)

		var timeout string
		err := pool.QueryRow(context.Background(), "SHOW statement_timeout").Scan(&timeout)

		assert.NoError(t, err)
		assert.Equal(t, "30s", timeout)
		assert.Equal(t, titenpgx.DefaultMaxConns(), pool.Config().MaxConns)
	})

	t.Run("given a 100ms statement timeout when a query runs longer then the server cancels it", func(t *testing.T) {
		t.Parallel()

		pool := newPool(t, titenpgx.WithStatementTimeout(100*time.Millisecond))

		start := time.Now()
		_, err := pool.Exec(context.Background(), "SELECT pg_sleep(2)")

		var pgErr *pgconn.PgError
		assert.ErrorAs(t, err, &pgErr)
		if pgErr != nil {
			assert.Equal(t, "57014", pgErr.Code)
		}
		assert.Less(t, time.Since(start), time.Second)
	})
}

func TestCheck(t *testing.T) {
	t.Parallel()

	t.Run("given an open pool when checking then it passes, and fails once the pool is closed", func(t *testing.T) {
		t.Parallel()

		pool, err := titenpgx.NewPool(context.Background(), testenv.PostgresDSN(t, pgx.Connect))
		assert.NoError(t, err)
		check := titenpgx.Check(pool)

		assert.NoError(t, check(context.Background()))

		pool.Close()

		assert.Error(t, check(context.Background()))
	})
}
