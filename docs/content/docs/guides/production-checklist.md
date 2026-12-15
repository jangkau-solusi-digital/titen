---
title: Production checklist
weight: 9
---

Ten minutes before the first deploy, so the dashboards, traces and shutdowns work on day one.

- [ ] Call `titen.Setup` **first**: clients, pools and servers bind to the telemetry providers when they're built.
- [ ] Defer each shutdown right after building the thing it shuts down, so they run in the
  [right order](../shutdown).
- [ ] Build one [`http/client`](../../packages/http/client) (or [`grpc/client`](../../packages/grpc/client)
  connection) per downstream and reuse it: breakers, retry budgets and connection pools live in the client.
- [ ] Name things so dashboards are readable: `client.WithName("payments")` and
  `client.WithRoute(ctx, "/users/{id}")` for HTTP calls, `grpcclient.WithName("payments")`, a
  `-- name: User/FindByEmail` comment on each query, `titenredis.WithName("cache")`.
- [ ] Log transport errors with `client.RedactError(err)`: net/http puts the raw URL, query secrets included, in its
  errors.
- [ ] Return [`errs`](../../packages/core/errs) errors from handlers, and keep internal details out of the messages
  given to `New`, `Define` and `WrapAs`: clients see them.
- [ ] Set `OTEL_EXPORTER_OTLP_ENDPOINT` and `TITEN_ENV` in every environment.
- [ ] Set `terminationGracePeriodSeconds: 45` on Kubernetes, or lower the [shutdown budgets](../shutdown).
- [ ] Promote `service.name`, `service.instance.id`, `service.version` and `deployment.environment.name` to metric
  labels, so the [service dashboard](../../operations/dashboard) can filter on them.
- [ ] Ship stdout to Loki with `service_name` and `deployment_environment_name` labels
  ([Alloy config](../../operations/log-shipping)).
