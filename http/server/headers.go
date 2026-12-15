package server

import "net/http"

const hstsHeaderName = "Strict-Transport-Security"

// defaultSecurityHeaders is the JSON API profile. X-XSS-Protection is deliberately absent (deprecated).
var defaultSecurityHeaders = [][2]string{
	{"X-Content-Type-Options", "nosniff"},
	{"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'"},
	{"X-Frame-Options", "DENY"},
	{"Referrer-Policy", "no-referrer"},
	{"Cross-Origin-Resource-Policy", "same-origin"},
	{"Cross-Origin-Opener-Policy", "same-origin"},
	{"Cache-Control", "no-store"},
}

// headerKV is one precomputed response header.
type headerKV struct {
	key string
	val []string // shared across responses; cap == len so an Add by a handler copies instead of writing into it
}

// securityHeaders sets the security headers before the handler runs, so a route can still override or delete them.
func (s *stack) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		for _, kv := range s.secHeaders {
			h[kv.key] = kv.val[:1:1]
		}

		if s.hsts != nil && (s.cfg.hsts || r.TLS != nil) {
			h[hstsHeaderName] = s.hsts[:1:1]
		}

		next.ServeHTTP(w, r)
	})
}

// buildSecurityHeaders merges the defaults with WithSecurityHeader overrides; an empty override removes a header.
func buildSecurityHeaders(overrides map[string]string) []headerKV {
	var out []headerKV
	for _, kv := range defaultSecurityHeaders {
		key, val := http.CanonicalHeaderKey(kv[0]), kv[1]
		if v, ok := overrides[key]; ok {
			val = v
		}

		if val != "" {
			out = append(out, headerKV{key: key, val: []string{val}})
		}
	}

	for key, val := range overrides {
		if val != "" && !isDefaultHeader(key) {
			out = append(out, headerKV{key: key, val: []string{val}})
		}
	}

	return out
}

// buildHSTS returns the Strict-Transport-Security value, or nil when an override removed it.
func buildHSTS(overrides map[string]string) []string {
	v, ok := overrides[hstsHeaderName]
	if !ok {
		return []string{HSTSValue}
	}

	if v == "" {
		return nil
	}

	return []string{v}
}

func isDefaultHeader(key string) bool {
	for _, kv := range defaultSecurityHeaders {
		if http.CanonicalHeaderKey(kv[0]) == key {
			return true
		}
	}

	return key == hstsHeaderName
}
