// Package grpcserver gives you a production-ready gRPC server in one line. Register your services and you get
// keepalive and connection-age settings that work behind Kubernetes, panic recovery, request IDs, OpenTelemetry
// spans and metrics, one structured log line per call, unary deadlines, load shedding, an optional (distributed)
// rate limit, the standard health service driven by your readiness checks, a separate admin port for probes and
// pprof, and graceful draining. Zero options is safe to ship; options only tune it. It's the gRPC twin of titen's
// http/server: same defaults, same log fields, same admin endpoints.
//
// # Quick start
//
// Set up telemetry first (the server binds to the providers [titen.Setup] installs), register your services, then
// run until the context is cancelled:
//
//	import (
//		"context"
//
//		"example.com/orders/gen/orderspb"
//		"github.com/jackc/pgx/v5/pgxpool"
//
//		"github.com/jangkau-solusi-digital/titen"
//		grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
//	)
//
//	func run(ctx context.Context, pool *pgxpool.Pool, orders orderspb.OrdersServer) error {
//		tel, err := titen.Setup(ctx)
//		if err != nil {
//			return err
//		}
//		defer func() { _ = tel.Shutdown(context.Background()) }()
//
//		srv := grpcserver.New(grpcserver.WithReadinessCheck("postgres", pool.Ping))
//		orderspb.RegisterOrdersServer(srv, orders) // *Server is a grpc.ServiceRegistrar
//
//		return srv.Run(ctx) // :50051 + admin :9090 until ctx is cancelled, then drains
//	}
//
// # Handlers
//
// A handler's context carries the call's logger and request ID, and an error built with titen's errs package
// becomes the right status:
//
//	import (
//		"context"
//
//		"example.com/orders/gen/orderspb"
//
//		"github.com/jangkau-solusi-digital/titen/errs"
//		grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
//		"github.com/jangkau-solusi-digital/titen/log"
//	)
//
//	var ErrOrderNotFound = errs.Define(errs.NotFound, "order not found")
//
//	type Service struct {
//		orderspb.UnimplementedOrdersServer
//		orders map[string]*orderspb.Order
//	}
//
//	func (s *Service) GetOrder(ctx context.Context, req *orderspb.GetOrderRequest) (*orderspb.Order, error) {
//		ctx = log.With(ctx, log.Str("tenant", req.GetTenant())) // every line below, and the call's line
//		log.Add(ctx, log.Str("order_id", req.GetId()))          // only the call's line
//
//		order, ok := s.orders[req.GetId()]
//		if !ok {
//			return nil, errs.Wrap(ErrOrderNotFound, "load order %s", req.GetId()) // NOT_FOUND, a warn line
//		}
//
//		log.Info(ctx, "order loaded", log.Str("client_ip", grpcserver.ClientIP(ctx)))
//
//		return order, nil
//	}
//
// The request ID ([RequestID], also titen.RequestID) is the incoming x-request-id or a fresh UUIDv7. It's on every
// log line written with the call's context, and titen's HTTP and gRPC clients forward it downstream as
// x-request-id. [ClientIP] is the TCP peer, or the x-forwarded-for client when the peer is a trusted proxy.
//
// # Errors
//
// Return errors built with titen's errs package and the server answers from their code: the gRPC code, the
// client-safe message, BadRequest field violations for [errs.Field] problems and, for a custom code, a
// google.rpc.ErrorInfo whose reason is the code's name and whose domain is the gRPC service ("stock.v1.Stock"):
//
//   - a status error returned as is (status.Error) passes through: the handler chose the code and message;
//   - a wrapped status error sends the wrapped status, not the wrapper's text;
//   - a context error (the handler gave up because of its deadline) becomes DEADLINE_EXCEEDED or CANCELLED;
//   - any other plain error becomes INTERNAL "internal error": its text, which can name hosts or queries, never
//     reaches the caller.
//
// The rpc line gets the full error, its error_code and its stack.
//
// # Configuration
//
// Every setting is an [Option] passed to [New]. Options win over environment variables, which win over the defaults:
//
//	srv := grpcserver.New(
//		grpcserver.WithAddr(":50052"),
//		grpcserver.WithRequestTimeout(3*time.Second),
//		grpcserver.WithReadinessCheck("postgres", pool.Ping),
//		grpcserver.WithTrustedProxies("10.0.0.0/8"),
//	)
//
// The environment variables are TITEN_GRPC_ADDR (a bare port like "50052" works too), TITEN_ADMIN_ADDR,
// TITEN_MAX_IN_FLIGHT, TITEN_DRAIN_DELAY, TITEN_DRAIN_TIMEOUT and TITEN_ENV (dev mode for local, dev or
// development).
//
// Escape hatches: [Server.GRPCServer] returns the underlying *grpc.Server, [Server.AdminHandler] the admin handler
// (for httptest), and [WithServerOption] passes any grpc.ServerOption after titen's own, so it wins: credentials,
// other keepalive settings, a send size limit. Add interceptors with [WithUnaryInterceptor] and
// [WithStreamInterceptor] instead: they run inside titen's chain, so they see the request ID, the deadline and the
// logger, and a panic in them is recovered.
//
// # Defaults
//
// Every default has a test that fails if it changes.
//
//   - Address :50051 ([DefaultAddr], [WithAddr], TITEN_GRPC_ADDR), gRPC's conventional port.
//   - Admin address :9090 ([DefaultAdminAddr], [WithAdminAddr], TITEN_ADMIN_ADDR, [WithoutAdmin]): probes, pprof and
//     metrics on their own port, never exposed with the API.
//   - Handshake timeout 5s ([DefaultConnectionTimeout]): a peer that connects and stalls is dropped instead of
//     holding a goroutine.
//   - Largest accepted message 4 MiB ([DefaultMaxRecvMsgSize], [WithMaxRecvMsgSize]), gRPC's own default set
//     explicitly; larger ones fail with RESOURCE_EXHAUSTED before the handler runs.
//   - Idle connections are closed after 5m ([DefaultMaxConnectionIdle]), so idle clients don't pin file
//     descriptors.
//   - Every connection is closed after about 30m ([DefaultMaxConnectionAge], with ±10% jitter) and a 15s grace for
//     calls in flight ([DefaultMaxConnectionAgeGrace]): gRPC clients keep one connection per backend, so without it
//     new replicas never get traffic from existing clients.
//   - Peers are pinged after 1m of silence and dropped if they don't answer within 20s ([DefaultKeepaliveTime],
//     [DefaultKeepaliveTimeout]), so a vanished node is found in under 90s.
//   - Clients may ping every 10s at most, even without calls in flight ([DefaultKeepaliveMinTime]); gRPC's own 5
//     minutes breaks clients that ping every 10–30s. WithServerOption(grpc.KeepaliveParams(...)) and
//     grpc.KeepaliveEnforcementPolicy override the keepalive settings.
//   - Unary deadline 10s ([DefaultRequestTimeout], [WithRequestTimeout]), or the caller's sooner one, so a stuck
//     dependency can't hold a handler forever. Streams get none: they are often meant to stay open.
//   - In-flight limit 256 × GOMAXPROCS ([DefaultInFlightPerCPU], [WithMaxInFlight], TITEN_MAX_IN_FLIGHT): an
//     overloaded pod sheds calls instead of queueing until it runs out of memory.
//   - Request IDs: a valid incoming x-request-id, else a time-ordered UUIDv7 ([WithRequestIDGenerator]).
//   - Shutdown: drain delay 5s ([DefaultDrainDelay], TITEN_DRAIN_DELAY), then a 25s budget
//     ([DefaultShutdownTimeout], TITEN_DRAIN_TIMEOUT); together they fit Kubernetes' default 30s grace period.
//     [WithDrain] wins over both.
//   - Trusted proxies: none, so x-forwarded-for is ignored and a client can't pick its own IP ([WithTrustedProxies]).
//     An invalid CIDR makes Run return an error before listening.
//   - Payload logging and the reflection service: on in dev mode (TITEN_ENV=local|dev|development), off otherwise,
//     because rendering messages costs a marshal per call and reflection hands your API surface to anyone who can
//     reach the port ([WithPayloadLogging], [WithoutPayloadLogging], [WithReflection], [WithoutReflection]).
//   - Health service: on ([WithoutHealthService]).
//   - Rate limit: off, since only you know your quota ([WithRateLimit], [WithRateLimiter]). Default key: the trusted
//     client IP ([WithRateLimitKey]). Limiter failures fail open ([WithRateLimitFailClosed]), so an outage of the
//     limiter's store doesn't take the API down.
//
// # Interceptor order
//
// The OpenTelemetry stats handler (otelgrpc) wraps every call. Inside it, outermost first:
//
//  1. Request ID: a valid incoming x-request-id (1 to 128 of [A-Za-z0-9._:-]) or a fresh UUIDv7, echoed in the
//     response header metadata and set on the span as titen.request.id ([RequestIDAttr]), with the trusted client
//     IP as client.address, so a log line and its trace share the same ID. The header metadata also carries the
//     trace ID in x-trace-id ([TraceIDMetadata]), the trace_id of the call's log lines.
//  2. Canonical log line: one "rpc" line per call (see Telemetry).
//  3. Recovery: INTERNAL "internal error" without the panic value, an error line with the stack, span status Error
//     and an exception event. A second recovery outside everything catches panics in the interceptors themselves.
//  4. Deadline (unary calls only).
//  5. Bulkhead: a semaphore on calls in flight; when full a call waits at most 20ms, then fails with UNAVAILABLE and
//     a RetryInfo detail of 1s, which clients may retry against another replica.
//  6. Rate limit, only with WithRateLimit or WithRateLimiter: RESOURCE_EXHAUSTED with the limiter's RetryInfo.
//  7. Your interceptors (WithUnaryInterceptor, WithStreamInterceptor), then your handler.
//
// Health checks and reflection skip the line, the span and the protections: probes must never be shed under load,
// or a busy pod gets restarted, and they would flood the logs.
//
// # Telemetry
//
// Spans: otelgrpc starts a server span named "{package.Service}/{Method}" with rpc.method, and titen adds
// titen.request.id and client.address.
//
// Metrics:
//
//   - rpc.server.call.duration: histogram in seconds from otelgrpc, with rpc.response.status_code.
//   - titen.grpc.server.rejected: counter of calls the protections refused, by titen.reason (overloaded,
//     rate_limit, rate_limit_unavailable or timeout).
//   - titen.grpc.server.active_calls: calls holding an in-flight slot.
//   - titen.ratelimit.errors: counter of limiter failures, by titen.fail_mode (open or closed).
//
// Logs: one "rpc" line per call with rpc_service, rpc_method, grpc_code, duration_ms, client_ip, request_id,
// trace_id, error (the status message) and every log.Add / log.With field; streams add messages_received and
// messages_sent, and a failing rate limiter adds rate_limit_error. grpc_code is the canonical name
// (FAILED_PRECONDITION), the same value as rpc.response.status_code on metrics and spans, so one search works
// everywhere. The level is info for OK, error for the codes OpenTelemetry counts as server errors (UNKNOWN,
// DEADLINE_EXCEEDED, UNIMPLEMENTED, INTERNAL, UNAVAILABLE, DATA_LOSS), and warn for the rest.
//
// Tail sampling: calls that fail with a server error, or whose trace the tail sampler already keeps, carry the
// titen-trace-keep trailer ([KeepMetadata]), so a titen client keeps the caller's side of the trace too.
//
// # Health and readiness
//
// The standard grpc.health.v1 Health service is registered for you and follows the readiness checks
// ([WithReadinessCheck]): the server (service "") and every registered service are SERVING when all checks pass,
// NOT_SERVING when one fails or the server drains, and unknown services get NOT_FOUND. Kubernetes gRPC probes, Envoy
// and grpc-go's client-side health checking all speak it, so a probe is just:
//
//	readinessProbe:
//	  grpc:
//	    port: 50051
//
// Watch re-evaluates every second. The admin port serves the same readiness over HTTP, like titen's http/server:
// /livez (no dependency checks: a database blip must not restart every pod), /readyz (each check gets 1s, results
// are cached for 1s, 503 while draining), /debug/pprof/* and, with [WithMetricsHandler], /metrics. /readyz names
// each check and whether it's up but never its error, which can name internal hosts; failing checks are logged
// instead.
//
// # Rate limiting
//
// The quick version is in memory, per client IP, per replica:
//
//	grpcserver.New(grpcserver.WithRateLimit(100, 20)) // 100 calls/s, bursts of 20
//
// For a limit across the fleet, plug in a shared limiter (anything implementing [ratelimit.Limiter]), such as the
// Redis/Valkey one from the db/redis module, and choose what to count per:
//
//	import (
//		"context"
//		"strings"
//
//		"github.com/redis/go-redis/v9"
//		"google.golang.org/grpc/metadata"
//
//		titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
//		grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	func newServer(rdb *redis.Client) *grpcserver.Server {
//		perAPIKey := func(ctx context.Context, _ string) string {
//			md, _ := metadata.FromIncomingContext(ctx)
//			return strings.Join(md.Get("x-api-key"), "")
//		}
//
//		return grpcserver.New(
//			grpcserver.WithRateLimiter(titenredis.NewLimiter(rdb, ratelimit.PerMinute(600, 50))),
//			grpcserver.WithRateLimitKey(perAPIKey),
//			grpcserver.WithRateLimitFailClosed(), // refuse traffic while Redis is down
//		)
//	}
//
// A key func returning "" exempts the call. When the limiter itself fails (Redis down), the call goes through: the
// error is counted in titen.ratelimit.errors and lands on the canonical line as rate_limit_error. Add
// WithRateLimitFailClosed to fail those calls with UNAVAILABLE instead.
//
// # Payload logging
//
// With payload logging on (the default in dev mode, or [WithPayloadLogging] anywhere) the canonical line also gets:
//
//   - request_metadata: an allowlist, by default user-agent, content-type and x-request-id, under snake_case keys
//     (user_agent, content_type, x_request_id). authorization, proxy-authorization, cookie and set-cookie are
//     never logged, even if listed; keys with sensitive names (x-api-key, x-auth-token) show "[REDACTED]".
//   - request_message and response_message, for unary calls: the messages as JSON with their proto field names,
//     cut at 4 KiB (request_message_truncated / response_message_truncated say so). Streams log messages_received
//     and messages_sent instead.
//   - Redaction: values of fields whose name contains password, passwd, secret, token, authorization, api_key,
//     otp, pin, cvv, card_number, nik or npwp become "[REDACTED]" (case-insensitive, ignoring "_" and "-";
//     [PayloadLogConfig].RedactKeys adds more). These are the same keys http/server redacts.
//
// A line then looks like this:
//
//	{
//	  "level": "info",
//	  "message": "rpc",
//	  "rpc_service": "acme.orders.v1.Orders",
//	  "rpc_method": "acme.orders.v1.Orders/CreateOrder",
//	  "grpc_code": "OK",
//	  "request_metadata": {"user_agent": "grpc-go/1.83.2"},
//	  "request_message": {"customer_id": "c_1", "card_number": "[REDACTED]"},
//	  "response_message": {"order_id": "o_1"}
//	}
//
// Rendering a message costs a marshal per call, which is why it's off in production unless you ask for it.
//
// # Client IPs behind a proxy
//
// The client IP is the TCP peer. Behind Envoy or a gRPC-aware ingress that is the proxy, so list the proxies with
// [WithTrustedProxies]: x-forwarded-for is then walked from the right and the first untrusted hop is the client, the
// same rule as titen's http/server. Without trusted proxies the metadata is never read, so a client can't pick its
// own IP to dodge a rate limit.
//
// # Shutdown
//
// When the context passed to [Server.Run] is cancelled (SIGTERM from Kubernetes, say):
//
//  1. the health service reports NOT_SERVING and /readyz answers 503;
//  2. the server keeps serving for the drain delay (5s), so probes, health watchers and load balancers move
//     traffic away;
//  3. a graceful stop lets calls in flight finish within the budget (25s), ending open health Watch calls so they
//     don't hold it, and cuts the calls still running after it;
//  4. the admin server stops (at most 1s, never past the budget), and Run returns.
//
// Run returns at most delay + budget (default 30s) after cancellation, with context.DeadlineExceeded if calls had to
// be cut. The server is the first thing to stop. After Run returns, close your clients, then the databases, then
// telemetry (titen.Telemetry.Shutdown).
//
// # Testing
//
// Serve the underlying server on an in-memory listener (google.golang.org/grpc/test/bufconn), call it with a real
// client, and let titentest assert the spans, metrics and log lines it produced:
//
//	import (
//		"context"
//		"net"
//		"testing"
//
//		"example.com/orders/gen/orderspb"
//		"google.golang.org/grpc"
//		"google.golang.org/grpc/codes"
//		"google.golang.org/grpc/credentials/insecure"
//		"google.golang.org/grpc/status"
//		"google.golang.org/grpc/test/bufconn"
//
//		grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
//		"github.com/jangkau-solusi-digital/titen/titentest"
//	)
//
//	func TestGetOrder(t *testing.T) {
//		tt := titentest.New(t) // before New: the stats handler binds to the providers
//
//		srv := grpcserver.New(grpcserver.WithoutAdmin())
//		orderspb.RegisterOrdersServer(srv, &Service{})
//		lis := bufconn.Listen(1 << 20)
//		go func() { _ = srv.GRPCServer().Serve(lis) }()
//		t.Cleanup(srv.GRPCServer().Stop)
//
//		conn, err := grpc.NewClient("passthrough:///bufnet",
//			grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
//				return lis.DialContext(ctx)
//			}),
//			grpc.WithTransportCredentials(insecure.NewCredentials()),
//		)
//		if err != nil {
//			t.Fatal(err)
//		}
//		t.Cleanup(func() { _ = conn.Close() })
//
//		_, err = orderspb.NewOrdersClient(conn).GetOrder(t.Context(), &orderspb.GetOrderRequest{Id: "o_1"})
//		if status.Code(err) != codes.NotFound {
//			t.Fatalf("got %v, want NotFound", err)
//		}
//
//		tt.Logs().Has("grpc_code", "NOT_FOUND").Has("order_id", "o_1")
//	}
//
// # Performance
//
// The full chain adds about 10µs and 90 allocations per unary call over a bare grpc.Server (about 19µs and 170
// allocations for the round trip over an in-memory connection), with tail sampling on and logs discarded; payload
// logging adds about 30 allocations more.
//
// # Gotchas
//
//   - Create the server after titen.Setup: otelgrpc binds its tracer and meter when the server is built.
//   - Running an http/server in the same process? Both admin ports default to :9090: give one of them WithoutAdmin
//     (the gRPC health service keeps working) or a different WithAdminAddr.
//   - Register every service before Run; gRPC refuses registrations once it serves.
//   - The unary deadline is a context deadline: handlers must pass ctx down (to the database, other clients) for
//     it to cut anything.
//   - Long-lived streams are closed when their connection reaches its maximum age (about 30m, plus the 15s grace):
//     clients should reconnect, or raise MaxConnectionAge with WithServerOption.
//   - WithRateLimit counts per replica. Use WithRateLimiter with a shared store for a fleet-wide limit.
package grpcserver
