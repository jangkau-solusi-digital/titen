---
title: Log shipping with Alloy
weight: 2
---

titen writes one JSON object per line on stdout. [`config.alloy`](https://github.com/jangkau-solusi-digital/titen/blob/main/deploy/alloy/config.alloy)
gets those lines into Loki with labels the [service dashboard](../dashboard) filters on, and with trace IDs Grafana can
jump from.

It tails the Docker containers labelled `titen.service`, parses each line and writes to the Loki URL in `LOKI_URL`:

| Loki gets                           | From                                                            |
| ----------------------------------- | --------------------------------------------------------------- |
| `service_name` label                | the container label `titen.service`                             |
| `deployment_environment_name` label | the container label `titen.env`                                 |
| `service_instance_id` label         | the container name                                              |
| `level` label                       | the line's `level` (few values, so it's cheap as a label)       |
| structured metadata                 | `trace_id` and `request_id`, searchable without becoming labels |

Label a container to opt it in:

```yaml
services:
  orders:
    image: orders:latest
    labels:
      titen.service: orders
      titen.env: staging
```

On Kubernetes, swap the Docker discovery for `discovery.kubernetes` and `loki.source.kubernetes`, map the pod's
labels the same way, and keep the `loki.process "titen"` stage as it is.
