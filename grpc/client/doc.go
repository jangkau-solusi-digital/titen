// Package grpcclient gives you an outbound gRPC client that's ready for production the moment you create it.
// It's a connection your generated clients take as is, and it comes with timeouts, safe retries with backoff, a
// circuit breaker, optional rate limiting (in-process or shared across replicas), client-side load balancing,
// request ID forwarding, OpenTelemetry spans and metrics, and logs that never contain metadata or payloads. You
// don't have to pass a single option, except [WithInsecure] for plaintext.
//
// # Quick start
//
// Call [titen.Setup] first, then build one connection per downstream with [New], name it, and keep it around:
//
//	import (
//		"context"
//		"fmt"
//
//		"example.com/orders/gen/orderspb"
//
//		grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
//	)
//
//	func run(ctx context.Context) error {
//		conn, err := grpcclient.New("dns:///orders-headless.default.svc.cluster.local:50051",
//			grpcclient.WithName("orders"),
//			grpcclient.WithInsecure(), // in-cluster plaintext; the default is TLS
//		)
//		if err != nil {
//			return err
//		}
//		defer func() { _ = grpcclient.Shutdown(context.WithoutCancel(ctx), conn) }()
//
//		orders := orderspb.NewOrdersClient(conn) // *Conn is a grpc.ClientConnInterface
//
//		order, err := orders.GetOrder(ctx, &orderspb.GetOrderRequest{Id: "o_1"})
//		if err != nil {
//			return err // a status error; errors.Is(err, grpcclient.ErrCircuitOpen) works too
//		}
//		fmt.Println(order.GetStatus())
//
//		return nil
//	}
//
// Build the connection after titen.Setup: the OpenTelemetry stats handler binds its instruments when the
// connection is built. Reuse it: the breaker, retry budget and HTTP/2 connections live inside the [Conn], so a new
// one per call forgets them and pays a handshake every time.
//
// # How a call flows
//
// A unary call goes through these layers, outermost first:
//
//   - request ID: copies [titen.RequestID] into the x-request-id metadata (see Request IDs);
//   - total timeout: 15s, or the caller's deadline if that's sooner;
//   - rate limit: off unless you set one; waits for a slot, or fails with [ErrRateLimited] when no slot comes
//     before the deadline;
//   - circuit breaker: one per connection; fails fast with [ErrCircuitOpen] while open, and sees each logical call
//     once, after retries;
//   - retry: each attempt gets a 5s timeout; a failed attempt is sent again, after the backoff or the server's
//     pushback, when the call is safe to retry, the code is retryable, and attempts, budget and time are left;
//   - your interceptors ([WithUnaryInterceptor]), once per attempt;
//   - the otelgrpc stats handler: one CLIENT span per attempt and rpc.client.call.duration;
//   - HTTP/2 over a round_robin balanced connection.
//
// The call ends with the response or a status error. Streams take the same path without the timeouts and retries:
// they are often long-lived, so give them a deadline through their context, and they can't be replayed. The rate
// limit and breaker apply when the stream opens; the breaker hears the stream's final status when it ends.
//
// # Configuration
//
// Every setting is an [Option] passed to [New]; options only tune the defaults, so leave out what you don't need:
//
//	import (
//		"time"
//
//		grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
//		"github.com/jangkau-solusi-digital/titen/resilience/breaker"
//		"github.com/jangkau-solusi-digital/titen/resilience/retry"
//	)
//
//	func dialOrders(target string) (*grpcclient.Conn, error) {
//		return grpcclient.New(target,
//			grpcclient.WithName("orders"),
//			grpcclient.WithRetry(retry.Config{MaxAttempts: 4}),
//			grpcclient.WithBreaker(breaker.Config{OpenTimeout: 10 * time.Second}),
//			grpcclient.WithRateLimit(50, 10),
//			grpcclient.WithTimeout(2*time.Second, 6*time.Second), // per attempt, total
//		)
//	}
//
// The retry and breaker settings are the shared [retry.Config] and [breaker.Config] from titen's resilience
// module, the same types the HTTP client and Kafka module take. Fields left at zero keep their defaults, so you only
// set what you change.
//
// Escape hatches: [WithDialOption] for any grpc.DialOption (authority, custom resolvers, per-RPC credentials),
// [WithUnaryInterceptor] and [WithStreamInterceptor] (they run inside titen's chain, once per attempt), and
// [Conn.ClientConn] for the underlying *grpc.ClientConn.
//
// # Naming the downstream
//
// Give each connection a name with [WithName]. It's recorded as service.peer.name on every span, metric and log
// line, which is what dashboards and alerts group by. Without a name, service.peer.name is the target's host. The
// method needs no help: rpc.method ("orders.v1.Orders/GetOrder") comes from the call itself, so latency, errors and
// retries break down per method out of the box.
//
// # Load balancing
//
// gRPC multiplexes every call over one long-lived HTTP/2 connection. With grpc-go's default policy (pick_first) and a
// Kubernetes Service in front, that one connection lands on one pod, and it gets all your traffic for as long as the
// connection lives. titen's default service config ([DefaultServiceConfig]) uses round_robin instead, which spreads
// calls over every address the resolver returns. Point the target at a headless Service with the dns resolver, so
// the resolver sees every pod:
//
//	grpcclient.New("dns:///orders-headless.default.svc.cluster.local:50051")
//
// A regular (ClusterIP) Service resolves to one virtual IP, so round_robin has a single address to work with. On
// the server side, titen's grpc/server closes connections after about 30 minutes, so clients re-resolve and new pods
// get traffic. [WithServiceConfig] replaces the default.
//
// # Retries
//
// Retries are on, with 3 attempts, and only for unary calls that are safe to send twice, so the server never ends up
// doing the work twice. A call is safe when:
//
//   - the method's proto declares it: rpc GetOrder(...) returns (...) { option idempotency_level =
//     NO_SIDE_EFFECTS; } (or IDEMPOTENT), read once per method from the descriptors generated code registers;
//   - it's listed with [WithIdempotentMethods], for protos you can't annotate;
//   - or the call carries an idempotency key the server deduplicates on ([WithIdempotencyKey]).
//
// The client retries Unavailable and ResourceExhausted ([WithRetryCodes] changes the list) and attempts that hit the
// per-attempt timeout. It doesn't retry Internal or Unknown, because the server may already have done the work, and
// it never retries once the caller's deadline or the total timeout is gone. Backoff grows from 100ms to 2s with
// full jitter. A server can ask for a delay instead: a grpc-retry-pushback-ms trailer (gRFC A6; a negative value
// stops the retries) or a google.rpc.RetryInfo detail in the error, which titen's grpc/server sends when it sheds
// load. Either replaces the backoff, capped at 10s. A retry that would land past the deadline isn't made: you get
// the last error instead. A budget (10 retries plus 20% of calls per 10s) keeps a struggling downstream from getting
// 3× the traffic. grpc-go's own retries are turned off, so the two never multiply.
//
//	conn, err := grpcclient.New(target,
//		grpcclient.WithRetry(retry.Config{MaxAttempts: 4}), // other fields keep their defaults
//		grpcclient.WithIdempotentMethods("/orders.v1.Orders/GetOrder"),
//	)
//
// Mark a create call as retryable with a key the server understands:
//
//	ctx = grpcclient.WithIdempotencyKey(ctx, orderID)
//
// # Circuit breaker
//
// Each connection gets a breaker. It opens when at least 50% of at least 20 calls in a rolling 10s window failed,
// then rejects calls right away with [ErrCircuitOpen]. After 30s it lets 3 probe calls through: if they all succeed
// it closes, if one fails it opens again. Only Unavailable, Internal, Unknown, DataLoss and DeadlineExceeded count
// as failures. InvalidArgument, NotFound and friends are the caller's problem, and a call its caller cancelled says
// nothing about the downstream. Tune it with [WithBreaker], or turn it off with [WithoutBreaker]:
//
//	conn, err := grpcclient.New(target,
//		grpcclient.WithBreaker(breaker.Config{OpenTimeout: 10 * time.Second}),
//	)
//
// # Rate limiting
//
// Off by default. [WithRateLimit] is the simple in-process version:
//
//	conn, err := grpcclient.New(target, grpcclient.WithRateLimit(50, 10)) // 50 calls/s, bursts of 10
//
// The client waits for a slot instead of failing: when the limiter says no, it sleeps for the limiter's
// Result.RetryAfter and asks again. If the next slot would land past the call's deadline, it gives up at once with
// [ErrRateLimited].
//
// An in-process limit only holds inside one process: five replicas at 50 calls/s send 250 calls/s downstream. When
// a partner gives your whole service one quota, use a shared limiter with [WithRateLimiter], for example the
// Redis/Valkey one from github.com/jangkau-solusi-digital/titen/db/redis. Anything that implements [ratelimit.Limiter] works:
//
//	import (
//		"github.com/redis/go-redis/v9"
//
//		titenredis "github.com/jangkau-solusi-digital/titen/db/redis"
//		grpcclient "github.com/jangkau-solusi-digital/titen/grpc/client"
//		"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
//	)
//
//	func dialPartner(rdb *redis.Client) (*grpcclient.Conn, error) {
//		limiter := titenredis.NewLimiter(rdb, ratelimit.PerSecond(50, 10)) // 50 calls/s for the whole fleet
//
//		return grpcclient.New("dns:///partner.example.com:443",
//			grpcclient.WithName("partner"),
//			grpcclient.WithRateLimiter(limiter),
//		)
//	}
//
// Calls are limited per key, and the default key is the target, so every replica shares one quota per downstream.
// [WithRateLimitKey] changes it (per tenant, per method); keep the key space bounded. If the limiter itself fails
// (Redis down), the call goes out anyway: the error is logged (at most once a second) and counted in
// titen.grpc.client.ratelimit.errors. Use [WithRateLimitFailClosed] to fail those calls instead.
//
// # Request IDs
//
// One ID should follow a request across services. When the context carries one ([titen.RequestID], which titen's
// servers set for every incoming request), the client sends it as x-request-id metadata, unless the call already
// has that key. Turn it off with [WithoutRequestIDForwarding], for example when calling a third party that shouldn't
// see your IDs.
//
// # Errors
//
// Every error is a gRPC status error, so [status.Code] works on all of them. The ones titen produces without
// reaching the server also match a sentinel with errors.Is:
//
//   - [ErrCircuitOpen] (codes.Unavailable): the breaker is open or out of half-open probes; the call wasn't sent.
//   - [ErrRateLimited] (codes.ResourceExhausted): no rate-limit slot before the deadline, the context ended while
//     waiting, or the limiter failed and you chose fail closed.
//   - [ErrClientClosed] (codes.Canceled): the call started after [Shutdown]; it wasn't sent.
//
// Everything else comes from grpc-go: the server's status, or DeadlineExceeded and Canceled for timeouts and
// callers that gave up.
//
// titen's errs package reads every one of them too: [errs.CodeOf] maps the gRPC code, and [errs.NameOf] and
// [errs.HasCode] see a downstream's custom code, which titen's grpc/server sends as the reason of a
// google.rpc.ErrorInfo detail. Declare the same code in the calling service to match it:
//
//	import (
//		"context"
//
//		"example.com/stock/gen/stockpb"
//
//		"github.com/jangkau-solusi-digital/titen/errs"
//	)
//
//	var codeSoldOut = errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))
//
//	func reserve(ctx context.Context, stock stockpb.StockClient, sku string) error {
//		_, err := stock.Reserve(ctx, &stockpb.ReserveRequest{Sku: sku})
//		if errs.HasCode(err, codeSoldOut) {
//			return errs.WrapAs(err, codeSoldOut, "this item is sold out") // this service's message, 409
//		}
//
//		return errs.Wrap(err, "reserve %s", sku)
//	}
//
// A downstream's code isn't adopted on its own: a caller that returns the error as is answers with the code's
// generic message ("failed precondition"), never the downstream's text.
//
// # Defaults
//
// Every default has a test that fails if it changes.
//
//   - Credentials: TLS 1.2 or newer with the system roots, so nothing leaves the pod in plaintext by accident.
//     [WithInsecure] for plaintext (in-cluster, or a mesh that adds mTLS), [WithTransportCredentials] for a private
//     CA or client certificates.
//   - Per-attempt timeout: 5s for unary calls ([DefaultAttemptTimeout]), so a hung attempt is retried while time is
//     left. Total timeout: 15s ([DefaultTotalTimeout]), unless the context's deadline is sooner, so a caller without
//     a deadline never hangs. [WithTimeout] changes them; a negative value turns one off.
//   - Streams: no deadline, because they are often meant to stay open. Set one on the stream's context.
//   - Retries: on, 3 attempts, only for unary calls that are safe to repeat, on Unavailable, ResourceExhausted
//     ([DefaultRetryCodes]) and attempt timeouts; not Internal or Unknown, where the server may have done the work.
//     [WithRetry], [WithRetryCodes], [WithoutRetry].
//   - Backoff: exponential from 100ms to 2s with full jitter, so retrying clients don't hit the server in step
//     (retry.Config.BaseDelay, MaxDelay).
//   - Server pushback: grpc-retry-pushback-ms or RetryInfo replaces the backoff, capped at 10s so a confused
//     server can't park calls (retry.Config.MaxRetryAfter).
//   - Retry budget: 10 retries plus 20% of calls per 10s window, so retries can't multiply the load on a
//     struggling downstream (retry.Config.BudgetRatio, below 0 disables; BudgetMin; BudgetWindow).
//   - Circuit breaker: on, one per connection; opens at 50% failures or more over at least 20 calls in a rolling
//     10s window, half-open after 30s with 3 probes, so a dead downstream fails fast instead of eating every
//     caller's timeout. [WithBreaker], [WithoutBreaker].
//   - Rate limit: off, since only you know a downstream's quota. Default key: the target, so replicas sharing a
//     limiter share one quota. Limiter errors fail open (logged at most once a second, counted), so a broken
//     limiter store doesn't take the integration down. [WithRateLimit], [WithRateLimiter], [WithRateLimitKey],
//     [WithRateLimitFailClosed].
//   - Load balancing: round_robin ([DefaultServiceConfig]), because pick_first pins every call to one pod
//     ([WithServiceConfig]).
//   - Response message size: 4 MiB ([DefaultMaxRecvMsgSize], gRPC's own default, set explicitly;
//     [WithMaxRecvMsgSize]).
//   - Keepalive pings: off. Servers close connections that ping more often than their enforcement policy allows
//     (grpc-go's default is once per 5 minutes), so pings are opt-in with [WithKeepalive].
//   - Request ID forwarding: on, as x-request-id, so one ID follows a request ([WithoutRequestIDForwarding]).
//   - Downstream name: none, so service.peer.name is the target host ([WithName]).
//   - Shutdown waits up to 5s for in-flight calls ([DefaultShutdownTimeout]; a sooner ctx deadline wins), well
//     inside a Kubernetes termination grace period ([WithShutdownTimeout]).
//
// # Telemetry
//
// Spans: one CLIENT span per attempt from otelgrpc, named after the method ("orders.v1.Orders/GetOrder"), with
// rpc.method, rpc.response.status_code, service.peer.name, server.address and server.port, and
// titen.grpc.client.resend_count on resends. Decisions are span events on the caller's span:
// titen.grpc.client.retry, titen.grpc.client.retry.skipped, titen.grpc.client.breaker.rejected and
// titen.grpc.client.ratelimit.wait.
//
// Tail sampling: when the server's response metadata carries titen-trace-keep: 1 (titen's grpc/server sets it on
// traces it kept), the client calls [titen.KeepTrace], so the caller's trace survives tail sampling too.
//
// Metrics, all in the [ScopeName] scope except otelgrpc's:
//
//   - rpc.client.call.duration: histogram in seconds, from otelgrpc, one point per attempt; semconv attributes plus
//     service.peer.name.
//   - titen.grpc.client.retry.attempts: counter of retry decisions; call attributes and outcome (retried,
//     budget_exhausted or deadline).
//   - titen.grpc.client.breaker.state: gauge, 0 closed, 1 half-open, 2 open; server.address and service.peer.name.
//   - titen.grpc.client.breaker.rejections: counter of calls the breaker refused; call attributes.
//   - titen.grpc.client.ratelimit.wait: histogram in seconds of the time spent waiting for the limiter; call
//     attributes and outcome (ok or error).
//   - titen.grpc.client.ratelimit.errors: counter of limiter failures; server.address, service.peer.name and
//     outcome (fail_open or fail_closed).
//
// Call attributes are server.address, service.peer.name and rpc.method, all bounded. server.address is always the
// target's host, never the resolved address: with round_robin that's a different pod IP on every call, which would
// make an unbounded metric attribute. In Prometheus a legend of "[{{service_peer_name}}] {{rpc_method}}" reads
// "[orders] orders.v1.Orders/GetOrder".
//
// Logs: a debug line per call ("grpc call"), a warn line per retry ("grpc call retry") and an error line when a call
// finally fails with a code that blames the downstream ("grpc call failed": Unavailable, Internal, Unknown,
// DataLoss, DeadlineExceeded, Unimplemented, ResourceExhausted), each with service_peer_name, rpc_method, grpc_code
// (the canonical name, such as UNAVAILABLE, matching rpc.response.status_code on metrics), attempts and duration_ms.
// A warn line (at most once a second) reports a failing rate limiter, and another one each breaker state change.
// Metadata values and messages are never logged.
//
// # Shutdown
//
// Shut the connection down after your server has drained and before you close databases and telemetry:
//
//	defer grpcclient.Shutdown(context.WithoutCancel(ctx), conn)
//
// New calls then fail fast with [ErrClientClosed], in-flight calls get up to 5s to finish (a stream is in flight
// until RecvMsg returns its final status or its context ends), and then the connection is closed, which cancels
// anything still running. Calls that were still running are reported in the returned error.
//
// The order for a whole service: servers (they drain in Run), then HTTP and gRPC clients, then databases, then
// telemetry.
//
// # Performance
//
// A unary call to an in-memory server (bufconn), with OTel globals left as no-ops, on one CPU:
//
//   - plain grpc.NewClient: about 22µs and 152 allocations per call;
//   - plus otelgrpc's stats handler: about 35µs and 184 allocations;
//   - the full titen chain (retry, breaker, request ID, call log line): about 50µs and 219 allocations.
//
// Against a real network hop (0.5ms or more in-cluster) the whole chain is a few percent of a call.
//
// # Gotchas
//
//   - TLS is the default. Talking plaintext to an in-cluster service without WithInsecure fails with Unavailable
//     and a handshake error.
//   - round_robin needs several addresses: use the dns:/// scheme with a headless Service.
//   - Read a stream to the end (or cancel its context). Until then it counts as in flight for Shutdown, like a gRPC
//     stream that was never finished leaks its goroutine.
//   - Retries happen inside the breaker, so three failed attempts count as one failure.
//   - Don't add a retryPolicy to WithServiceConfig: grpc-go retries are turned off so titen's are the only ones.
//   - Timeouts are context deadlines, and gRPC sends them to the server (grpc-timeout), so a titen server stops
//     working on a call its client has already given up on.
package grpcclient
