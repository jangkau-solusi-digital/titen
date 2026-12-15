---
title: Contributing
weight: 6
---

Everything runs in Docker through the Makefile, so you only need Docker and make:

```bash
make          # list the commands
make hooks    # install the git hooks
make check    # every gate CI runs: build, tidy, format, lint, betteralign, vet, govulncheck, race tests
make docs-serve # preview this site at http://localhost:1313/titen/
```

Start with [CONTRIBUTING.md](https://github.com/jangkau-solusi-digital/titen/blob/main/CONTRIBUTING.md): setup, workflow,
conventions, adding an integration, commit and PR titles. Report security issues privately, as the
[security policy](https://github.com/jangkau-solusi-digital/titen/blob/main/.github/SECURITY.md) describes.

{{< cards >}}
  {{< card link="documentation" title="How these docs work" >}}
  {{< card link="end-to-end" title="End-to-end stack" >}}
  {{< card link="releasing" title="Releasing" >}}
{{< /cards >}}
