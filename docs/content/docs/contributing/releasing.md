---
title: Releasing
weight: 3
---

titen is one repo with a dozen Go modules. We release them **in lockstep**: one titen version, and every module gets
tagged with it at the same commit. If you're using `http/gin v0.4.0`, you know `titentest v0.4.0` and core `v0.4.0` were
built and tested together. No compatibility matrix, no guessing.

The tooling is small on purpose:

| Tool | What it does here |
|---|---|
| [`.config/versions.yaml`](https://github.com/jangkau-solusi-digital/titen/blob/main/.config/versions.yaml) | the source of truth: the current version and which modules get released |
| [multimod](https://github.com/open-telemetry/opentelemetry-go-build-tools/tree/main/multimod) (OpenTelemetry's release tool) | rewrites every `go.mod` to require the new version, then creates the tags |
| [apidiff](https://pkg.go.dev/golang.org/x/exp/cmd/apidiff) | lists incompatible API changes since the last tag |
| [`tools/release.sh`](https://github.com/jangkau-solusi-digital/titen/blob/main/tools/release.sh) | glues the two together; the Makefile targets call it inside the Go container |
| [`.github/workflows/release.yml`](https://github.com/jangkau-solusi-digital/titen/blob/main/.github/workflows/release.yml) | checks PRs, tags and publishes when `.config/versions.yaml` changes on `main` |

## Versioning Policy

- **One version for everything.** Tags look like `v0.2.0` (core) and `http/server/v0.2.0`, `db/sqlx/v0.2.0`, ... for
  the rest, all on the same commit. A release tags every module, even the ones that didn't change: that's the deal.
- **We stay on v0.x until the API settles.** Breaking changes are allowed in a **minor** bump (`v0.2.0 → v0.3.0`) and
  must be called out (`feat(http/client)!: ...` or a `BREAKING CHANGE:` footer). **Patch** releases (`v0.2.0 → v0.2.1`)
  are bug fixes only: the tooling refuses a patch with an incompatible API change.
- **No v2.** A Go major version ≥ 2 means a new module path (`.../titen/v2`) for every module and every import in every
  user's code. We'd rather design carefully than ship a `/v2`. `release.sh` refuses `v2.0.0` and above.
- **Commits drive the release notes.** Conventional Commits (enforced by the commit-msg hook) become the GitHub release
  notes, so write PR titles a user would want to read.
- `test/e2e/`, `tools/docgen/` and `examples/` are modules too, but they're listed under `excluded-modules` in
  `.config/versions.yaml`: never tagged,
  never imported by anyone.

## Cutting a Release

```mermaid
flowchart TD
    A["main is green"] --> B["make release-prepare VERSION=v0.3.0"]
    B --> C["PR from release/v0.3.0"]
    C -- "make check, release-check, api-diff" --> D{"Review"}
    D -- "merge" --> E["release.yml on main, after approval"]
    E --> F["Signed tags for every module"]
    F --> G["GitHub release and Go proxy warm-up"]
```

1. **Pick the version.** Look at what landed since the last tag: `git log --oneline $(git describe --tags --abbrev=0)..`.
   Any `feat` or `!` → minor bump. Only `fix`/`perf`/`docs` → patch. Not sure if you broke something? `make api-diff`.
2. **Prepare the branch** from an up-to-date, clean `main`:

   ```sh
   git switch main && git pull
   make release-prepare VERSION=v0.3.0
   ```

   This prints the API diff against the last tag (and stops if it's a patch with breaking changes), creates
   `release/v0.3.0`, sets the version in `.config/versions.yaml`, runs `multimod prerelease` (every sibling `require` becomes
   `v0.3.0`, then `go mod tidy`), and squashes it all into one commit, `chore(release): v0.3.0`.
3. **Push and open the PR.**

   ```sh
   git push -u origin release/v0.3.0
   gh pr create --fill
   ```

   CI runs `make check` as usual, plus the release checks: every `go.mod` agrees with `.config/versions.yaml`, and for a
   patch release, no incompatible API change. The `replace` directives stay, so the workspace keeps building against
   local code.
4. **Merge it** (squash is fine: tags go on whatever commit lands on `main`).
5. **Watch the Release workflow.** It runs because `.config/versions.yaml` changed. It tags every module at the merge commit
   (signed), pushes the tags, publishes a GitHub release with generated notes, and asks `proxy.golang.org` for each
   new version so `go get` and pkg.go.dev see it within minutes. Done.

Release candidates work the same way: `make release-prepare VERSION=v0.3.0-rc.1` produces a GitHub pre-release.

## What CI Does

| When | Job | What it checks or does |
|---|---|---|
| every PR touching Go code | `ci.yml` → `make check` | build, tidy, format, lint, vet, govulncheck, race tests |
| every PR touching Go code | `release.yml` → API compatibility | `make api-diff` against the last tag, posted to the job summary (informational) |
| PR from `release/*` | `release.yml` → API compatibility | branch name matches `.config/versions.yaml`, `make release-check`, and `STRICT=1 make api-diff` for patches |
| push to `main` changing `.config/versions.yaml` | `release.yml` → Tag and publish | `make release-tag`, push tags, `gh release create`, warm the Go proxy |
| manual (`workflow_dispatch`) | `release.yml` → Tag and publish | same, for a re-run; skips if the tag already exists |

### One-Time Setup

multimod always creates signed, annotated tags, so the workflow needs a signing key. It lives in a GitHub
**environment** called `release`, which also gives you an approval button before anything gets tagged.

1. Create a key used only for releases (no passphrase; it only ever signs tags):
   `ssh-keygen -t ed25519 -C "titen release" -N "" -f titen-release`
2. Add `titen-release.pub` to your GitHub account under **Settings → SSH and GPG keys → New SSH key**, key type
   **Signing Key**.
3. In the repo, **Settings → Environments → New environment** `release`:
   - **Required reviewers:** you. Each release waits for your approval.
   - **Deployment branches and tags:** selected branches, `main` only.
   - **Environment secret** `RELEASE_SIGNING_KEY`: the contents of `titen-release` (the private key).
   - **Environment variables** `RELEASE_GIT_NAME` and `RELEASE_GIT_EMAIL`: the name and a verified email of the account
     that owns the key. GitHub shows a signed tag as **Verified** only when the tagger email belongs to that account.
4. Delete the local private key file. To rotate, repeat with a new key and remove the old public key.

## Hotfix and Patch Releases

On v0.x we don't keep release branches: a fix lands on `main`, then you cut a patch from `main`.

```sh
# fix merged on main as fix(db/pgx): ...
make release-prepare VERSION=v0.3.1
```

If `main` already has unreleased breaking work, either ship it as the next minor (usually the simplest), or patch from
the tag:

```sh
git switch -c hotfix/v0.3.1 v0.3.0
git cherry-pick <fix-sha>
make release-prepare VERSION=v0.3.1   # branches release/v0.3.1 off the hotfix
```

Open the PR against a `release-base/v0.3` branch created from the tag (not `main`), merge it, then run the Release
workflow manually on that branch, and finally merge `release-base/v0.3` back into `main` (or cherry-pick the fix and bump
`.config/versions.yaml` in the next release). It's fiddly on purpose: needing it should be rare.

**Made a mistake?** Never move or delete a pushed tag: the Go checksum database has already recorded it. Fix forward
with the next patch version, and if a version is really broken, add a `retract` directive to the affected `go.mod`s in
that next release:

```go
retract v0.3.0 // broken: ratelimit.Memory leaks buckets
```

## Pinning Versions as a User

Use the same version for every titen module you import. `go get` them all in one command, so they move together:

```sh
go get \
	github.com/jangkau-solusi-digital/titen@v0.3.0 \
	github.com/jangkau-solusi-digital/titen/http/gin@v0.3.0 \
	github.com/jangkau-solusi-digital/titen/db/sqlx@v0.3.0
```

Upgrading later:

```sh
# what you have
go list -m all | grep jangkau-solusi-digital/titen

# every titen module to v0.4.0
go get $(go list -m all | awk '/jangkau-solusi-digital\/titen/ {print $1 "@v0.4.0"}')
go mod tidy
```

Mixing versions (`http/gin v0.4.0` with core `v0.3.0`) usually resolves anyway, because Go's minimum version selection
picks the highest required version of core, but only matching versions are tested together. Pre-1.0, read the
release notes for `!` entries before bumping the minor.

## Going to v1.0.0

v1.0.0 is a promise: no breaking changes until a v2 we hope never happens. Before cutting it:

1. Run `make api-diff` against the last few minors and look at what kept churning. Settle those APIs first.
2. Make sure every exported identifier is one we're happy to support for years (options, config structs, error values).
   Prefer unexporting over exporting "just in case".
3. Decide whether some modules aren't ready (say `queue/kafka`). multimod supports several module sets, so those can
   stay in an `experimental` set on v0.x while the rest goes stable: add the set to `.config/versions.yaml`, and from
   then on `release-prepare` and `release-tag` need the set name (the script uses the `titen` set today).
4. Cut `make release-prepare VERSION=v1.0.0`. From then on a minor can't break the API either: change the release PR
   check in `release.yml` (and the patch check in `release.sh prepare`) to run `STRICT=1` for every release, not just patches.

## Adding a Module

1. Create it in the matching area with its own `go.mod`, add it to `go.work`.
2. Require sibling titen modules at the **current** version from `.config/versions.yaml` (not the `v0.0.0-...` placeholder),
   plus a relative `replace` for each, like the existing modules.
3. List it under `module-sets.titen.modules` in `.config/versions.yaml` (or `excluded-modules` if nobody should import it).
   The API compatibility check on your PR (and `make api-diff`) fails until you do.

Its first tag comes with the next release.
