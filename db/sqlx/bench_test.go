package titensqlx_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
)

// BenchmarkGet runs sqlx Get(`SELECT $1::int`) against the test Postgres: bare sqlx on the pgx stdlib driver
// vs titensqlx without a recording parent span (metrics only) and with one (span + metrics).
func BenchmarkGet(b *testing.B) {
	dsn := testenv.PostgresDSN(b, pgx.Connect)
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewManualReader()))
	prevTP, prevMP := otel.GetTracerProvider(), otel.GetMeterProvider()
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	defer func() { otel.SetTracerProvider(prevTP); otel.SetMeterProvider(prevMP) }()
	sampled, span := tp.Tracer("bench").Start(context.Background(), "parent")
	defer span.End()

	cc, err := pgx.ParseConfig(dsn)
	if err != nil {
		b.Fatal(err)
	}
	bare := sqlx.NewDb(stdlib.OpenDB(*cc), "pgx")
	defer bare.Close()
	db, err := titensqlx.Open(context.Background(), dsn)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()

	run := func(b *testing.B, ctx context.Context, d *sqlx.DB) {
		b.Helper()
		b.ReportAllocs()
		var n int
		for i := 0; b.Loop(); i++ {
			if err := d.GetContext(ctx, &n, "SELECT $1::int", i); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.Run("bare", func(b *testing.B) { run(b, context.Background(), bare) })
	b.Run("titen-unsampled", func(b *testing.B) { run(b, context.Background(), db) })
	b.Run("titen-sampled", func(b *testing.B) { run(b, sampled, db) })
}
