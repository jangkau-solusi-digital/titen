---
title: How these docs work
weight: 1
---

This site is built from the repository on every push to `main`. Each fact has one home, and the site is assembled from
those homes:

| What                              | Where you write it                                     | Where it shows up                              |
| --------------------------------- | ------------------------------------------------------ | ---------------------------------------------- |
| Package docs, defaults, telemetry | the package's `doc.go`                                 | pkg.go.dev and [Packages](../../packages)      |
| API docs                          | doc comments on exported identifiers                   | pkg.go.dev and Packages                        |
| Examples                          | `example_test.go` (compiled and run by `make test`)    | pkg.go.dev and Packages                        |
| Guides and operations             | `docs/content/docs/**/*.md`                            | this site                                      |
| Module READMEs                    | `<module>/README.md`: a pitch, install and links       | GitHub                                         |

```mermaid
flowchart LR
    code["doc.go, doc comments,<br/>example_test.go"] --> docgen["tools/docgen"]
    docgen --> pkgs["docs/content/docs/packages<br/>(generated, not committed)"]
    guides["docs/content/docs/**/*.md"] --> hugo["Hugo + Hextra"]
    pkgs --> hugo
    hugo --> pages["GitHub Pages"]
    code --> pkgsite["pkg.go.dev"]
```

## Commands

| Command           | What it does                                                                     |
| ----------------- | -------------------------------------------------------------------------------- |
| `make docs-gen`   | regenerates the package pages from the code                                      |
| `make docs`       | `docs-gen`, then builds the site into `docs/public/` and fails on broken links   |
| `make docs-serve` | `docs-gen`, then serves the site with live reload at <http://localhost:1313/titen/> |
| `make docs-lint`  | markdownlint on every Markdown file and a render check of every Mermaid diagram  |

Hugo runs in the `ghcr.io/gohugoio/hugo` container, like every other tool here, so you don't install it.

## Where a change goes

- Changing what a package does or its defaults? Update its `doc.go` in the same pull request. The Packages section
  picks it up on the next build.
- Writing about something that spans packages (sampling, shutdown order, dashboards)? Add or edit a page under
  `docs/content/docs/`.
- Never edit `docs/content/docs/packages/`: `make docs-gen` overwrites it, and it isn't committed.

## Publishing

The `Docs` workflow builds the site on every pull request that touches Go or docs files, so a broken page fails the
check. On `main` it deploys the build to GitHub Pages. Pages must be set to **GitHub Actions** as its source once, in
the repository's Settings → Pages.
