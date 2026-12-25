# titen — developer commands. Every Go command runs inside a throwaway golang container, so your machine and CI use
# the exact same toolchain. Run `make` (or `make help`) to see what's available. Targets live in tools/make/*.mk.

SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c
.DEFAULT_GOAL := help

# Toolchain settings (not targets)

GO_IMAGE          ?= golang:1.27.5-trixie
GOLANGCI_VERSION  ?= v2.14.0
BETTERALIGN_VER   ?= v0.16.3
GOVULNCHECK_VER   ?= v1.11.0
MDLINT_IMAGE      ?= davidanson/markdownlint-cli2:v0.18.1
MERMAID_IMAGE     ?= minlag/mermaid-cli:11.12.0
HUGO_IMAGE        ?= ghcr.io/gohugoio/hugo:v0.170.1
LYCHEE_IMAGE      ?= lycheeverse/lychee:0.24.2
PROTOC_GO_VER     ?= v1.36.12
PROTOC_GRPC_VER   ?= v1.5.1
MOCKERY_VER       ?= v3.8.1

ROOT  := $(abspath $(dir $(lastword $(MAKEFILE_LIST))))
CACHE := $(ROOT)/.cache
BIN   := $(CACHE)/bin
CFG   := $(ROOT)/.config

# Every module listed in go.work, as package patterns: ./... ./http/gin/... ./http/client/...
MODULES  := $(shell sed -n 's/^[[:space:]]*\(\.[^[:space:]]*\)$$/\1/p' $(ROOT)/go.work)
ALL_PKGS := $(foreach m,$(MODULES),$(patsubst %/,%,$(m))/...)

# PKG narrows lint/test/cover/vet to some packages: make test PKG=./db/redis/... An area that holds several modules
# expands to them (PKG=./grpc/... is ./grpc/client/... ./grpc/server/...); ./... is the root module only.
area_pkgs = $(if $(filter ./...,$(1)),$(1),$(or $(filter $(patsubst %/...,%,$(1))/%,$(ALL_PKGS)),$(1)))
PKGS := $(or $(foreach p,$(PKG),$(call area_pkgs,$(p))),$(ALL_PKGS))

# Known false positive: x/crypto/openpgp is never imported, but module-level scans flag the whole x/crypto module.
VULN_ALLOW ?= GO-2026-5932

# Test settings forwarded into the container when set (local service locations).
PASS_ENV := TITEN_TEST_PG_DSN TITEN_TEST_REDIS_ADDR TITEN_TEST_KAFKA_BROKERS

TTY := $(shell [ -t 0 ] && echo -t)
GO_MOD_CACHE   ?= titen-gomod
GO_BUILD_CACHE ?= titen-gocache
GO_RUN = docker run --rm -i $(TTY) --network host \
	-v "$(ROOT):$(ROOT)" -w "$(ROOT)" \
	-v "$(GO_MOD_CACHE):/go/pkg/mod" -v "$(GO_BUILD_CACHE):/root/.cache/go-build" \
	-e GOFLAGS=-buildvcs=false -e GOTOOLCHAIN=local -e GOWORK="$(ROOT)/go.work" -e GOGC=50 \
	-e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0="$(ROOT)" \
	-e PATH="$(BIN):/go/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
	$(foreach v,$(PASS_ENV),-e $(v)) $(GO_IMAGE)

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2} /^# ── / {printf "\n\033[1m%s\033[0m\n", substr($$0, 6)}' $(MAKEFILE_LIST)

include tools/make/go.mk
include tools/make/docs.mk
include tools/make/e2e.mk
include tools/make/release.mk
