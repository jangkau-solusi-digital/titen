# Deploy

Ready-to-use files for running a titen service with Grafana:

| Path | What it is |
| --- | --- |
| [`grafana/dashboards/titen-service.json`](grafana/dashboards/titen-service.json) | one dashboard for any titen service |
| [`grafana/provisioning/titen-dashboards.yaml`](grafana/provisioning/titen-dashboards.yaml) | Grafana provisioning for that dashboard |
| [`alloy/config.alloy`](alloy/config.alloy) | Grafana Alloy config that ships titen's JSON logs to Loki |

How to wire them up, with screenshots: [Service dashboard](https://jangkau-solusi-digital.github.io/titen/docs/operations/dashboard/)
and [Log shipping with Alloy](https://jangkau-solusi-digital.github.io/titen/docs/operations/log-shipping/).
