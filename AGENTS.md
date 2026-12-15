# AGENTS.md

Instructions for AI coding agents (Claude Code reads this via `CLAUDE.md`). Humans: see `README.md` and
`CONTRIBUTING.md`.

## Commands

Never run `go` on the host. The Makefile runs every Go command in a throwaway `golang:1.27.5` container (repo mounted at
the same path, `go.work` active, module and build caches in Docker volumes). `make` lists all targets.

| Task | Command |
|---|---|
| All gates, fixing what's mechanical (tidy, format, betteralign, then build, lint, vet, govulncheck, race tests) | `make ci` |
| All gates, read-only (what CI and the pre-push hook run) | `make check` |
| Tests / lint / vet for one module | `make test PKG=./db/redis/...` · `make lint PKG=./db/redis/...` · `make vet PKG=./db/redis/...` |
| Markdown and Mermaid diagrams | `make docs-lint` (markdownlint, then renders every diagram) · `make docs-fix` |
| Docs site (Hugo + Hextra in `docs/`) | `make docs` (generate package pages, build, check links) · `make docs-serve` |
| Any other go command | `make go ARGS="test -run TestX -v ./http/client/"` · `make shell` for an interactive shell |
| Benchmarks | `make bench PKG=./http/client BENCH=Chain`; don't commit raw output, put a summary in the module docs |
| Local services for integration tests | Postgres 18 at `TITEN_TEST_PG_DSN` (default `postgres://bench:bench@127.0.0.1:55432/titen?sslmode=disable`), Redis/Valkey at `TITEN_TEST_REDIS_ADDR` (default `127.0.0.1:56379`); tests skip when unreachable |

**Before you say a change is done:** `make check` must pass.

## Layout and module rules

- Root = core module `github.com/jangkau-solusi-digital/titen`. The root package holds public API only
  (Setup, `Run`, spans, request IDs, sampling options); its machinery lives in `internal/` (`runtimemetrics`,
  `tailsample`, ...). Core packages: `log`, `group`, `errs`.
- Keep the repo root clean: tool configs in `.config/` (golangci, mockery, markdownlint, mise, `versions.yaml`), Makefile
  targets in `tools/make/*.mk`, scripts and the docs generator in `tools/`, the docs site in `docs/`, the end-to-end
  checker in `test/e2e/`, tool binaries and build output in the gitignored `.cache/`.
- Integrations are grouped by area, one Go module per directory: `http/{server,client,gin}`, `grpc/{server,client}`,
  `db/{pgx,sqlx,redis}`, `queue/{kafka,river,cron}`, plus `resilience/` (packages `ratelimit`, `retry`, `breaker`) and
  `titentest/` at the root. A new integration goes in the matching area (add an area only when none fits), with its own
  `go.mod`, an entry in `go.work`, and `require … v0.0.0-00010101000000-000000000000` plus a `replace` (relative path)
  for every titen module it uses, until the first tagged release.
- Package name = folder name (`server`, `client`, `kafka`, `cron`), except where it would clash with the wrapped
  library or another titen package: `titengin`, `titenpgx`, `titensqlx`, `titenredis`, `titenriver`, `grpcserver`,
  `grpcclient`. Error strings start with the package's role (`"http client: …"`, `"kafka: …"`, `"titenpgx: …"`).
- Modules depend on core (and `resilience`); between integrations only `http/gin` → `http/server` and `db/sqlx` →
  `db/pgx`.
- Shared code goes in the core module's `internal/` (`otelx`, `weakmap`, and what `http/*` and `grpc/*` share: `admin`,
  `envelope`, `redact`, `reqid`, `guard`, ...): Go's internal rule allows it because every module path shares the
  `github.com/jangkau-solusi-digital/titen` prefix.

## Conventions

- **Defaults first:** zero options must be production-safe, and each module's `doc.go` explains why each default is what
  it is. Every default has a test that fails if it changes.
- Functional options: `New(opts ...Option)`; options override, never enable safety. Expose escape hatches (`Unwrap`,
  `HTTPServer()`).
- OTel semantic conventions (semconv v1.43.0) for span names, attributes, metric names and units (seconds). titen-only
  signals: `titen.*`.
- Metric instruments: use `internal/otelx` lazy instruments (they follow the global MeterProvider, which titentest
  swaps). Bounded attributes only (route templates, `_OTHER` for unknown methods, never raw paths, IDs or URLs on
  metrics).
- Logging: `github.com/jangkau-solusi-digital/titen/log` message-first with typed fields (`log.Info(ctx, "msg", log.Str(...))`,
  never `log.Any` on hot paths, all keys snake_case), `log.Enabled` to skip costly fields, `log.Event` only for
  hand-built lines, `log.NewBag`/`log.AppendBag` for canonical lines. No PII or secrets in spans/logs; redact URLs,
  headers, SQL args by default.
- Errors: return titen `errs` errors from handlers (`errs.Define` for sentinels, `errs.New`, `errs.WrapAs` to classify
  a lower-level error) and add context with `errs.Wrap`, not `fmt.Errorf`; servers answer from the code
  (`server.WriteErr`, gin's `c.Error`, the gRPC server on its own). Never put internal details in a client-safe message.
  `fmt.Errorf` is only for wrapping two errors with `%w` (`errs.Wrap` keeps one cause), and in `resilience`, which
  can't import `errs`.
- Tests: testify with `assert` (not `require`), `Test<Struct>_<Method>`, given-when-then case names, tables with
  nested `args`/`want`, one `setup<Struct>Test` per file, `assert.AnError`, no comments in test bodies, `t.Parallel()`
  at both levels. Exception: tests using `titentest.New(t)`, `t.Setenv`, `log.Replace` or fixed ports swap process
  state, so they aren't parallel (say why once, in the file's package comment). Mocks are generated with `make mocks`
  from `.config/mockery.yml` into the consuming module's `internal/mocks/`, never hand-written.
- **Documentation:** every package has a `doc.go` holding its full package documentation (overview, quick start,
  defaults, telemetry, caveats; use Go doc headings `# Heading`, tab-indented code, `-` lists). No package comment in
  any other file. Every exported identifier (including methods of unexported types that implement interfaces) has a doc
  comment. Lint enforces this (revive `exported` + `package-comments`; the `comments` exclusion preset stays off). Each
  module also has a short `README.md` (pitch, install, minimal example, links); the repo root `README.md` lists every
  module. `tools/docgen` renders `doc.go`, doc comments and examples into the docs site, so never copy package docs into
  a README or a page under `docs/content/`.

## Code style (reviewers read this code: make it easy)

- **KISS, DRY, SOLID:** small functions with one job (aim ≤ 40 lines; extract named helpers), no duplicated logic across
  files or modules (shared helpers → `internal/`), depend on small interfaces, options over flags.
- **File layout per package:** `doc.go` (package docs only) · `types.go` (types, interfaces and constants used by more
  than one file) · one file per concern (`options.go`, `server.go`, `middleware.go`, ...) · `*_test.go` mirroring them ·
  `example_test.go`. Code shared by several modules lives in `internal/` of the core module.
- **Order inside a file:** constants → variables → types → constructors (`New...`) → exported methods → unexported
  methods → helpers. Methods grouped by receiver. Options sorted alphabetically in `options.go`.
- **Readable bodies:** separate logical steps with a blank line (setup / validation / work / result); early returns over
  nesting; no clever one-liners that pack several statements on a line (one-line accessor methods are fine).
- **Structs** are field-aligned (`betteralign -apply`, gate 4); comments on fields explain units and defaults.
- Comments explain *why*. No references to research notes, agents, tickets or benchmarks environments in code comments.

## Documentation style (godoc and READMEs)

- **Tone:** casual, friendly, concrete. Lead with what the reader gets and a copy-pasteable example; explain the why
  briefly.
- **doc.go structure:** one-paragraph pitch → `# Quick start` (runnable snippet) → task-oriented sections
  (`# Configuration`, `# Defaults`, `# Telemetry`, `# Shutdown`, `# Testing`, `# Gotchas`) → nothing unrelated to using
  the package.
- **Examples:** every module has `example_test.go` with `Example`, `ExampleNew` and examples for main options, so
  pkg.go.dev shows them next to the API. Examples must compile (and run when they have `// Output:`).
- **Snippets** (doc.go, READMEs, guides): open with the import block as goimports writes it, with the explicit name
  where the package name differs from the folder (`titengin "github.com/jangkau-solusi-digital/titen/http/gin"`), and wrap
  statements in `func run(ctx context.Context) error` so `return err` is valid. One `go get` per line. Code lines stay
  under ~100 columns: break long calls one argument per line.
- **READMEs:** every published module has one (it's what GitHub shows for the folder); `test/e2e` and `tools/` don't.
  H1 is the import path tail, then badges, a short pitch, `## Install`, `## Quick start` (a complete `package main`
  whose body matches the module's `Example`, so `make test` compiles it) and `## Documentation` links to the docs site
  and pkg.go.dev. Defaults tables and long explanations live in `doc.go`. No sandbox/VM details or research notes.
- **Guides** (`docs/content/docs/`): only what spans packages (sampling, shutdown order, dashboards, configuration).

## Pinned versions and traps

Go 1.27.5 · OTel v1.47.0 / contrib v0.72.0 · semconv v1.43.0 · zerolog v1.35.1 · gin v1.12.0 · pgx v5.11.0 · sqlx v1.4.0
· otelpgx v0.13.0 · gobreaker v2.4.0 · backoff v5.0.3 · go-redis v9.23.0 · River v0.49.0 · gocron v2.22.0 · franz-go
v1.22.1 (kotel v1.7.1).

- zerolog `Event`/`Logger` methods have pointer receivers: assign before chaining (`l := zerolog.New(w); l.Info()`).
- semconv v1.43: `DeploymentEnvironmentNameKey.String(v)` (no helper func).
- `tracetest.InMemoryExporter.Shutdown` clears spans: `ForceFlush` before reading.
- gin: `SetTrustedProxies(nil)` unless configured; validator must be wired to both `binding` and `validate` tags.
- gin-contrib/timeout is banned (data race, swallows panics). Use a context deadline middleware.
- go-redis: `ContextTimeoutEnabled: true`, `MaxRetries` explicit (0 means 3); redisotel `WithDBStatement(false)`.
- backoff v5 retries for 15 minutes by default: always set `WithMaxTries` and `WithMaxElapsedTime`.
- Create http/client/pgx/sqlx/http/server objects **after** `titen.Setup`: otelhttp/otelpgx bind the MeterProvider at
  construction.
- Never write zerolog package globals outside `log.Setup`; tests use `log.Replace(log.New(...))`.
- `client.Do` errors embed the raw URL (net/http `*url.Error`): log them through `client.RedactURL`.
- govulncheck `-scan symbol` needs several GB of memory for the gin/http modules: use `-scan module`. GO-2026-5932
  (x/crypto/openpgp, no fix) is a known false positive: nothing imports openpgp.
