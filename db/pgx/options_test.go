package titenpgx

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewConfig(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []Option
	}
	type view struct {
		poolName        string
		slowQuery       time.Duration
		shutdownTimeout time.Duration
		statement       bool
		acquireSpans    bool
	}
	tests := []struct {
		name string
		args args
		want view
	}{
		{
			name: "given no options when building the config then every default applies",
			want: view{slowQuery: 200 * time.Millisecond, shutdownTimeout: DefaultShutdownTimeout},
		},
		{
			name: "given a shutdown timeout when building the config then it replaces the default",
			args: args{opts: []Option{WithShutdownTimeout(time.Second)}},
			want: view{slowQuery: DefaultSlowQuery, shutdownTimeout: time.Second},
		},
		{
			name: "given a zero shutdown timeout when building the config then the default stays",
			args: args{opts: []Option{WithShutdownTimeout(0)}},
			want: view{slowQuery: DefaultSlowQuery, shutdownTimeout: 5 * time.Second},
		},
		{
			name: "given every switch when building the config then each is recorded",
			args: args{opts: []Option{WithStatement(), WithAcquireSpans(), WithSlowQuery(0), WithPoolName("main")}},
			want: view{poolName: "main", shutdownTimeout: DefaultShutdownTimeout, statement: true, acquireSpans: true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newConfig(tt.args.opts)

			assert.Equal(t, tt.want, view{
				poolName:        c.poolName,
				slowQuery:       c.slowQuery,
				shutdownTimeout: c.shutdownTimeout,
				statement:       c.statement,
				acquireSpans:    c.acquireSpans,
			})
		})
	}
}
