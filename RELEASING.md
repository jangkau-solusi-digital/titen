# Releasing titen

How to publish titen for the first time, as a public repository with every module at `v0.1.0`, and how to release it
afterwards. Every step uses the GitHub CLI (`gh`). The background (versioning policy, hotfixes, going to v1) is in the
[releasing guide](docs/content/docs/contributing/releasing.md).

## Versioning

titen releases **in lockstep**: one version for every module, tagged on the same commit by
[`.github/workflows/release.yml`](.github/workflows/release.yml). `.config/versions.yaml` holds the version and the
list of released modules.

| Module                                                 | Tag for `v0.1.0`     |
| ------------------------------------------------------ | -------------------- |
| `github.com/jangkau-solusi-digital/titen`              | `v0.1.0`             |
| `github.com/jangkau-solusi-digital/titen/titentest`    | `titentest/v0.1.0`   |
| `github.com/jangkau-solusi-digital/titen/resilience`   | `resilience/v0.1.0`  |
| `github.com/jangkau-solusi-digital/titen/http/server`  | `http/server/v0.1.0` |
| `github.com/jangkau-solusi-digital/titen/http/client`  | `http/client/v0.1.0` |
| `github.com/jangkau-solusi-digital/titen/http/gin`     | `http/gin/v0.1.0`    |
| `github.com/jangkau-solusi-digital/titen/grpc/server`  | `grpc/server/v0.1.0` |
| `github.com/jangkau-solusi-digital/titen/grpc/client`  | `grpc/client/v0.1.0` |
| `github.com/jangkau-solusi-digital/titen/db/pgx`       | `db/pgx/v0.1.0`      |
| `github.com/jangkau-solusi-digital/titen/db/sqlx`      | `db/sqlx/v0.1.0`     |
| `github.com/jangkau-solusi-digital/titen/db/redis`     | `db/redis/v0.1.0`    |
| `github.com/jangkau-solusi-digital/titen/queue/kafka`  | `queue/kafka/v0.1.0` |
| `github.com/jangkau-solusi-digital/titen/queue/river`  | `queue/river/v0.1.0` |
| `github.com/jangkau-solusi-digital/titen/queue/cron`   | `queue/cron/v0.1.0`  |

`bash tools/release.sh tags` prints this list for the version in `.config/versions.yaml`. `docs`, `examples/orders`,
`test/e2e` and `tools/docgen` are modules too, but they are never tagged.

Pick the next version from the commits since the last tag:

| Since the last release                          | Next version (while below v1)     |
| ----------------------------------------------- | --------------------------------- |
| a breaking change (`!` or `BREAKING CHANGE:`)    | minor: `v0.1.0` to `v0.2.0`       |
| a `feat`                                        | minor: `v0.1.0` to `v0.2.0`       |
| only `fix`, `perf` or `docs`                    | patch: `v0.1.0` to `v0.1.1`       |
| a release candidate                             | `v0.2.0-rc.1` (a GitHub pre-release) |

A patch release that breaks the API is refused by `make release-prepare` and by the release PR check.

## Before you start

You need admin rights on the repository, and these tools: `gh`, `git`, `make`, Docker (the Makefile runs Go
tools in a container), `ssh-keygen` and [`gitleaks`](https://github.com/gitleaks/gitleaks).

```sh
gh auth login
gh auth refresh -s admin:ssh_signing_key   # step 6 uploads a signing key
export REPO=jangkau-solusi-digital/titen
gh repo clone "$REPO" && cd titen
```

## First public release

Do these once, in order. Steps 1 to 3 run while the repository is still private. Steps 4 to 9 need it public:
the organization is on GitHub's free plan, where environment reviewers, rulesets and Pages work only on public
repositories.

### 1. Rename `master` to `main`

The workflows run on `main`, so nothing releases from `master`. Renaming keeps open PRs and redirects old links.

```sh
gh api -X POST "repos/$REPO/branches/master/rename" -f new_name=main
git fetch origin && git branch -m master main && git branch -u origin/main main && git remote set-head origin -a
```

Everyone else with a clone runs the second line too.

### 2. Rehearse the release

From a disposable checkout of the candidate commit, run `make release-prepare VERSION=v0.1.0` and
`make release-check`. Confirm that preparation creates one release commit and that the version manifest lists all
14 published modules. Run `make check` and `make docs` before publishing.

### 3. Check what goes public

Making the repository public publishes its whole history. Scan it for secrets and read the result before going on:

```sh
git switch main && git pull
gitleaks git --redact -v .
```

Fix any finding before step 4. A secret that was ever committed must be revoked, not only deleted.

### 4. Make the repository public

```sh
gh api -X PATCH "repos/$REPO" -f visibility=public
gh repo edit "$REPO" --enable-squash-merge --enable-merge-commit=false --enable-rebase-merge=false \
  --delete-branch-on-merge --enable-discussions
gh api -X PUT "repos/$REPO/private-vulnerability-reporting"
gh api -X PATCH "repos/$REPO" --input - <<'EOF'
{"security_and_analysis": {"secret_scanning": {"status": "enabled"},
  "secret_scanning_push_protection": {"status": "enabled"}}}
EOF
```

Squash-only merging matters: each commit on `main` becomes a line in the release notes. Private vulnerability
reporting is the channel [SECURITY.md](.github/SECURITY.md) points to, and [CONTRIBUTING.md](CONTRIBUTING.md) sends
questions to Discussions.

### 5. Protect `main` and the release tags

`main` takes changes only through PRs with green checks, and nobody can skip that. The review is a separate ruleset that
admins can skip on a PR, because GitHub never counts the author's own approval: add `--admin` to `gh pr merge`.

Release tags can be created but never moved or deleted, because the Go checksum database has recorded them forever.

GitHub locks the repository for a few seconds after step 4. If a command fails with `Repository has been locked`, run
that command again. Actor `5` is the repository admin role.

```sh
gh api -X POST "repos/$REPO/rulesets" --input - <<'EOF'
{"name": "main", "target": "branch", "enforcement": "active",
 "conditions": {"ref_name": {"include": ["~DEFAULT_BRANCH"], "exclude": []}},
 "rules": [
   {"type": "deletion"}, {"type": "non_fast_forward"},
   {"type": "pull_request", "parameters": {"required_approving_review_count": 0, "dismiss_stale_reviews_on_push": true,
     "require_code_owner_review": false, "require_last_push_approval": false,
     "required_review_thread_resolution": true, "allowed_merge_methods": ["squash"]}},
   {"type": "required_status_checks", "parameters": {"strict_required_status_checks_policy": false,
     "required_status_checks": [{"context": "make check"}, {"context": "Conventional Commit title"}]}}]}
EOF
gh api -X POST "repos/$REPO/rulesets" --input - <<'EOF'
{"name": "main review", "target": "branch", "enforcement": "active",
 "conditions": {"ref_name": {"include": ["~DEFAULT_BRANCH"], "exclude": []}},
 "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "pull_request"}],
 "rules": [
   {"type": "pull_request", "parameters": {"required_approving_review_count": 1, "dismiss_stale_reviews_on_push": true,
     "require_code_owner_review": false, "require_last_push_approval": false,
     "required_review_thread_resolution": false, "allowed_merge_methods": ["squash"]}}]}
EOF
gh api -X POST "repos/$REPO/rulesets" --input - <<'EOF'
{"name": "release tags", "target": "tag", "enforcement": "active",
 "conditions": {"ref_name": {"include": ["refs/tags/v*", "refs/tags/**/v*"], "exclude": []}},
 "rules": [{"type": "deletion"}, {"type": "update"}, {"type": "non_fast_forward"}]}
EOF
```

### 6. Create the release environment and its signing key

The Release workflow signs every tag with an SSH key kept in the `release` environment, and waits for a reviewer's
approval before it tags anything. Run this as the maintainer who approves releases:

```sh
ssh-keygen -t ed25519 -C "titen release" -N "" -f titen-release
gh ssh-key add titen-release.pub --type signing --title "titen release"

reviewer_id=$(gh api user --jq .id)
gh api -X PUT "repos/$REPO/environments/release" --input - <<EOF
{"reviewers": [{"type": "User", "id": $reviewer_id}],
 "deployment_branch_policy": {"protected_branches": false, "custom_branch_policies": true}}
EOF
gh api -X POST "repos/$REPO/environments/release/deployment-branch-policies" -f name=main -f type=branch

gh secret set RELEASE_SIGNING_KEY --env release --repo "$REPO" < titen-release
gh variable set RELEASE_GIT_NAME --env release --repo "$REPO" --body "$(gh api user --jq '.name // .login')"
gh variable set RELEASE_GIT_EMAIL --env release --repo "$REPO" --body "<a verified email of your GitHub account>"
rm titen-release titen-release.pub
```

GitHub marks a tag **Verified** only when `RELEASE_GIT_EMAIL` is a verified email of the account that owns the key.
To rotate the key, repeat this step and delete the old key with `gh ssh-key delete`.

### 7. Publish the documentation site

[`docs.yml`](.github/workflows/docs.yml) builds the site and deploys it to
<https://jangkau-solusi-digital.github.io/titen/> on every push to `main`.

```sh
gh api -X POST "repos/$REPO/pages" -f build_type=workflow
gh workflow run docs.yml --ref main
```

### 8. Cut v0.1.0

```sh
git switch main && git pull
make release-prepare VERSION=v0.1.0
git push -u origin release/v0.1.0
gh pr create --fill
gh pr checks --watch
gh pr merge --squash --delete-branch
```

`release-prepare` creates the branch `release/v0.1.0` with one commit, `chore(release): v0.1.0`. That commit makes
every module require its siblings at `v0.1.0` instead of the `v0.0.0-...` placeholder.

This first release PR leaves `.config/versions.yaml` unchanged, because it already says `v0.1.0`. So the merge does
not start the Release workflow: start it by hand, then approve it.

```sh
gh workflow run release.yml --ref main
run_id=$(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')
env_id=$(gh api "repos/$REPO/actions/runs/$run_id/pending_deployments" --jq '.[0].environment.id')
gh api -X POST "repos/$REPO/actions/runs/$run_id/pending_deployments" \
  -F "environment_ids[]=$env_id" -f state=approved -f comment="release v0.1.0"
gh run watch "$run_id" --exit-status
```

The `pending_deployments` call fails while the run is still queued. Wait a few seconds and run it again. You can
also approve the run in the browser: `gh run view "$run_id" --web`.

The workflow tags every module at the merge commit, pushes the tags, publishes the GitHub release with notes
generated from the commits, and asks `proxy.golang.org` for each new version.

### 9. Check the release

```sh
gh release view v0.1.0
git fetch --tags
for tag in $(bash tools/release.sh tags); do
  if git tag -v "$tag" >/dev/null 2>&1; then echo "ok $tag"; else echo "UNVERIFIED $tag"; fi
done
docker run --rm -e GOWORK=off -e GOPROXY=https://proxy.golang.org golang:1.27.5-trixie \
  go mod download -json github.com/jangkau-solusi-digital/titen/http/gin@v0.1.0
```

`git tag -v` needs your local `gpg.ssh.allowedSignersFile` to list the release key, otherwise every tag reads as
unverified. GitHub's tag page shows **Verified** without it. pkg.go.dev picks the modules up within an hour. To ask
sooner, open <https://pkg.go.dev/github.com/jangkau-solusi-digital/titen@v0.1.0> and press **Request**.

## Every later release

Squash-merge the release PR with the title `chore(release): vX.Y.Z`. The version change on `main` starts the workflow.

```sh
git switch main && git pull
git log --oneline "$(git describe --tags --abbrev=0)..HEAD"   # pick the version from this
make release-prepare VERSION=v0.2.0
git push -u origin release/v0.2.0
gh pr create --fill
gh pr checks --watch
gh pr merge --squash --delete-branch

run_id=$(gh run list --workflow release.yml --branch main --limit 1 --json databaseId --jq '.[0].databaseId')
env_id=$(gh api "repos/$REPO/actions/runs/$run_id/pending_deployments" --jq '.[0].environment.id')
gh api -X POST "repos/$REPO/actions/runs/$run_id/pending_deployments" \
  -F "environment_ids[]=$env_id" -f state=approved -f comment="release v0.2.0"
gh run watch "$run_id" --exit-status
```

## When something goes wrong

- **The release run failed.** Rerun the original Actions run so it uses the same commit. The workflow pushes all tags
  atomically and resumes publishing when all expected tags already point to that commit. Inspect any mismatched or
  incomplete tag set before retrying.
- **A released version is broken.** Never move or delete its tags. Release the fix as the next patch, and add
  `retract vX.Y.Z // reason` to the affected `go.mod` files in that release.
