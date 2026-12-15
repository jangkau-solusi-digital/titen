// Tests using titentest aren't parallel: it swaps the global telemetry providers and logger.
package titensqlx_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/trace"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestOpen(t *testing.T) {
	t.Parallel()

	t.Run("given no options when opening then titenpgx's defaults apply and database/sql stays unbounded", func(t *testing.T) {
		t.Parallel()

		db := open(t)
		cfg := titensqlx.Pool(db).Config()

		var timeout string
		err := db.GetContext(context.Background(), &timeout, "SHOW statement_timeout")

		assert.NoError(t, err)
		assert.Equal(t, "30s", timeout)
		assert.Equal(t, titenpgx.DefaultMaxConns(), cfg.MaxConns)
		assert.Equal(t, 30*time.Minute, cfg.MaxConnLifetime)
		assert.Equal(t, 0, db.Stats().MaxOpenConnections)
	})

	t.Run("given options when opening then they land on the pool and the session", func(t *testing.T) {
		t.Parallel()

		db := open(t, titensqlx.WithMaxConns(3), titensqlx.WithStatementTimeout(1500*time.Millisecond),
			titensqlx.WithConnMaxLifetime(time.Minute, time.Second), titensqlx.WithConnMaxIdleTime(time.Minute),
			titensqlx.WithConnectTimeout(time.Second))
		cfg := titensqlx.Pool(db).Config()

		var timeout string
		err := db.GetContext(context.Background(), &timeout, "SHOW statement_timeout")

		assert.NoError(t, err)
		assert.Equal(t, "1500ms", timeout)
		assert.Equal(t, int32(3), cfg.MaxConns)
		assert.Equal(t, time.Minute, cfg.MaxConnLifetime)
		assert.Equal(t, time.Second, cfg.MaxConnLifetimeJitter)
		assert.Equal(t, time.Minute, cfg.MaxConnIdleTime)
	})

	t.Run("given pool parameters in the DSN when opening then they configure the pool, not the server", func(t *testing.T) {
		t.Parallel()

		db := openDSN(t, testenv.PostgresDSN(t, pgx.Connect)+"&pool_max_conns=5&statement_timeout=2000")

		var timeout string
		err := db.GetContext(context.Background(), &timeout, "SHOW statement_timeout")

		assert.NoError(t, err)
		assert.Equal(t, "2s", timeout)
		assert.Equal(t, int32(5), titensqlx.Pool(db).Config().MaxConns)
	})

	t.Run("given an unreachable server when opening then it fails without the password in the error", func(t *testing.T) {
		t.Parallel()

		_, err := titensqlx.Open(context.Background(), "postgres://u:hunter2@127.0.0.1:1/app?sslmode=disable",
			titensqlx.WithConnectTimeout(time.Second))

		assert.Error(t, err)
		assert.NotContains(t, err.Error(), "hunter2")
	})

	t.Run("given a 100ms statement timeout when a query runs longer then the server cancels it", func(t *testing.T) {
		t.Parallel()

		db := open(t, titensqlx.WithStatementTimeout(100*time.Millisecond))

		_, err := db.ExecContext(context.Background(), "SELECT pg_sleep(2)")

		var pgErr *pgconn.PgError
		assert.ErrorAs(t, err, &pgErr)
		if pgErr != nil {
			assert.Equal(t, "57014", pgErr.Code)
		}
	})

	t.Run("given decimals and a NULL when round-tripping them then values are exact and NULL stays invalid", func(t *testing.T) {
		t.Parallel()

		db := open(t)
		table := newTable(t, db)
		want := []decimal.Decimal{
			decimal.RequireFromString("12345678901234.5678"),
			decimal.RequireFromString("-0.0001"),
			decimal.RequireFromString("0"),
		}
		for i, d := range want {
			_, err := db.NamedExecContext(context.Background(), "INSERT INTO "+table+" (id, name, amount) VALUES (:id, :name, :amount)",
				order{ID: int64(i), Name: "n", Amount: d})
			assert.NoError(t, err)
		}
		_, err := db.ExecContext(context.Background(), "INSERT INTO "+table+" (id, name) VALUES (99, 'null')")
		assert.NoError(t, err)

		var got []order
		assert.NoError(t, db.SelectContext(context.Background(), &got, "SELECT id, name, amount FROM "+table+" WHERE id < 99 ORDER BY id"))
		var null decimal.NullDecimal
		assert.NoError(t, db.GetContext(context.Background(), &null, "SELECT amount FROM "+table+" WHERE id = 99"))

		if assert.Len(t, got, len(want)) {
			for i := range want {
				assert.True(t, want[i].Equal(got[i].Amount), "row %d: got %s want %s", i, got[i].Amount, want[i])
			}
		}
		assert.False(t, null.Valid)
	})
}

func TestOpen_Telemetry(t *testing.T) {
	t.Run("given sqlx queries under a parent span when running them then each gets a client span without arguments", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t)
		table := newTable(t, db)

		ctx, span := parent(tt)
		_, err := db.NamedExecContext(ctx, "INSERT INTO "+table+" (id, name, amount) VALUES (:id, :name, :amount)",
			order{ID: 1, Name: "s3cr3t-arg", Amount: decimal.RequireFromString("1.5")})
		assert.NoError(t, err)
		var got order
		assert.NoError(t, db.GetContext(ctx, &got, "SELECT id, name, amount FROM "+table+" WHERE id = $1", 1))
		var all []order
		assert.NoError(t, db.SelectContext(ctx, &all, "SELECT id, name, amount FROM "+table+" ORDER BY id"))
		span.End()

		assert.Len(t, all, 1)
		tt.Span("INSERT "+table).ChildOf(tt.Span("parent")).HasKind(trace.SpanKindClient).
			HasAttr("db.system.name", "postgresql").HasAttr("db.operation.name", "INSERT").
			HasAttr("db.collection.name", table).LacksAttr("pgx.query.parameters").
			HasAttr("db.query.text", "INSERT INTO "+table+" (id, name, amount) VALUES ($1, $2, $3)")
		assert.GreaterOrEqual(t, len(tt.SpansNamed("SELECT "+table)), 2)
		assertNoAttrContains(t, tt, "s3cr3t-arg")
		tt.Metric("db.client.operation.duration").Where("db.operation.name", "SELECT").Exists()
	})

	t.Run("given a context name and a name comment when running queries then spans and metrics use them", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t)
		table := newTable(t, db)

		ctx, span := parent(tt)
		_, err := db.NamedExecContext(titensqlx.WithQueryName(ctx, "Order/Create"),
			"INSERT INTO "+table+" (id, name, amount) VALUES (:id, :name, :amount)",
			order{ID: 1, Name: "a", Amount: decimal.RequireFromString("1")})
		assert.NoError(t, err)
		var got order
		assert.NoError(t, db.GetContext(ctx, &got, "-- name: Order/Get\nSELECT id, name, amount FROM "+table+" WHERE id = $1", 1))
		span.End()

		tt.Span("Order/Create").HasAttr("db.operation.name", "INSERT").HasAttr("db.collection.name", table)
		tt.Span("Order/Get").HasAttr("db.query.summary", "Order/Get")
		dur := tt.Metric("db.client.operation.duration")
		dur.Where("db.query.summary", "Order/Create").Exists()
		dur.Where("db.query.summary", "Order/Get").Where("db.collection.name", table).Exists()
	})

	t.Run("given a missing table when running a statement then the span is an error with the SQLSTATE", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t)

		ctx, span := parent(tt)
		_, err := db.ExecContext(ctx, "DELETE FROM titen_does_not_exist")
		span.End()

		assert.Error(t, err)
		tt.Span("DELETE titen_does_not_exist").IsError(true).HasAttr("db.response.status_code", "42P01")
	})

	t.Run("given a 10ms slow-query threshold when a query takes 30ms then a line is logged without arguments", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t, titensqlx.WithSlowQuery(10*time.Millisecond))

		ctx, span := parent(tt)
		_, err := db.ExecContext(ctx, "SELECT pg_sleep(0.03), $1::text", "s3cr3t-arg")
		span.End()

		assert.NoError(t, err)
		line := tt.Logs().Line("slow query")
		assert.Equal(t, "SELECT", line["db_operation"])
		assert.Equal(t, span.SpanContext().TraceID().String(), line["trace_id"])
		tt.Logs().Lacks("s3cr3t-arg")
	})

	t.Run("given a context deadline when a query runs longer then it is cut and the database stays usable", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t)

		ctx, span := parent(tt)
		ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := db.ExecContext(ctx, "SELECT pg_sleep(5)")
		span.End()

		assert.Error(t, err)
		assert.Less(t, time.Since(start), 2*time.Second)
		tt.Span("SELECT").IsError(true)
		assert.NoError(t, db.PingContext(context.Background()))
	})

	t.Run("given five queries when collecting metrics then pool metrics and one wait per query are reported", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t, titensqlx.WithPoolName("main"))

		for range 5 {
			_, err := db.ExecContext(context.Background(), "SELECT 1")
			assert.NoError(t, err)
		}

		count := tt.Metric("db.client.connection.count").Where("db.client.connection.pool.name", "main").Exists()
		assert.Equal(t, 2, count.SeriesCount())
		count.Where("db.client.connection.state", "idle").Exists()
		assert.InDelta(t, float64(titenpgx.DefaultMaxConns()), tt.Metric("db.client.connection.max").Total(), 0)
		wait := tt.Metric("db.client.connection.wait_time").Where("db.client.connection.pool.name", "main").Exists()
		assert.GreaterOrEqual(t, wait.Total(), 5.0)
		assert.LessOrEqual(t, tt.Metric("db.client.operation.duration").Exists().SeriesCount(), 4)
		assert.Zero(t, tt.Metric("titen.db.client.connection.wait.count").SeriesCount())
		assert.Zero(t, tt.Metric("titen.db.client.connection.wait.duration").SeriesCount())
	})
}

func TestWithStatement(t *testing.T) {
	const q = "SELECT length($1::text) + 0"

	type args struct {
		opts []titensqlx.Option
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given the defaults when querying then the span has the sanitized SQL text",
			want: "SELECT length($1::text) + ?",
		},
		{
			name: "given WithStatement when querying then the span has the raw SQL text without arguments",
			args: args{opts: []titensqlx.Option{titensqlx.WithStatement()}},
			want: q,
		},
		{
			name: "given WithoutQueryText when querying then the span has no SQL text",
			args: args{opts: []titensqlx.Option{titensqlx.WithoutQueryText()}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := titentest.New(t)
			db := open(t, tt.args.opts...)

			ctx, span := parent(tel)
			var n int
			assert.NoError(t, db.GetContext(ctx, &n, q, "s3cr3t-arg"))
			tx, err := db.BeginTxx(ctx, nil)
			assert.NoError(t, err)
			assert.NoError(t, tx.GetContext(ctx, &n, q, "s3cr3t-arg"))
			assert.NoError(t, tx.Commit())
			span.End()

			spans := tel.SpansNamed("SELECT")
			assert.Len(t, spans, 2)
			for _, s := range spans {
				text, ok := attr(s, "db.query.text")
				assert.Equal(t, tt.want != "", ok)
				assert.Equal(t, tt.want, text)
			}
			assertNoAttrContains(t, tel, "s3cr3t-arg")
		})
	}
}

func TestPgxConn(t *testing.T) {
	t.Run("given COPY and a batch on the raw connection when running them then both are traced", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t)
		table := newTable(t, db)

		ctx, span := parent(tt)
		err := titensqlx.PgxConn(ctx, db, func(c *pgx.Conn) error {
			n, err := c.CopyFrom(ctx, pgx.Identifier{table}, []string{"id", "name", "amount"},
				pgx.CopyFromRows([][]any{{1, "a", decimal.RequireFromString("1.25")}, {2, "b", nil}}))
			if err == nil && n != 2 {
				err = fmt.Errorf("copied %d rows", n)
			}
			if err != nil {
				return err
			}

			b := &pgx.Batch{}
			b.Queue("UPDATE "+table+" SET name = $1 WHERE id = $2", "c", 1)

			return c.SendBatch(ctx, b).Close()
		})
		span.End()

		assert.NoError(t, err)
		tt.Span("COPY "+table).HasAttr("db.collection.name", table).IsError(false)
		tt.Span("UPDATE")
		var n int
		assert.NoError(t, db.GetContext(context.Background(), &n, "SELECT count(*) FROM "+table))
		assert.Equal(t, 2, n)
	})

	t.Run("given a failing callback when running it then the error is returned", func(t *testing.T) {
		db := open(t)

		err := titensqlx.PgxConn(context.Background(), db, func(*pgx.Conn) error { return assert.AnError })

		assert.Error(t, err)
	})
}

func TestCheck(t *testing.T) {
	t.Parallel()

	t.Run("given an open database when checking then it passes, and fails once it is shut down", func(t *testing.T) {
		t.Parallel()

		db := open(t)
		check := titensqlx.Check(db)

		assert.NoError(t, check(context.Background()))

		assert.NoError(t, titensqlx.Shutdown(context.Background(), db))

		assert.Error(t, check(context.Background()))
	})
}

func TestPool(t *testing.T) {
	t.Run("given a titensqlx database when writing through its pool then sqlx reads it on one pool with one set of metrics", func(t *testing.T) {
		tt := titentest.New(t)
		db := open(t, titensqlx.WithPoolName("shared"))
		table := newTable(t, db)
		pool := titensqlx.Pool(db)

		ctx, span := parent(tt)
		_, err := pool.Exec(ctx, "INSERT INTO "+table+" (id, name) VALUES ($1, $2)", 1, "via pgx")
		assert.NoError(t, err)
		var name string
		assert.NoError(t, db.GetContext(ctx, &name, "SELECT name FROM "+table+" WHERE id = $1", 1))
		span.End()

		assert.Same(t, pool, titensqlx.Pool(db))
		assert.Equal(t, "via pgx", name)
		tt.Span("INSERT " + table)
		tt.Span("SELECT " + table)
		assert.Equal(t, 1, tt.Metric("db.client.connection.max").SeriesCount())
	})

	t.Run("given a nil or foreign database when asking for its pool then there is none", func(t *testing.T) {
		db := open(t)

		foreign := sqlx.NewDb(stdlib.OpenDBFromPool(titensqlx.Pool(db)), "pgx")

		assert.Nil(t, titensqlx.Pool(nil))
		assert.Nil(t, titensqlx.Pool(foreign))
	})

	t.Run("given two max conns when six queries run at once then they queue in pgxpool", func(t *testing.T) {
		db := open(t, titensqlx.WithMaxConns(2))
		pool := titensqlx.Pool(db)

		start := time.Now()
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				_, err := db.ExecContext(context.Background(), "SELECT pg_sleep(0.05)")
				assert.NoError(t, err)
			})
		}
		wg.Wait()

		assert.LessOrEqual(t, pool.Stat().TotalConns(), int32(2))
		assert.Positive(t, pool.Stat().EmptyAcquireCount())
		assert.GreaterOrEqual(t, time.Since(start), 150*time.Millisecond)
	})
}

func TestFromPool(t *testing.T) {
	t.Run("given a titenpgx pool when wrapping it then queries are traced and shutdown leaves the pool to its owner", func(t *testing.T) {
		tt := titentest.New(t)
		pool, err := titenpgx.NewPool(context.Background(), testenv.PostgresDSN(t, pgx.Connect))
		assert.NoError(t, err)
		t.Cleanup(func() { _ = titenpgx.Shutdown(context.Background(), pool) })
		db := titensqlx.FromPool(pool)

		ctx, span := parent(tt)
		var n int
		assert.NoError(t, db.GetContext(ctx, &n, "SELECT 1"))
		span.End()

		assert.Same(t, pool, titensqlx.Pool(db))
		tt.Span("SELECT").HasAttr("db.system.name", "postgresql")
		assert.NoError(t, titensqlx.Shutdown(context.Background(), db))
		assert.ErrorContains(t, db.PingContext(context.Background()), "database is closed")
		assert.NoError(t, pool.Ping(context.Background()))
	})
}
