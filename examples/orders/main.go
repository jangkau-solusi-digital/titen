package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"github.com/jangkau-solusi-digital/titen"
	titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
	titensqlx "github.com/jangkau-solusi-digital/titen/db/sqlx"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/examples/orders/stockpb"
	grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
	"github.com/jangkau-solusi-digital/titen/http/client"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/queue/kafka"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

func main() { os.Exit(realMain()) }

// realMain keeps every defer inside a function that returns, so os.Exit never skips them.
func realMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Error(ctx, "orders exited", log.Err(err))
		return 1
	}

	return 0
}

// run builds everything after titen.Setup (so it binds to the telemetry providers) and shuts it down in reverse:
// the servers drain inside serve, then the deferred calls run last-in-first-out (clients, queues, Redis, database,
// telemetry).
func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx, titen.WithServiceName("orders-example"), titen.WithVersion("0.1.0"))
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	db, err := openDB(ctx)
	if err != nil {
		return errs.Wrap(err, "open database")
	}
	defer shutdown(ctx, "database", func(c context.Context) error { return titensqlx.Shutdown(c, db) })

	rdb, err := titenredis.NewClient(ctx, titenredis.WithName("cache"))
	if err != nil {
		return errs.Wrap(err, "open redis")
	}
	defer shutdown(ctx, "redis", func(c context.Context) error { return titenredis.Shutdown(c, rdb) })

	return runWithStores(ctx, db, rdb)
}

// runWithStores builds the clients, the queues and the API on top of the stores, then serves until ctx is
// cancelled.
func runWithStores(ctx context.Context, db *sqlx.DB, rdb *redis.Client) error {
	hc := client.New(client.WithName("pricing")) // one named client per downstream
	defer shutdown(ctx, "http client", func(c context.Context) error { return client.Shutdown(c, hc) })

	//nolint:contextcheck // builds a connection; every call takes its own context
	stock, err := grpcclient.New(stockTarget(), grpcclient.WithName("stock"), grpcclient.WithInsecure())
	if err != nil {
		return errs.Wrap(err, "dial stock service")
	}
	defer shutdown(ctx, "grpc client", func(c context.Context) error { return grpcclient.Shutdown(c, stock) })

	kc, err := kafka.NewClient(ctx, kafka.WithConsumerGroup(consumerGroup, confirmedTopic))
	if err != nil {
		return errs.Wrap(err, "open kafka")
	}
	defer shutdown(ctx, "kafka", func(c context.Context) error { return kafka.Shutdown(c, kc) })

	q, err := startQueues(ctx, db, kc)
	if err != nil {
		return errs.Wrap(err, "start queues")
	}
	defer shutdown(ctx, "river", q.workers.Stop)

	a := newAPI(db, rdb, hc, stockpb.NewStockClient(stock), q.inserter)

	sched, err := schedule(db, a)
	if err != nil {
		return errs.Wrap(err, "schedule jobs")
	}
	sched.Start()
	defer shutdown(ctx, "cron", sched.Shutdown)

	go consumeConfirmed(ctx, db, kc)

	return serve(ctx, a, rdb, kc)
}

// openDB opens the database and creates the example table.
func openDB(ctx context.Context) (*sqlx.DB, error) {
	db, err := titensqlx.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return nil, err
	}

	err = titen.Run(ctx, "orders.migrate", func(ctx context.Context) error {
		_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS example_orders (
			id text PRIMARY KEY, sku text NOT NULL, amount numeric(20,2) NOT NULL, confirmed_at timestamptz)`)

		return err
	})

	return db, err
}

// serve runs the HTTP API and the gRPC stock service side by side until ctx is cancelled; both drain on
// cancellation, and a server that fails stops the other.
func serve(ctx context.Context, a *api, rdb *redis.Client, kc *kafka.Client) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	grpcErr := make(chan error, 1)
	go func() {
		grpcErr <- serveGRPC(ctx)
		cancel()
	}()

	httpErr := serveHTTP(ctx, a, rdb, kc)
	cancel()

	return errors.Join(httpErr, <-grpcErr)
}

// serveGRPC serves the stock service on :50051. The HTTP server already runs the admin port (probes, pprof), so
// this one goes without.
func serveGRPC(ctx context.Context) error {
	gs := grpcserver.New(grpcserver.WithoutAdmin())
	stockpb.RegisterStockServer(gs, &stockServer{})

	return gs.Run(ctx)
}

// serveHTTP mounts the routes on a titen gin engine and runs the hardened server until ctx is cancelled.
// Requests are rate limited per client IP with a limit every replica shares through Redis.
func serveHTTP(ctx context.Context, a *api, rdb *redis.Client, kc *kafka.Client) error {
	opts := []server.Option{
		server.WithReadinessCheck("postgres", titensqlx.Check(a.db)),
		server.WithReadinessCheck("redis", titenredis.Check(rdb)),
		server.WithReadinessCheck("kafka", kafka.Check(kc)),
		server.WithRateLimiter(titenredis.NewLimiter(rdb, ratelimit.PerSecond(500, 100))),
	}

	r := titengin.New(opts...) //nolint:contextcheck // builds an engine; request contexts come from the server
	r.POST("/orders", a.createOrder)
	r.GET("/orders/:id", a.getOrder)
	r.GET("/pricing/:sku", pricing)
	r.GET("/slow", slow)
	r.GET("/boom", boom)

	return server.New(r, opts...).Run(ctx)
}

// stockTarget is the stock service's gRPC target: STOCK_TARGET, else this process's own gRPC port.
func stockTarget() string {
	if t := os.Getenv("STOCK_TARGET"); t != "" {
		return t
	}

	return "dns:///localhost:50051"
}

// shutdown runs one bounded shutdown step with a context that outlives the cancelled ctx, and logs failures.
func shutdown(ctx context.Context, name string, fn func(context.Context) error) {
	if err := fn(context.WithoutCancel(ctx)); err != nil {
		log.Warn(ctx, "shutdown", log.Err(err), log.Str("component", name))
	}
}
