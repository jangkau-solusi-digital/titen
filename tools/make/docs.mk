# ── Docs ─────────────────────────────────────────────────────────────────────────────────────────────────────────

.PHONY: docs-lint
docs-lint: md-lint mermaid-check ## Lint Markdown and render every Mermaid diagram

.PHONY: docs-fix
docs-fix: ## Fix what markdownlint can fix automatically
	@docker run --rm -v "$(ROOT):/workdir" $(MDLINT_IMAGE) --config .config/.markdownlint-cli2.yaml --fix "**/*.md"

.PHONY: md-lint
md-lint:
	@docker run --rm -v "$(ROOT):/workdir" $(MDLINT_IMAGE) --config .config/.markdownlint-cli2.yaml "**/*.md"

# Renders each ```mermaid block of every tracked .md file with the Mermaid CLI, so a diagram that wouldn't render on
# GitHub fails here first. Output lands in .cache/mermaid (one .mmd and .svg per diagram).
.PHONY: mermaid-check
mermaid-check:
	@rm -rf $(CACHE)/mermaid && mkdir -p $(CACHE)/mermaid
	@for f in $$(git ls-files '*.md'); do \
		awk -v out="$(CACHE)/mermaid/$$(echo "$$f" | tr / _)" \
			'/^```mermaid/ {n++; file = out "-" n ".mmd"; inb = 1; next} inb && /^```/ {inb = 0; next} inb {print > file}' "$$f"; \
	done
	@docker run --rm -u "$$(id -u):$$(id -g)" -v "$(CACHE)/mermaid:/data" --entrypoint sh $(MERMAID_IMAGE) -c '\
		fail=0; \
		for f in /data/*.mmd; do \
			[ -e "$$f" ] || exit 0; \
			/home/mermaidcli/node_modules/.bin/mmdc -p /puppeteer-config.json -q -i "$$f" -o "$${f%.mmd}.svg" \
				>/dev/null 2>"$${f%.mmd}.err" || { echo "❌ $$(basename "$$f"): $$(head -3 "$${f%.mmd}.err")"; fail=1; }; \
		done; \
		exit $$fail'
	@echo "✅ $$(ls $(CACHE)/mermaid/*.mmd 2>/dev/null | wc -l | tr -d ' ') Mermaid diagrams render"

# The site is built into .cache/site/titen, so root-relative links (/titen/...) resolve when lychee checks .cache/site.
SITE := $(CACHE)/site
HUGO_CACHE ?= $(or $(XDG_CACHE_HOME),$(HOME)/.cache)/titen/hugo
HUGO = docker run --rm -u "$$(id -u):$$(id -g)" -e HOME=/tmp -e HUGO_CACHEDIR=/tmp/hugo -e GOTOOLCHAIN=auto \
	-v "$(HUGO_CACHE):/tmp/hugo" \
	-v "$(ROOT):$(ROOT)" -w "$(ROOT)/docs" $(1) $(HUGO_IMAGE)

.PHONY: docs-gen
docs-gen: ## Generate the package pages of the docs site from doc.go, doc comments and examples
	@$(GO_RUN) bash -ec 'go run ./tools/docgen -out docs/content/docs/packages; chmod -R a+rX docs/content/docs/packages'

.PHONY: docs
docs: docs-gen ## Build the docs site into .cache/site/titen and check every internal link
	@mkdir -p "$(SITE)/titen" "$(HUGO_CACHE)"
	@$(call HUGO) --minify --panicOnWarning --cleanDestinationDir -d $(SITE)/titen
	@docker run --rm -v "$(SITE):/site:ro" $(LYCHEE_IMAGE) --offline --no-progress --root-dir /site \
		--index-files index.html /site/titen

.PHONY: docs-serve
docs-serve: docs-gen ## Preview the docs site with live reload at http://localhost:1313/titen/
	@mkdir -p "$(HUGO_CACHE)"
	@$(call HUGO,-p 127.0.0.1:1313:1313 -t) server --bind 0.0.0.0 --disableFastRender

