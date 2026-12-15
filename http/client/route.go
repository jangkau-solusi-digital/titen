package client

import (
	"context"
	"net/http"
)

// routeKey carries the route template set by WithRoute.
type routeKey struct{}

// WithRoute returns a copy of ctx that tells the client which route template the request calls, for example
// "/users/{id}". The client records it as url.template on spans and metrics, and names the CLIENT span
// "GET /users/{id}", so dashboards can break latency, errors and retries down per downstream endpoint:
//
//	ctx = client.WithRoute(ctx, "/users/{id}")
//	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/users/"+id, nil)
//
// Pass a template, never the real path: the value becomes a metric attribute, so it must come from a small,
// fixed set. Without WithRoute the attribute is left out (titen never falls back to the raw path).
func WithRoute(ctx context.Context, template string) context.Context {
	return context.WithValue(ctx, routeKey{}, template)
}

// routeOf returns the route template set with WithRoute on r's context, or "".
func routeOf(r *http.Request) string {
	route, _ := r.Context().Value(routeKey{}).(string)
	return route
}
