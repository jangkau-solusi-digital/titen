---
title: Tail sampling
weight: 3
---

You keep every trace that failed or was slow, plus a random 10% of the rest, with no collector to run. Head sampling
decides when a request _starts_, so it can't know the request will fail. titen decides when the local root span
_finishes_, inside your process:

```mermaid
flowchart TD
    E(["Local root span ends"]) --> ERR{"Any span errored?"}
    ERR -- "yes" --> K(["Keep"])
    ERR -- "no" --> SLOW{"Took 1 s or more?"}
    SLOW -- "yes" --> K
    SLOW -- "no" --> ASK{"Another service<br/>asked to keep it?"}
    ASK -- "yes" --> K
    ASK -- "no" --> RATIO{"In the random 10%?"}
    RATIO -- "yes" --> K
    RATIO -- "no" --> DROP(["Drop"])
```

The random share is computed from the trace ID, so every service makes the same choice for the same trace. Logs and
metrics are never sampled: every error still has its log line, with the `trace_id` to look for.

Only server-side failures count as errors. A `NotFound` or `InvalidArgument` from the
[`errs`](../../packages/core/errs) package sets `error.type` on the span but doesn't keep the trace, so a burst of 404s
can't crowd out the real failures.

## Keeping a trace on purpose

`titen.KeepTrace(ctx)` keeps the current trace whatever its outcome, say for a request flagged for debugging. Spans
started after the call carry the flag to downstream titen services in the trace state, and a titen server that keeps a
trace answers with a `Titen-Trace-Keep` header, so a titen HTTP client keeps the caller's trace too.

## Tuning it

Change the ratio and the slow threshold with `TITEN_SAMPLING_RATIO` and `TITEN_SLOW_THRESHOLD`, or in code:

```go
import (
	"context"
	"time"

	"github.com/jangkau-solusi-digital/titen"
)

func setup(ctx context.Context) (*titen.Telemetry, error) {
	return titen.Setup(ctx, titen.WithSampling(titen.SamplingConfig{
		Ratio:         0.05,                   // keep 5% of ordinary traces
		SlowThreshold: 500 * time.Millisecond, // and every trace slower than this
	}))
}
```

Fields you leave at zero keep their defaults. The decisions are counted on `titen.sampler.traces`, by
`titen.sampler.decision` and `titen.sampler.reason`; the [service dashboard](../../operations/dashboard) charts them.

## Choosing another mode

| `TITEN_SAMPLING` | Use it when                                                                 |
| ---------------- | --------------------------------------------------------------------------- |
| `tail` (default) | you want errors and slow requests kept without extra infrastructure         |
| `ratio`          | you want classic parent-based head sampling and the lowest overhead         |
| `collector`      | an OTel Collector or Grafana Alloy does tail sampling, so export every span |

The [`titen` package page](../../packages/core/titen) covers the buffer limits and what the sampler costs.
