package titengin_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
)

// A complete service: telemetry first, then the engine, then http/server to serve and drain it. This is the
// README's main.go.
func Example() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop() // a deferred stop would be skipped by os.Exit

	if err != nil {
		log.Error(ctx, "server stopped", log.Err(err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	tel, err := titen.Setup(ctx)
	if err != nil {
		return errs.Wrap(err, "set up telemetry")
	}
	defer func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) }()

	opts := []server.Option{server.WithTrustedProxies("10.0.0.0/8")}

	r := titengin.New(opts...) //nolint:contextcheck // builds an engine; request contexts come from the server
	r.GET("/orders/:id", func(c *gin.Context) {
		log.Add(c, log.Str("order_id", c.Param("id"))) // on the request's log line
		c.JSON(http.StatusOK, gin.H{"id": c.Param("id")})
	})

	return server.New(r, opts...).Run(ctx) // :8080 + admin :9090 until SIGTERM
}

// New returns a ready engine; served on its own (here through httptest) it still runs the full titen stack.
func ExampleNew() {
	r := titengin.New()
	r.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ping", nil))
	fmt.Println(rec.Code, rec.Body.String(), rec.Header().Get("X-Frame-Options"))
	// Output: 200 pong DENY
}

// Custom rules apply to both binding and validate tags.
func ExampleRegisterValidation() {
	titengin.New() // installs the validator

	err := titengin.RegisterValidation("sku", func(fl validator.FieldLevel) bool {
		return strings.HasPrefix(fl.Field().String(), "SKU-")
	})
	fmt.Println(err)
	// Output: <nil>
}

// huma v2 mounts on a titengin engine through humagin; serve the engine with http/server as usual.
func Example_huma() {
	r := titengin.New()
	api := humagin.New(r, huma.DefaultConfig("Orders API", "1.0.0"))
	registerGreet(api)

	srv := server.New(r) // then srv.Run(ctx)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/greet/Sekar", nil))
	fmt.Println(rec.Code, strings.TrimSpace(rec.Body.String()))
	// Output: 200 {"$schema":"https://example.com/schemas/GreetOutputBody.json","message":"Hello, Sekar"}
}

// Binding errors use JSON field names, so they can go back to the client as they are.
func ExampleNew_validation() {
	type signup struct {
		Email string `json:"email" binding:"required,email"`
	}

	r := titengin.New()
	r.POST("/signup", func(c *gin.Context) {
		var req signup
		if err := c.ShouldBindJSON(&req); err != nil {
			fmt.Println(err)
			c.Status(http.StatusUnprocessableEntity)
			return
		}
		c.Status(http.StatusCreated)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(`{"email":"nope"}`)))
	fmt.Println(rec.Code)
	// Output:
	// Key: 'signup.email' Error:Field validation for 'email' failed on the 'email' tag
	// 422
}
