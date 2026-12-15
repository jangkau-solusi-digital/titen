---
title: Guides
weight: 3
---

The things every titen service does, across packages: configure it, sample traces, log, add spans, return errors, shut
down and test. For one package's options and defaults, go to its page under [Packages](../packages).

{{< cards >}}
  {{< card link="configuration" title="Configuration" subtitle="Every environment variable, by area." >}}
  {{< card link="defaults" title="Defaults and overhead" subtitle="What zero options gives you, and what it costs." >}}
  {{< card link="sampling" title="Tail sampling" subtitle="Keep failed and slow traces without a collector." >}}
  {{< card link="logging" title="Logging" subtitle="One summary line per request, and fields from anywhere." >}}
  {{< card link="tracing" title="Spans in your code" subtitle="Business steps, jobs and consumers." >}}
  {{< card link="errors" title="Errors" subtitle="From a returned error to an HTTP status or gRPC code." >}}
  {{< card link="shutdown" title="Graceful shutdown" subtitle="The order that loses no request and no span." >}}
  {{< card link="testing" title="Testing your telemetry" subtitle="Assert spans, metrics and log lines." >}}
  {{< card link="production-checklist" title="Production checklist" subtitle="Before the first deploy." >}}
{{< /cards >}}
