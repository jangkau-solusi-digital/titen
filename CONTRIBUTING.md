# Contributing to titen

Thanks for wanting to make titen better! Bug reports, docs fixes, new integrations, dashboards, sharper defaults:
all of it helps. This guide gets you from "I have an idea" to a merged pull request without surprises.

> **TL;DR:** open an issue first for anything bigger than a small fix, run `make check` before you push, use a
> [Conventional Commit](https://www.conventionalcommits.org) title, and fill in the PR checklist.

## Table of Contents

- [Ways to Contribute](#ways-to-contribute)
- [Before You Start](#before-you-start)
- [Development Setup](#development-setup)
- [Making a Change](#making-a-change)
- [What We Look For](#what-we-look-for)
- [Adding a New Integration](#adding-a-new-integration)
- [Tests](#tests)
- [Documentation](#documentation)
- [Commit Messages and PR Titles](#commit-messages-and-pr-titles)
- [Pull Request Process](#pull-request-process)
- [AI-Assisted Contributions](#ai-assisted-contributions)
- [Releases](#releases)
- [Getting Help](#getting-help)

## Ways to Contribute

| You want to… | Start here |
|---|---|
| Report a bug | [Open a bug report](../../issues/new?template=bug_report.yml) |
| Suggest a feature or a better default | [Open a feature request](../../issues/new?template=feature_request.yml) |
| Propose a new integration (a library titen should support) | [Open an integration proposal](../../issues/new?template=integration.yml) |
| Ask a question or share how you use titen | [Start a discussion](../../discussions) |
| Report a security issue | **Don't open an issue.** Follow [SECURITY.md](.github/SECURITY.md) |
| Fix a typo or improve docs | Just open a PR |

Issues labelled [`good first issue`](../../labels/good%20first%20issue) are a nice way in.

## Before You Start

- **Small fixes** (typos, docs, an obvious bug with a test): go straight to a pull request.
- **Anything bigger** (a new option, a new integration, a changed default, a new metric): open an issue first so we
  can agree on the shape before you spend time on it. titen's value is its defaults, so changing one deserves a
  conversation.
- **Comment on the issue** when you pick it up, so nobody else does the same work.

Please read and follow our [Code of Conduct](.github/CODE_OF_CONDUCT.md).

## Development Setup

You need **Docker** and **make**. Every Go command runs inside a throwaway `golang:1.27.5` container, so your machine
and CI use exactly the same toolchain, and nothing is installed globally.

```sh
git clone https://github.com/jangkau-solusi-digital/titen && cd titen
make hooks        # optional but recommended: format, lint and commit-message checks on commit, all gates on push
make              # list every command
```

Prefer local tools for your editor? `mise install` gives you the pinned Go and golangci-lint (see `.config/mise.toml`), but
builds and tests still go through `make`.

| Command | What it does |
|---|---|
| `make check` | every gate, read-only: docs, build, tidy, format, lint, betteralign, vet, govulncheck, race tests (this is what CI runs) |
| `make ci` | the same gates, but fixes what's mechanical first (formatting, struct alignment, `go mod tidy`) |
| `make docs-lint` / `make docs-fix` | lint every Markdown file and render every Mermaid diagram / fix what can be fixed |
| `make test PKG=./http/client/...` | tests for one module |
| `make lint PKG=./http/client/...` | lint one module |
| `make go ARGS="test -run TestX -v ./db/pgx/"` | any go command, in the container |
| `make mocks` | regenerate the test mocks listed in `.config/mockery.yml`|
| `make proto` | regenerate the example's gRPC code |
| `make shell` | an interactive shell in the container |
| `make e2e` / `make e2e-down` | the full stack (Grafana LGTM, Postgres, Valkey, Redpanda, two example pods) with end-to-end checks|

## Making a Change

1. **Fork** the repo and create a branch from `main`: `feat/http-client-hedging`, `fix/pgx-slow-query-log`,
   `docs/readme-quick-start`.
2. **Make the change** following the [style guide](AGENTS.md) (it's written for AI agents, and works just as well for
   humans).
3. **Add or update tests**, docs and examples (see below).
4. **Run `make ci`**, then `make check`. Both must pass.
5. **Open a pull request** with a Conventional Commit title and fill in the template.

### Where Things Go

```text
titen/                 core package: Setup, Run, spans, request IDs (public API only)
├── log/ errs/ group/  core module packages
├── internal/          code shared by modules: runtime metrics, tail sampler, redaction, ...
├── http/              server/ · client/ · gin/
├── grpc/              server/ · client/
├── db/                pgx/ · sqlx/ · redis/
├── queue/             kafka/ · river/ · cron/
├── resilience/        ratelimit/ · retry/ · breaker/  (one module)
├── titentest/         in-memory telemetry for tests
├── examples/orders/   a runnable service using everything
├── test/e2e/          end-to-end checker for `make e2e`
├── deploy/            Grafana dashboard, Alloy config
├── docs/              the documentation site (Hugo + Hextra)
├── tools/             Makefile fragments, release script, docgen
└── .config/           linter, mockery, markdownlint, mise and release-version configs
```

| You're adding… | Put it in… |
|---|---|
| a new integration | its own module under the matching area (see [Adding a New Integration](#adding-a-new-integration)) |
| something two modules need | `internal/` in the core module |
| types, interfaces or constants used by several files | the package's `types.go` |
| package documentation | the package's `doc.go`, and nowhere else |
| usage examples | `example_test.go`, so they show up on pkg.go.dev |

## What We Look For

titen makes promises to the people who import it. Every change has to keep them:

**Defaults are a contract.** Zero options must be production-safe. If you add or change a default:

1. add a test that fails when the default changes,
2. document it, with the reasoning, in the module's `doc.go` (the docs site renders it),
3. call it out in the PR description, so users find it in the release notes.

**Telemetry follows OpenTelemetry semantic conventions.** Standard names and units (seconds) for spans, attributes and
metrics; titen-only signals live under `titen.*`.

**Metric labels stay bounded.** Route templates (`/orders/:id`), never raw paths, IDs, URLs or SQL. Unknown values map to
`_OTHER`. An unbounded label is a memory leak in someone's Prometheus.

**Nothing sensitive leaks.** No secrets, tokens, personal data, SQL arguments or query-string secrets in spans, logs or
errors. Redact by default; make capturing more an explicit opt-in.

**Readable code.** Small functions with one job, blank lines between logical steps, shared types in `types.go`, no
clever one-liners. Reviewers have to understand it in one read. The details are in [AGENTS.md](AGENTS.md).

**Pay only for what you import.** Don't add a dependency to a module that doesn't need it, and never make the core
module depend on an integration.

## Adding a New Integration

Integrations (a Kafka client, a job queue, a database driver) are where titen grows. Open an
[integration proposal](../../issues/new?template=integration.yml) first, then:

- [ ] Create the module in the right area: `http/`, `grpc/`, `db/`, `queue/` or `resilience/` (propose a new area only
      if none fits), with its own `go.mod` and an entry in `go.work`.
- [ ] Name the package after the folder, unless that clashes with the library you wrap (then `titen<name>`) or with
      another titen package (then prefix the area, like `grpcserver`).
- [ ] Build on the library's official OpenTelemetry instrumentation when it exists; titen adds defaults and the missing
      pieces instead of reimplementing it.
- [ ] Ship production-safe defaults, each with a test, and a `Shutdown(ctx, …)` bounded by a timeout.
- [ ] Carry the request ID and trace context across the boundary (headers, job metadata, …).
- [ ] Wrap background work in `titen.Run`, so every unit of work gets a span, a metric and one log line.
- [ ] Write `doc.go` (with the defaults), a short `README.md` and `example_test.go`.
- [ ] Add it to the module tables in the root README and the docs site, the e2e example when it makes sense, and
      the dashboard if it emits
      new metrics.

## Tests

- Use **testify** and **titentest** (assert spans, metrics and logs, including that a secret never leaks).
- One shape everywhere: `Test<Struct>_<Method>`, case names like `given a full bulkhead when a call arrives then it
  is rejected`, tables with nested `args` and `want`, `assert` rather than `require`, and `t.Parallel()` at both
  levels. Tests that use titentest, `t.Setenv` or fixed ports change process state, so they aren't parallel; say why
  in the file's package comment.
- Every default gets a test that fails when it changes.
- Integration tests talk to real services when reachable and skip otherwise:
  `TITEN_TEST_PG_DSN`, `TITEN_TEST_REDIS_ADDR`, `TITEN_TEST_KAFKA_BROKERS`. CI runs them all.
- Mocks are generated, never hand-written: add the interface to `.config/mockery.yml` and run `make mocks`. They land in
  the consuming module's `internal/mocks/`, so no module ships them.
- Benchmarks go in `bench_test.go`. Don't commit raw output; put a short summary and how to reproduce it in `doc.go`.

## Documentation

Docs are part of the change, not a follow-up:

- **Godoc:** each package's full documentation lives in its `doc.go`, in a friendly, task-oriented style: a short
  pitch, a quick start, then sections like Configuration, Defaults, Telemetry, Shutdown and Gotchas. Every exported
  identifier has a doc comment (the linter checks).
- **Examples:** runnable `Example…` functions in `example_test.go`. Add `// Output:` when the result is deterministic.
- **READMEs:** short: a pitch, install, a minimal example and links to the docs site and pkg.go.dev.
- **Guides:** anything that spans packages goes in `docs/content/docs/`. See
  [How these docs work](https://jangkau-solusi-digital.github.io/titen/docs/contributing/documentation/).

## Commit Messages and PR Titles

We squash-merge, so the **PR title becomes the commit** on `main`, the changelog entry and the input for the next
version number. Both PR titles and commits follow [Conventional Commits](https://www.conventionalcommits.org):

```text
<type>(<scope>): <summary in the imperative, lower case>
```

| Type | Use for | Version bump (v0.x) |
|---|---|---|
| `feat` | a new feature or option | minor |
| `fix` | a bug fix | patch |
| `perf` | a faster implementation | patch |
| `docs` | documentation only | none |
| `test`, `refactor`, `style`, `build`, `ci`, `chore` | everything else | none |

Scopes are module paths: `feat(http/client): add hedging`, `fix(db/pgx): bound slow-query log`,
`docs(queue/river): explain transactional enqueue`, `chore(deps): bump otel to v1.48`. Use `core` for the root module.

A **breaking change** adds `!` after the scope and a `BREAKING CHANGE:` footer explaining the migration:
`feat(http/client)!: rename WithRetry to WithRetryPolicy`.

## Pull Request Process

1. Fill in the [PR template](.github/pull_request_template.md): what changed, why, how you tested it, and the
   checklist.
2. CI runs `make check` with Postgres, Valkey and Redpanda; the PR title is checked for the Conventional Commit format.
3. A maintainer reviews, usually within a few working days. Expect questions about defaults, telemetry names and
   label cardinality: those are the parts that are hard to change later.
4. Once approved and green, a maintainer squash-merges it.

Keep PRs focused: one change per PR is much faster to review than a bundle.

## AI-Assisted Contributions

You're welcome to use AI coding assistants; titen is designed for it. [AGENTS.md](AGENTS.md) (also loaded by Claude
Code through `CLAUDE.md`) gives agents the commands, conventions and known traps. You're still the author: read and
understand every line you submit, make sure the tests prove the behaviour, and say in the PR when a large part was
generated.

## Releases

Maintainers release every module together under one version (lockstep). See the [releasing guide](docs/content/docs/contributing/releasing.md).

## Getting Help

- Questions and ideas: [GitHub Discussions](../../discussions).
- Bugs and feature requests: [issues](../../issues/new/choose).
- Security issues: [SECURITY.md](.github/SECURITY.md), privately.

By contributing, you agree that your contributions are licensed under the [MIT License](LICENSE).
