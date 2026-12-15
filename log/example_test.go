package log_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

// fieldPrinter prints the given fields of each JSON log line, leaving out timestamps and trace IDs so the
// example output is stable.
type fieldPrinter []string

func (keys fieldPrinter) Write(p []byte) (int, error) {
	var line map[string]any
	if err := json.Unmarshal(p, &line); err != nil {
		return 0, err
	}

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if v, ok := line[k]; ok {
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
	}

	fmt.Println(strings.Join(parts, " "))

	return len(p), nil
}

func Example() {
	restore := log.Replace(log.New(log.Config{
		Writer: fieldPrinter{"level", "message", "order_id", "took_ms"},
	}))
	defer restore()

	ctx := context.Background()

	log.Info(ctx, "order created", log.Str("order_id", "o_1"))
	log.Warn(ctx, "slow PSP", log.Str("order_id", "o_1"), log.Dur("took_ms", 1500*time.Millisecond))

	// Output:
	// level=info message=order created order_id=o_1
	// level=warn message=slow PSP order_id=o_1 took_ms=1500
}

func ExampleWith() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"message", "order_id", "user_id"}}))
	defer restore()

	// The http/server middleware (or titen.Run) creates the bag for each request.
	reqCtx := log.NewBag(context.Background())

	// Deep in the handler: scope the logger to this order.
	ctx := log.With(reqCtx, log.Str("order_id", "o_1"), log.Int64("user_id", 7))
	log.Info(ctx, "reserving stock")

	// When the request ends, its summary line has the With fields too.
	log.AppendBag(reqCtx, log.Summary(reqCtx, log.InfoLevel)).Msg("request finished")

	// Output:
	// message=reserving stock order_id=o_1 user_id=7
	// message=request finished order_id=o_1 user_id=7
}

func ExampleAdd() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"message", "amount", "psp"}}))
	defer restore()

	reqCtx := log.NewBag(context.Background())

	// Anywhere in the call tree, even another goroutine: facts for the summary line only.
	log.Add(reqCtx, log.Str("amount", "125000.50"), log.Str("psp", "xendit"))

	log.AppendBag(reqCtx, log.Summary(reqCtx, log.InfoLevel)).Msg("request finished")

	// Output: message=request finished amount=125000.50 psp=xendit
}

func ExampleSecret() {
	type loginRequest struct {
		Email    string             `json:"email"`
		Password log.Secret[string] `json:"password"`
	}

	var req loginRequest
	_ = json.Unmarshal([]byte(`{"email":"a@b.c","password":"hunter2"}`), &req)

	out, _ := json.Marshal(req)

	fmt.Println(req.Password)
	fmt.Println(string(out))
	fmt.Println(req.Password.Value() == "hunter2")

	// Output:
	// [REDACTED]
	// {"email":"a@b.c","password":"[REDACTED]"}
	// true
}

func ExampleWithStack() {
	loadOrder := func(id string) error {
		// Capture the stack here, where the error is created, not where it is logged.
		return log.WithStack(fmt.Errorf("load order %s: %w", id, fs.ErrNotExist))
	}

	err := loadOrder("o_1")

	fmt.Println(err)
	fmt.Println(errors.Is(err, fs.ErrNotExist))

	// Output:
	// load order o_1: file does not exist
	// true
}

func ExampleError() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"level", "error"}}))
	defer restore()

	// Error lines that carry an error also get a "stack" field (left out of this output).
	log.Error(context.Background(), "charge failed", log.Err(errors.New("psp unavailable")))

	// Output: level=error error=psp unavailable
}

func ExampleNew() {
	logger := log.New(log.Config{
		Writer: fieldPrinter{"level", "message", "service"},
		Level:  new(log.WarnLevel),
		Fields: []log.Field{log.Str("service", "orders")},
	})

	restore := log.Replace(logger)
	defer restore()

	ctx := context.Background()

	log.Info(ctx, "below the level, not written")
	log.Warn(ctx, "stock running low")

	// Output: level=warn message=stock running low service=orders
}

func ExampleErr() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"level", "error", "error_code"}}))
	defer restore()

	errNotFound := errs.Define(errs.NotFound, "order not found")
	err := errs.Wrap(errNotFound, "load order %s", "o_1")

	log.Warn(context.Background(), "order lookup failed", log.Err(err))

	// Output: level=warn error=load order o_1: order not found error_code=NOT_FOUND
}

func ExampleEnabled() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"message", "cart"}, Level: new(log.InfoLevel)}))
	defer restore()

	ctx := context.Background()
	cart := []string{"sku_1", "sku_2"}

	if log.Enabled(ctx, log.DebugLevel) {
		log.Debug(ctx, "cart", log.Str("cart", strings.Join(cart, ","))) // only built when debug is on
	}

	fmt.Println("debug enabled:", log.Enabled(ctx, log.DebugLevel))

	// Output: debug enabled: false
}

func ExampleCtx() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"message", "payload"}}))
	defer restore()

	ctx := context.Background()
	body := []byte(`{"id":"evt_1"}`)

	log.Ctx(ctx).Info().Ctx(ctx).RawJSON("payload", body).Msg("webhook received")

	// Output: message=webhook received payload=map[id:evt_1]
}

func ExampleSlog() {
	restore := log.Replace(log.New(log.Config{Writer: fieldPrinter{"level", "message", "attempt"}}))
	defer restore()

	logger := log.Slog() // hand it to a library that logs with log/slog
	logger.Info("retrying", "attempt", 2)

	// Output: level=info message=retrying attempt=2
}
