package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// defaultCORSMaxAge is how long browsers cache a preflight unless CORS.MaxAge says otherwise.
const defaultCORSMaxAge = 10 * time.Minute

// CORS configures cross-origin requests. CORS is off unless WithCORS or WithCORSConfig is used.
type CORS struct {
	// AllowedOrigins are exact origins ("https://app.example.com"). "*" allows any origin, but then
	// credentials are never allowed: a wildcard is never combined with Access-Control-Allow-Credentials.
	AllowedOrigins []string

	// AllowedMethods default to GET, HEAD, POST, PUT, PATCH, DELETE.
	AllowedMethods []string

	// AllowedHeaders default to Accept, Authorization, Content-Type, X-Request-Id.
	AllowedHeaders []string

	// ExposedHeaders lets browsers read these response headers (X-Request-Id and X-Trace-Id are always exposed).
	ExposedHeaders []string

	// MaxAge is how long browsers cache a preflight (default 10m).
	MaxAge time.Duration

	// AllowCredentials allows cookies and Authorization from the listed origins (ignored with "*").
	AllowCredentials bool
}

// corsPolicy is the compiled CORS config, with header values joined once.
type corsPolicy struct {
	origins     map[string]struct{}
	methods     string
	headers     string
	exposed     string
	maxAge      string
	any         bool
	credentials bool
}

func newCORSPolicy(c CORS) *corsPolicy {
	p := &corsPolicy{origins: map[string]struct{}{}}
	for _, o := range c.AllowedOrigins {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "*" {
			p.any = true
			continue
		}

		p.origins[strings.ToLower(o)] = struct{}{}
	}

	defaultMethods := []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
	}
	defaultHeaders := []string{"Accept", "Authorization", "Content-Type", RequestIDHeader}

	p.credentials = c.AllowCredentials && !p.any
	p.methods = strings.Join(orDefault(c.AllowedMethods, defaultMethods), ", ")
	p.headers = strings.Join(orDefault(c.AllowedHeaders, defaultHeaders), ", ")
	p.exposed = strings.Join(append([]string{RequestIDHeader, TraceIDHeader}, c.ExposedHeaders...), ", ")

	maxAge := c.MaxAge
	if maxAge <= 0 {
		maxAge = defaultCORSMaxAge
	}

	p.maxAge = strconv.Itoa(int(maxAge.Seconds()))

	return p
}

// middleware answers preflights itself and adds the CORS headers to allowed cross-origin requests. Requests from
// other origins still reach the handler, without Allow-* headers, so the browser blocks the response.
func (p *corsPolicy) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}

		preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
		p.addVary(w.Header(), preflight)

		switch {
		case !p.allowed(origin) && preflight:
			w.WriteHeader(http.StatusNoContent) // no Allow-* headers: the browser blocks the request
		case !p.allowed(origin):
			next.ServeHTTP(w, r)
		case preflight:
			p.allowOrigin(w.Header(), origin)
			p.answerPreflight(w)
		default:
			p.allowOrigin(w.Header(), origin)
			w.Header().Set("Access-Control-Expose-Headers", p.exposed)
			next.ServeHTTP(w, r)
		}
	})
}

func (p *corsPolicy) allowed(origin string) bool {
	if p.any {
		return true
	}

	_, ok := p.origins[strings.ToLower(origin)]

	return ok
}

func (*corsPolicy) addVary(h http.Header, preflight bool) {
	h.Add("Vary", "Origin")
	if preflight {
		h.Add("Vary", "Access-Control-Request-Method")
		h.Add("Vary", "Access-Control-Request-Headers")
	}
}

func (p *corsPolicy) allowOrigin(h http.Header, origin string) {
	if p.any {
		h.Set("Access-Control-Allow-Origin", "*")
	} else {
		h.Set("Access-Control-Allow-Origin", origin)
	}

	if p.credentials {
		h.Set("Access-Control-Allow-Credentials", "true")
	}
}

func (p *corsPolicy) answerPreflight(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Methods", p.methods)
	h.Set("Access-Control-Allow-Headers", p.headers)
	h.Set("Access-Control-Max-Age", p.maxAge)
	w.WriteHeader(http.StatusNoContent)
}

func orDefault(v, def []string) []string {
	if len(v) == 0 {
		return def
	}

	return v
}
