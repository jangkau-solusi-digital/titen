// Tests set TITEN_TEST_* with t.Setenv, so they are not parallel.
package testenv_test

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/testenv"
)

func TestPostgresDSN(t *testing.T) {
	type args struct {
		dsn        string
		connectErr error
	}
	tests := []struct {
		name        string
		args        args
		want        string
		wantSkipped bool
	}{
		{
			name: "given a database that accepts the session when asked then returns the DSN",
			args: args{dsn: "postgres://u:p@127.0.0.1:1/db"},
			want: "postgres://u:p@127.0.0.1:1/db",
		},
		{
			name: "given no variable when asked then returns the CI default",
			want: testenv.DefaultPostgres,
		},
		{
			name:        "given a database that refuses the session when asked then skips the test",
			args:        args{dsn: "postgres://u:p@127.0.0.1:1/db", connectErr: assert.AnError},
			wantSkipped: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(testenv.PostgresEnv, tt.args.dsn)
			connect := func(context.Context, string) (fakeConn, error) { return fakeConn{}, tt.args.connectErr }
			lookup := func(tb testing.TB) string {
				tb.Helper()

				return testenv.PostgresDSN(tb, connect)
			}

			got, skipped := run(t, lookup)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantSkipped, skipped)
		})
	}
}

func TestRedisAddr(t *testing.T) {
	addr := setupTestenvTest(t)

	type args struct {
		addr string
	}
	tests := []struct {
		name        string
		args        args
		want        string
		wantSkipped bool
	}{
		{
			name: "given a listening address when asked then returns it",
			args: args{addr: addr},
			want: addr,
		},
		{
			name:        "given nothing listening when asked then skips the test",
			args:        args{addr: "127.0.0.1:1"},
			wantSkipped: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(testenv.RedisEnv, tt.args.addr)

			got, skipped := run(t, testenv.RedisAddr)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantSkipped, skipped)
		})
	}
}

func TestKafkaBrokers(t *testing.T) {
	addr := setupTestenvTest(t)

	type args struct {
		brokers string
	}
	tests := []struct {
		name        string
		args        args
		want        []string
		wantSkipped bool
	}{
		{
			name: "given a comma-separated list with blanks when asked then returns the brokers",
			args: args{brokers: " " + addr + " ,,127.0.0.1:2"},
			want: []string{addr, "127.0.0.1:2"},
		},
		{
			name:        "given an unreachable first broker when asked then skips the test",
			args:        args{brokers: "127.0.0.1:1," + addr},
			wantSkipped: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(testenv.KafkaEnv, tt.args.brokers)

			got, skipped := run(t, testenv.KafkaBrokers)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantSkipped, skipped)
		})
	}
}

type fakeConn struct{}

func (fakeConn) Close(context.Context) error { return nil }

func setupTestenvTest(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(func() { _ = ln.Close() })

	return ln.Addr().String()
}

func run[T any](t *testing.T, lookup func(testing.TB) T) (T, bool) {
	t.Helper()

	var (
		got     T
		skipped bool
	)
	t.Run("lookup", func(t *testing.T) {
		t.Cleanup(func() { skipped = t.Skipped() })
		got = lookup(t)
	})

	return got, skipped
}
