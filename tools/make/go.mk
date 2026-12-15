# ── Everyday ──────────────────────────────────────────────────────────────────────────────────────────────────────

.PHONY: fmt
fmt: tools ## Format code and align struct fields (gofumpt, goimports, betteralign)
	@$(GO_RUN) golangci-lint fmt --config $(CFG)/golangci.yml $(ALL_PKGS)
	@$(GO_RUN) bash -c 'for m in $(MODULES); do (cd $$m && betteralign -apply ./... >/dev/null 2>&1 || true); done'

.PHONY: lint
lint: tools ## Run golangci-lint (all modules, or PKG=./http/client/...)
	@$(GO_RUN) golangci-lint run --config $(CFG)/golangci.yml $(PKGS)

.PHONY: test
test: ## Run tests with the race detector (all modules, or PKG=./redis/...)
	@$(GO_RUN) go test -race -count=1 $(PKGS)

.PHONY: cover
cover: ## Run tests with coverage and print a per-package summary
	@$(GO_RUN) go test -race -count=1 -cover $(PKGS) | grep -v 'no test files'

.PHONY: bench
bench: ## Run benchmarks: make bench PKG=./http/client BENCH=Chain
	@$(GO_RUN) go test -run '^$$' -bench '$(or $(BENCH),.)' -benchmem -count=6 $(or $(PKG),./...)

.PHONY: go
go: ## Run any go command in the container: make go ARGS="test -run TestX ./redis/..."
	@$(GO_RUN) go $(ARGS)

.PHONY: proto
proto: ## Regenerate the example's gRPC code (examples/orders/stockpb) with protoc
	@$(GO_RUN) bash -c 'command -v protoc >/dev/null || (apt-get update -qq && apt-get install -y -qq protobuf-compiler >/dev/null); \
		GOBIN=$(BIN) go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GO_VER) && \
		GOBIN=$(BIN) go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GRPC_VER) && \
		PATH=$(BIN):$$PATH protoc -I examples/orders/stockpb --go_out=paths=source_relative:examples/orders/stockpb \
			--go-grpc_out=paths=source_relative:examples/orders/stockpb examples/orders/stockpb/stock.proto'

.PHONY: mocks
mocks: ## Regenerate the test mocks listed in .config/mockery.yml (never edit them by hand)
	@$(GO_RUN) go run github.com/vektra/mockery/v3@$(MOCKERY_VER) --config $(CFG)/mockery.yml

.PHONY: tidy
tidy: ## go mod tidy every module and sync go.work
	@$(GO_RUN) bash -c 'for m in $(MODULES); do (cd $$m && GOWORK=off go mod tidy); done; go work sync'

# ── Quality gates (CI runs `make check`) ──────────────────────────────────────────────────────────────────────────

.PHONY: ci
ci: tidy fmt docs-fix docs-lint build lint vet vuln test ## Run every gate, applying mechanical fixes first
	@echo "✅ all gates passed"

.PHONY: check
check: docs-lint build tidy-check fmt-check lint align-check vet vuln test ## Run every gate without changing files (CI, pre-push)
	@echo "✅ all gates passed"

.PHONY: build
build: ## Compile every module
	@$(GO_RUN) go build $(ALL_PKGS)

.PHONY: vet
vet: ## go vet every module
	@$(GO_RUN) go vet $(PKGS)

.PHONY: vuln
vuln: tools ## govulncheck every module (module scan; known false positives in VULN_ALLOW)
	@$(GO_RUN) bash -c 'fail=0; for m in $(MODULES); do \
		ids=$$(cd $$m && GOMEMLIMIT=1200MiB govulncheck -scan module 2>&1 | grep -oE "GO-[0-9]{4}-[0-9]+" | sort -u | grep -vxF "$(VULN_ALLOW)" || true); \
		if [ -n "$$ids" ]; then echo "❌ $$m: $$ids"; fail=1; fi; done; exit $$fail'

.PHONY: tidy-check
tidy-check: ## Fail if any go.mod/go.sum is not tidy
	@$(GO_RUN) bash -c 'for m in $(MODULES); do (cd $$m && GOWORK=off go mod tidy -diff) || { echo "❌ run make tidy ($$m)"; exit 1; }; done'

.PHONY: fmt-check
fmt-check: tools ## Fail if any file needs formatting
	@$(GO_RUN) golangci-lint fmt --config $(CFG)/golangci.yml --diff $(ALL_PKGS)

.PHONY: align-check
align-check: tools ## Fail if any struct can be smaller with reordered fields
	@$(GO_RUN) bash -c 'for m in $(MODULES); do (cd $$m && betteralign ./...) || exit 1; done'

# ── Setup ─────────────────────────────────────────────────────────────────────────────────────────────────────────

.PHONY: tools
tools: $(BIN)/golangci-lint $(BIN)/betteralign $(BIN)/govulncheck ## Build the linters into .cache/bin (inside the container)

$(BIN)/golangci-lint:
	@$(GO_RUN) bash -c 'GOGC=25 GOBIN=$(BIN) go install -p 1 github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)'

$(BIN)/betteralign:
	@$(GO_RUN) bash -c 'GOBIN=$(BIN) go install github.com/dkorunic/betteralign/cmd/betteralign@$(BETTERALIGN_VER)'

$(BIN)/govulncheck:
	@$(GO_RUN) bash -c 'GOBIN=$(BIN) go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VER)'

.PHONY: hooks
hooks: ## Install the git hooks (pre-commit, commit-msg, pre-push)
	@pre-commit install

.PHONY: shell
shell: ## Open a shell in the Go container
	@$(GO_RUN) bash

.PHONY: clean
clean: ## Remove built tools and caches (.cache, Docker volumes titen-gomod/titen-gocache)
	@rm -rf $(CACHE)
	@docker volume rm -f titen-gomod titen-gocache >/dev/null

