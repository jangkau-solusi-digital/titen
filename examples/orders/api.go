package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"
	"github.com/riverqueue/river"
	"github.com/shopspring/decimal"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/examples/orders/stockpb"
	"github.com/jangkau-solusi-digital/titen/http/client"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
)

// priceTTL is how long a price stays in the Redis cache.
const priceTTL = 30 * time.Second

// api holds the handlers' dependencies.
type api struct {
	db         *sqlx.DB
	rdb        *redis.Client
	client     *http.Client
	jobs       *river.Client[*sql.Tx] // insert-only: enqueues inside the order's transaction
	stock      stockpb.StockClient    // generated client on a titen gRPC connection
	pricingURL string
}

type createOrderRequest struct {
	ID  string `json:"id" binding:"required,max=64"`
	SKU string `json:"sku" binding:"required,max=32"`
}

type order struct {
	ID     string          `db:"id" json:"id"`
	SKU    string          `db:"sku" json:"sku"`
	Amount decimal.Decimal `db:"amount" json:"amount"`
}

func newAPI(db *sqlx.DB, rdb *redis.Client, hc *http.Client, stock stockpb.StockClient, jobs *river.Client[*sql.Tx]) *api {
	return &api{db: db, rdb: rdb, client: hc, stock: stock, jobs: jobs, pricingURL: os.Getenv("PRICING_URL")}
}

// createOrder prices the SKU (Redis cache, then the pricing service), checks stock over gRPC and stores the order.
// Failures go to c.Error: titen's gin middleware answers from the error's code (see errors.go).
func (a *api) createOrder(c *gin.Context) {
	var req createOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(errs.WrapAs(err, errs.InvalidArgument, "invalid request", errs.Field("body", err.Error())))
		return
	}

	ctx := c.Request.Context()
	log.Add(ctx, log.Str("order_id", req.ID), log.Str("sku", req.SKU))

	price, err := a.price(ctx, req.SKU)
	if err != nil {
		_ = c.Error(errs.WrapAs(err, errs.Unavailable, "pricing unavailable"))
		return
	}

	log.Add(ctx, log.Stringer("amount", price))

	if err := a.checkStock(ctx, req.SKU); err != nil {
		_ = c.Error(err)
		return
	}

	if err := a.insert(ctx, req, price); err != nil {
		_ = c.Error(errs.Wrap(err, "create order %s", req.ID))
		return
	}

	o := order{ID: req.ID, SKU: req.SKU, Amount: price}
	c.JSON(http.StatusCreated, server.Response{Message: "order created", Data: o})
}

// getOrder reads one order.
func (a *api) getOrder(c *gin.Context) {
	var o order

	err := a.db.GetContext(c.Request.Context(), &o, `-- name: Order/Get
		SELECT id, sku, amount FROM example_orders WHERE id = $1`, c.Param("id"))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_ = c.Error(errs.Wrap(errOrderNotFound, "get order %s", c.Param("id")))
	case err != nil:
		_ = c.Error(errs.Wrap(err, "get order %s", c.Param("id")))
	default:
		c.JSON(http.StatusOK, server.Response{Message: "ok", Data: o})
	}
}

// checkStock asks the stock service over gRPC. The service's ORDER_SOLD_OUT arrives as a gRPC status with an
// ErrorInfo reason, which errs.HasCode recognises because this service declares the same code; it is then
// answered with this service's message and its 409.
func (a *api) checkStock(ctx context.Context, sku string) error {
	_, err := a.stock.Check(ctx, &stockpb.CheckRequest{Sku: sku})

	switch {
	case err == nil:
		return nil
	case errs.HasCode(err, codeSoldOut):
		return errs.WrapAs(err, codeSoldOut, "this item is sold out")
	default:
		return errs.WrapAs(err, errs.Unavailable, "stock unavailable")
	}
}

// price returns the SKU's price from the Redis cache, or asks the pricing service and caches the answer.
func (a *api) price(ctx context.Context, sku string) (decimal.Decimal, error) {
	key := "price:" + sku

	cached, err := a.rdb.Get(ctx, key).Result()
	if err == nil {
		log.Add(ctx, log.Bool("price_cached", true))
		return decimal.NewFromString(cached)
	}

	if !errors.Is(err, redis.Nil) {
		log.Warn(ctx, "price cache unavailable", log.Err(err))
	}

	price, err := a.fetchPrice(ctx, sku)
	if err != nil {
		return decimal.Decimal{}, err
	}

	a.rdb.Set(ctx, key, price.String(), priceTTL) // best effort

	return price, nil
}

// fetchPrice calls the pricing service through the titen HTTP client (retries, breaker, request ID forwarding).
func (a *api) fetchPrice(ctx context.Context, sku string) (decimal.Decimal, error) {
	ctx = client.WithRoute(ctx, "/pricing/:sku") // the template labels spans and metrics, never the raw path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.pricingURL+"/pricing/"+sku, nil)
	if err != nil {
		return decimal.Decimal{}, err
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return decimal.Decimal{}, client.RedactError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if err := client.CheckStatus(resp); err != nil {
		return decimal.Decimal{}, err
	}

	var body struct {
		Data struct {
			Price decimal.Decimal `json:"price"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return decimal.Decimal{}, errs.Wrap(err, "decode price")
	}

	return body.Data.Price, nil
}

// insert stores the order and enqueues its confirmation job in the same transaction: the job exists only if the
// order does (upsert, so retries are harmless). One span covers the transaction, named after the business step;
// each query inside already gets its own span, named after its "-- name:" comment.
func (a *api) insert(ctx context.Context, req createOrderRequest, price decimal.Decimal) error {
	ctx, span := titen.Start(ctx, "Order.Create")
	defer span.End()

	tx, err := a.db.BeginTxx(ctx, nil)
	if err != nil {
		return titen.Fail(span, err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `-- name: Order/Upsert
		INSERT INTO example_orders (id, sku, amount) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET amount = EXCLUDED.amount`, req.ID, req.SKU, price)
	if err != nil {
		return titen.Fail(span, err)
	}

	if _, err := a.jobs.InsertTx(ctx, tx.Tx, confirmArgs{OrderID: req.ID}, nil); err != nil {
		return titen.Fail(span, err)
	}

	return titen.Fail(span, tx.Commit())
}

// pricing is the fake downstream: "broken" answers 503 so the client retries and gives up.
func pricing(c *gin.Context) {
	if c.Param("sku") == "broken" {
		c.JSON(http.StatusServiceUnavailable, server.Response{Message: "pricing down"})
		return
	}

	c.JSON(http.StatusOK, server.Response{Message: "ok", Data: gin.H{"price": "125000.50"}})
}

// slow sleeps for ?ms=N, to show slow requests being kept by the tail sampler.
func slow(c *gin.Context) {
	ms, _ := strconv.Atoi(c.Query("ms"))

	select {
	case <-time.After(time.Duration(ms) * time.Millisecond):
	case <-c.Request.Context().Done():
	}

	c.JSON(http.StatusOK, server.Response{Message: "ok", Data: gin.H{"slept_ms": ms}})
}

// boom panics, to show recovery: a JSON 500, an error log line with the stack, and a kept trace.
func boom(*gin.Context) {
	panic("order index corrupted")
}
