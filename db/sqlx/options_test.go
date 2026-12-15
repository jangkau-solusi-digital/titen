package titensqlx_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
)

func TestOptions(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []titensqlx.Option
	}
	type view struct {
		statementTimeout string
		poolName         string
		maxIdle          time.Duration
		maxLifetime      time.Duration
		lifetimeJitter   time.Duration
		connectTimeout   time.Duration
		healthCheck      time.Duration
		maxConns         int32
		minConns         int32
	}
	tests := []struct {
		name string
		args args
		want view
	}{
		{
			name: "given every titensqlx option when building the pool config then each lands on it",
			args: args{opts: []titensqlx.Option{
				titensqlx.WithAcquireSpans(),
				titensqlx.WithConnMaxIdleTime(time.Minute),
				titensqlx.WithConnMaxLifetime(time.Hour, time.Second),
				titensqlx.WithConnectTimeout(2 * time.Second),
				titensqlx.WithHealthCheckPeriod(3 * time.Second),
				titensqlx.WithMaxConns(7),
				titensqlx.WithMinConns(1),
				titensqlx.WithPoolName("main"),
				titensqlx.WithShutdownTimeout(time.Second),
				titensqlx.WithSlowQuery(time.Second),
				titensqlx.WithStatement(),
				titensqlx.WithStatementTimeout(4 * time.Second),
			}},
			want: view{
				statementTimeout: "4000",
				poolName:         "main",
				maxIdle:          time.Minute,
				maxLifetime:      time.Hour,
				lifetimeJitter:   time.Second,
				connectTimeout:   2 * time.Second,
				healthCheck:      3 * time.Second,
				maxConns:         7,
				minConns:         1,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := titenpgx.Config("postgres://u:p@db.example:5432/app", tt.args.opts...)

			assert.NoError(t, err)
			assert.Equal(t, tt.want, view{
				statementTimeout: cfg.ConnConfig.RuntimeParams["statement_timeout"],
				poolName:         titenpgx.PoolName(cfg.ConnConfig, tt.args.opts...),
				maxIdle:          cfg.MaxConnIdleTime,
				maxLifetime:      cfg.MaxConnLifetime,
				lifetimeJitter:   cfg.MaxConnLifetimeJitter,
				connectTimeout:   cfg.ConnConfig.ConnectTimeout,
				healthCheck:      cfg.HealthCheckPeriod,
				maxConns:         cfg.MaxConns,
				minConns:         cfg.MinConns,
			})
		})
	}
}

func TestDefaultShutdownTimeout(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 5*time.Second, titensqlx.DefaultShutdownTimeout)
}
