// Package admin is the admin side shared by titen's servers: readiness (dependency checks plus the draining flag)
// and the admin HTTP server with /livez, /readyz, /debug/pprof and /metrics. The HTTP and gRPC servers both use
// it, so probes behave the same whatever a service speaks. It is not public API.
//
// /livez never checks dependencies: a database blip must not restart every pod. /readyz runs the checks (each
// bounded by CheckTimeout, results cached for a second, so probes never stampede a dependency), lists them by name
// with "up" or "down", and answers 503 while draining. A check's error never reaches the response, since it can
// name internal hosts and addresses; readiness changes are logged with the errors instead.
package admin
