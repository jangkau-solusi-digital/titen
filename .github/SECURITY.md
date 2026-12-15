# Security Policy

titen sits in the request path of other people's services and handles their telemetry, so we take security reports
seriously and fix them first.

## Supported Versions

titen releases every module together under one version. Until v1.0.0, security fixes go into the **latest minor
release** only; upgrade to get them.

| Version | Supported |
|---|---|
| latest v0.x minor | ✅ |
| older v0.x | ❌ (upgrade) |

## Reporting a Vulnerability

**Please don't open a public issue, discussion or pull request for a security problem.**

Report it privately through GitHub: **[Report a vulnerability](https://github.com/jangkau-solusi-digital/titen/security/advisories/new)**
(Security → Advisories → Report a vulnerability).

Please include:

- the affected module(s) and version,
- what an attacker can do, and under which configuration,
- a minimal reproduction or proof of concept,
- any suggested fix.

## What Happens Next

| When | What |
|---|---|
| within 3 working days | we acknowledge the report |
| within 10 working days | we confirm the issue and agree on severity and a timeline with you |
| when the fix is ready | we release patched versions of every module, publish a GitHub Security Advisory (and request a CVE when warranted), and credit you unless you'd rather stay anonymous |

We ask you to keep the report private until the advisory is published.

## Scope

In scope: anything in this repository that could leak data or weaken a service using titen, for example secrets or
personal data ending up in spans, logs or metrics, request smuggling or header injection through the HTTP middleware,
broken redaction, denial of service through unbounded memory or label cardinality, or unsafe defaults.

Out of scope: vulnerabilities in dependencies that titen doesn't make reachable (report those upstream; `make check`
runs govulncheck on every change), and issues that need an already-compromised host.
