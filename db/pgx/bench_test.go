package titenpgx_test

import (
	"context"
	"testing"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/internal/testenv"
)

// benchProviders installs an SDK tracer (every span recorded, nothing exported) and meter provider, as in a
// service, and returns a context with a recording parent span for the "sampled" cases.
func benchProviders(b *testing.B) context.Context {
	b.Helper()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewManualReader()))
	prevTP, prevMP := otel.GetTracerProvider(), otel.GetMeterProvider()
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	b.Cleanup(func() { otel.SetTracerProvider(prevTP); otel.SetMeterProvider(prevMP) })
	ctx, span := tp.Tracer("bench").Start(context.Background(), "parent")
	b.Cleanup(func() { span.End() })
	return ctx
}

// BenchmarkSelect runs `SELECT $1::int` against the test Postgres: a bare pgxpool vs titenpgx without a
// recording parent (metrics only) and with one (span + metrics).
func BenchmarkSelect(b *testing.B) {
	dsn := testenv.PostgresDSN(b, pgx.Connect)
	sampled := benchProviders(b)
	bare, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		b.Fatal(err)
	}
	defer bare.Close()
	pool, err := titenpgx.NewPool(context.Background(), dsn)
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()

	run := func(b *testing.B, ctx context.Context, p *pgxpool.Pool) {
		b.Helper()
		b.ReportAllocs()
		var n int
		for i := 0; b.Loop(); i++ {
			if err := p.QueryRow(ctx, "SELECT $1::int", i).Scan(&n); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.Run("bare", func(b *testing.B) { run(b, context.Background(), bare) })
	b.Run("titen-unsampled", func(b *testing.B) { run(b, context.Background(), pool) })
	b.Run("titen-sampled", func(b *testing.B) { run(b, sampled, pool) })
}

// BenchmarkTracer measures the tracer hooks alone (no database), titen's composite vs otelpgx with defaults.
func BenchmarkTracer(b *testing.B) {
	sampled := benchProviders(b)
	cfg, err := titenpgx.Config("postgres://u:p@db.example/app")
	if err != nil {
		b.Fatal(err)
	}
	titen := cfg.ConnConfig.Tracer
	plain := otelpgx.NewTracer()
	start := pgx.TraceQueryStartData{SQL: "SELECT id, name FROM orders WHERE id = $1", Args: []any{1}}
	end := pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")}

	run := func(b *testing.B, ctx context.Context, tr pgx.QueryTracer) {
		b.Helper()
		b.ReportAllocs()
		for b.Loop() {
			tr.TraceQueryEnd(tr.TraceQueryStart(ctx, nil, start), nil, end)
		}
	}
	b.Run("otelpgx-unsampled", func(b *testing.B) { run(b, context.Background(), plain) })
	b.Run("titen-unsampled", func(b *testing.B) { run(b, context.Background(), titen) })
	b.Run("otelpgx-sampled", func(b *testing.B) { run(b, sampled, plain) })
	b.Run("titen-sampled", func(b *testing.B) { run(b, sampled, titen) })
}
