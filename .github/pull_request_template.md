<!--
Thanks for contributing to titen! 🙌

The PR title becomes the commit on main and the changelog entry, so use a Conventional Commit:
    feat(http/client): add hedging        fix(db/pgx): bound the slow-query log        docs(core): explain sampling
Breaking change? Add "!" after the scope and a "BREAKING CHANGE:" note below.

Delete any section or checklist item that doesn't apply.
-->

## What This Changes

<!-- One or two sentences: what does titen do differently after this PR? -->

Closes #<!-- issue number -->

## Why

<!-- The problem, the user it helps, or the bug it fixes. Link the discussion if there was one. -->

## How It Works

<!-- The approach, and alternatives you rejected. Diagrams welcome. -->

## Type of Change

- [ ] 🐛 Bug fix (`fix`)
- [ ] ✨ New feature or option (`feat`)
- [ ] 🧩 New integration module
- [ ] ⚙️ Changed default (explain why in the module's `doc.go`)
- [ ] 💥 Breaking change (`!` in the title + migration notes below)
- [ ] 📝 Docs only
- [ ] 🔧 Tooling, CI, refactor or dependencies

## Modules Touched

<!-- Tick every module whose code or go.mod changes. -->

- [ ] core (`titen`, `log`, `group`, `internal/`)
- [ ] `http/server` · [ ] `http/client` · [ ] `http/gin`
- [ ] `grpc/server` · [ ] `grpc/client`
- [ ] `db/pgx` · [ ] `db/sqlx` · [ ] `db/redis`
- [ ] `queue/kafka` · [ ] `queue/river` · [ ] `queue/cron`
- [ ] `resilience` (`ratelimit`, `retry`, `breaker`)
- [ ] `titentest` · [ ] `examples` / `e2e` · [ ] `deploy` (dashboards, Alloy)

## How I Tested It

<!--
Paste the end of `make check` and anything else that proves it works: new tests, e2e runs, screenshots of
spans/metrics/dashboards, benchmark summaries (before → after).
-->

```sh
make check
…
✅ all gates passed
```

## Checklist

### Always

- [ ] `make check` passes locally (build, tidy, format, lint, betteralign, vet, govulncheck, race tests)
- [ ] Tests cover the change (and prove the bug is fixed, for a `fix`)
- [ ] Docs updated: `doc.go`, the module README, and `example_test.go` where the API changed
- [ ] The PR title is a Conventional Commit

### Defaults and API

- [ ] Zero options is still production-safe
- [ ] Every new or changed default has a test that fails if it changes, and is in the README defaults table
- [ ] Changed defaults are explained in the module's `doc.go` (what changed and why)
- [ ] New exported identifiers have doc comments; no accidental public API

### Telemetry

- [ ] Span, attribute and metric names follow OpenTelemetry semantic conventions (`titen.*` for titen-only signals)
- [ ] Metric labels are bounded: route templates, never raw paths, IDs, URLs or SQL
- [ ] No secrets, tokens, personal data, SQL arguments or query-string secrets in spans, logs or errors
- [ ] Request ID and trace context still flow across any boundary this touches
- [ ] The Grafana dashboard is updated if metrics were added or renamed

### New Integration Module

- [ ] Lives under the right area (`http/`, `db/`, `queue/`, `resilience/`) with its own `go.mod` and a `go.work` entry
- [ ] Builds on the library's official OTel instrumentation where one exists
- [ ] Has a bounded `Shutdown(ctx, …)`
- [ ] Listed in the root README module table

## Breaking Changes and Migration

<!-- Only for breaking changes: what users must change, with a before/after snippet. -->

## Notes for Reviewers

<!-- Anything you're unsure about, or where you'd like a second opinion. Mention it if a large part was AI-generated. -->
