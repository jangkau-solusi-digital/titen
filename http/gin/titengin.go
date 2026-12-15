package titengin

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/jangkau-solusi-digital/titen/http/server"
)

// setupGlobals guards gin's process-wide settings, applied by the first New.
var setupGlobals sync.Once

// Option configures New. It is http/server's option type: pass the same options to titengin.New and server.New
// (they matter to the engine only when it is served without http/server).
type Option = server.Option

// ginCtxKey carries the *gin.Context through the titen stack in standalone mode.
type ginCtxKey struct{}

// New returns gin.New() configured for production:
//   - titen middleware (see the package doc), with the route template reported for span names and http.route;
//   - SetTrustedProxies(nil): gin never trusts X-Forwarded-For itself. c.ClientIP() returns the IP that http/server
//     decided to trust (WithTrustedProxies), read from server.ClientIPHeader, which the middleware always overwrites;
//   - ContextWithFallback, so a *gin.Context passed as a context.Context carries the request deadline and trace;
//   - request binding validates both binding:"..." and validate:"..." tags and rejects unknown JSON fields.
//
// The last point and gin's release mode (unless GIN_MODE is set) are process-wide gin settings, applied once.
func New(opts ...Option) *gin.Engine {
	setupGlobals.Do(setGinGlobals)

	r := gin.New()
	_ = r.SetTrustedProxies(nil) // nil can't fail to parse
	r.TrustedPlatform = server.ClientIPHeader
	r.ContextWithFallback = true
	r.Use(Middleware(opts...))

	return r
}

// Middleware is the titen gin middleware that New installs. Behind titen/http/server it only reports the route;
// otherwise it runs server.Middleware around the rest of the gin chain.
func Middleware(opts ...Option) gin.HandlerFunc {
	stack := server.Middleware(opts...)(http.HandlerFunc(runChain))

	return func(c *gin.Context) {
		ctx := c.Request.Context()
		if server.Instrumented(ctx) {
			reportRoute(c)
			return
		}

		c.Request = c.Request.WithContext(context.WithValue(ctx, ginCtxKey{}, c))
		stack.ServeHTTP(c.Writer, c.Request)
		c.Abort() // the chain ran inside the stack, or the stack answered (413, 503, preflight) and it must not run
	}
}

// reportRoute is the whole middleware behind http/server: the server's stack already ran, so it only names the
// route, answers errors the handler attached with c.Error, and covers one gap in gin's deadline handling.
func reportRoute(c *gin.Context) {
	ctx := c.Request.Context()
	server.SetRoute(ctx, c.FullPath())

	c.Next()

	switch {
	case c.Writer.Written():
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		// gin writes 200 for a handler that wrote nothing, before http/server's deadline layer could answer.
		server.WriteError(c.Writer, c.Request, http.StatusServiceUnavailable, "request timed out")
	case len(c.Errors) > 0:
		server.WriteErr(c.Writer, c.Request, c.Errors.Last().Err)
	}
}

// runChain runs the rest of the gin chain inside the titen stack (standalone mode), with gin's writes routed
// through the stack's response writer.
func runChain(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Context().Value(ginCtxKey{}).(*gin.Context)
	server.SetRoute(r.Context(), c.FullPath())

	orig := c.Writer
	gw := &writer{ResponseWriter: orig, w: w}
	c.Request = r
	c.Writer = gw
	defer func() { c.Writer = orig }()

	c.Next()

	if !orig.Written() && len(c.Errors) > 0 {
		server.WriteErr(gw, c.Request, c.Errors.Last().Err)
		return
	}

	if !orig.Written() && orig.Status() != http.StatusOK {
		// c.Status(204) without a body: gin would only write it after this middleware returns, too late for
		// the stack's status, KeepHeader and log line.
		gw.WriteHeaderNow()
	}
}

// setGinGlobals applies gin's process-wide settings: release mode, the dual-tag validator and strict JSON.
func setGinGlobals() {
	if os.Getenv(gin.EnvGinMode) == "" {
		gin.SetMode(gin.ReleaseMode) // debug mode prints every route and a warning to stdout
	}

	binding.Validator = newValidator()
	binding.EnableDecoderDisallowUnknownFields = true
}
