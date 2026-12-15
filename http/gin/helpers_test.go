package titengin_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	titengin "github.com/jangkau-solusi-digital/titen/http/gin"
	"github.com/jangkau-solusi-digital/titen/http/server"
	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

// engineModes are the two ways an engine is served: behind http/server (the normal setup) or on its own.
var engineModes = []string{"behind http/server", "standalone"}

type createOrder struct {
	Email  string `json:"email"  validate:"required,email"`
	Amount int    `binding:"gt=0" json:"amount"`
}

type greetInput struct {
	Name string `maxLength:"20" path:"name"`
}

type greetOutput struct {
	Body struct {
		Message string `json:"message"`
	}
}

func registerGreet(api huma.API) {
	huma.Get(api, "/greet/{name}", func(ctx context.Context, in *greetInput) (*greetOutput, error) {
		log.Add(ctx, log.Str("greeted", in.Name))
		out := &greetOutput{}
		out.Body.Message = "Hello, " + in.Name

		return out, nil
	})
}

func routes(r *gin.Engine) {
	r.GET("/orders/:id", func(c *gin.Context) {
		log.Add(c.Request.Context(), log.Str("order_id", c.Param("id")))
		c.Header("X-Client-Ip-Seen", c.ClientIP())
		c.JSON(http.StatusOK, gin.H{"id": c.Param("id")})
	})
	r.POST("/orders", postOrder)
	r.POST("/login", func(c *gin.Context) {
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"email": req.Email, "token": "tok-123"})
	})
	r.GET("/stream", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		for range 2 {
			_, _ = c.Writer.WriteString("data: tick\n\n")
			c.Writer.Flush()
		}
	})
	r.DELETE("/orders/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/boom", func(*gin.Context) { panic("secret panic value") })
	r.GET("/slow", func(c *gin.Context) {
		select {
		case <-c.Done():
		case <-time.After(5 * time.Second):
			c.Status(http.StatusOK)
		}
	})
	r.GET("/fail", func(c *gin.Context) { c.Status(http.StatusBadGateway) })
}

// postOrder binds a createOrder and answers 422 with the failed field:tag pairs, 400 for malformed JSON.
func postOrder(c *gin.Context) {
	var req createOrder
	if err := c.ShouldBindJSON(&req); err != nil {
		var verrs validator.ValidationErrors
		if errors.As(err, &verrs) {
			fields := make([]string, 0, len(verrs))
			for _, fe := range verrs {
				fields = append(fields, fe.Field()+":"+fe.Tag())
			}
			c.JSON(http.StatusUnprocessableEntity, gin.H{"fields": fields})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.Status(http.StatusCreated)
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

// setupEngineTest builds an engine with the test routes, served as mode says.
func setupEngineTest(t *testing.T, mode string, opts ...server.Option) (*titentest.T, http.Handler) {
	t.Helper()

	tt := titentest.New(t)
	r := titengin.New(opts...)
	routes(r)
	if mode == "standalone" {
		return tt, r
	}

	return tt, server.New(r, append(opts, server.WithoutAdmin())...).Handler()
}
