# ── Releases (lockstep: one version for every module, see docs/content/docs/contributing/releasing.md) ─────────

MULTIMOD_VERSION ?= v0.30.0
APIDIFF_VERSION  ?= v0.0.0-20261009195045-ca0d7ba23607
RELEASE = $(GO_RUN) bash tools/release.sh

api-diff release-prepare release-check release-tag: PASS_ENV += BASE STRICT GIT_AUTHOR_NAME GIT_AUTHOR_EMAIL RELEASE_SIGNING_KEY_FILE

.PHONY: api-diff
api-diff: $(BIN)/apidiff $(BIN)/multimod ## Incompatible API changes since the last release (BASE=v0.1.0 to pick, STRICT=1 to fail)
	@$(RELEASE) api-diff

.PHONY: release-prepare
release-prepare: $(BIN)/apidiff $(BIN)/multimod ## Cut branch release/VERSION with .config/versions.yaml and every go.mod bumped: make release-prepare VERSION=v0.2.0
	@test -n "$(VERSION)" || { echo "usage: make release-prepare VERSION=v0.2.0"; exit 1; }
	@GIT_AUTHOR_NAME="$$(git config user.name)" GIT_AUTHOR_EMAIL="$$(git config user.email)" $(RELEASE) prepare $(VERSION)

.PHONY: release-check
release-check: $(BIN)/multimod ## Fail unless every go.mod requires titen modules at the .config/versions.yaml version
	@$(RELEASE) check

.PHONY: release-tag
release-tag: $(BIN)/multimod ## Create the signed release tags for .config/versions.yaml at HEAD (CI runs this; never pushes)
	@$(RELEASE) tag

$(BIN)/apidiff:
	@$(GO_RUN) bash -c 'GOBIN=$(BIN) go install golang.org/x/exp/cmd/apidiff@$(APIDIFF_VERSION)'

# multimod's own go.mod has a replace directive, so `go install …@version` refuses it: build it from a throwaway module.
$(BIN)/multimod:
	@$(GO_RUN) bash -c 'set -e; cd "$$(mktemp -d)"; export GOWORK=off; go mod init tools >/dev/null 2>&1; \
		go get -tool go.opentelemetry.io/build-tools/multimod@$(MULTIMOD_VERSION) >/dev/null 2>&1; \
		go build -o $(BIN)/multimod go.opentelemetry.io/build-tools/multimod'

.PHONY: release-tools
release-tools: $(BIN)/apidiff $(BIN)/multimod ## Build the release tools (multimod, apidiff) into .cache/bin
