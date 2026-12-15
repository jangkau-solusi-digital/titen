# ── End-to-end (a real Grafana stack in Docker) ───────────────────────────────────────────────────────────────────

E2E_NET     := titen-e2e
E2E_LGTM    ?= grafana/otel-lgtm:0.36.0
E2E_ALLOY   ?= grafana/alloy:v1.16.3
E2E_PG      ?= postgres:18-alpine
E2E_VALKEY  ?= valkey/valkey:8-alpine
E2E_KAFKA   ?= docker.redpanda.com/redpandadata/redpanda:v25.3.11
E2E_PODS    ?= 2
E2E_APP_ENV := -e DATABASE_URL=postgres://orders:orders@titen-e2e-postgres:5432/orders?sslmode=disable \
	-e REDIS_URL=redis://titen-e2e-valkey:6379/0 -e KAFKA_BROKERS=titen-e2e-redpanda:9092 \
	-e OTEL_SERVICE_NAME=orders-example -e TITEN_ENV=e2e \
	-e OTEL_EXPORTER_OTLP_ENDPOINT=http://titen-e2e-lgtm:4318 -e OTEL_METRIC_EXPORT_INTERVAL=5000

.PHONY: e2e
e2e: e2e-up e2e-test ## Start the Grafana stack + example service, send traffic, assert traces/metrics/logs arrived
	@echo "Grafana: http://localhost:13000 (dashboards → titen). Stop with: make e2e-down"

.PHONY: e2e-up
e2e-up: ## Start Grafana LGTM, Alloy, Postgres, Valkey, Redpanda and $(E2E_PODS) replicas of examples/orders
	@$(GO_RUN) go build -o .cache/orders ./examples/orders
	@docker network inspect $(E2E_NET) >/dev/null 2>&1 || docker network create $(E2E_NET) >/dev/null
	@docker run -d --name titen-e2e-lgtm --network $(E2E_NET) -p 127.0.0.1:13000:3000 \
		-v "$(ROOT)/deploy/grafana/dashboards:/var/lib/grafana/dashboards/titen:ro" \
		-v "$(ROOT)/deploy/grafana/provisioning/titen-dashboards.yaml:/otel-lgtm/grafana/conf/provisioning/dashboards/titen.yaml:ro" \
		$(E2E_LGTM) >/dev/null
	@docker run -d --name titen-e2e-postgres --network $(E2E_NET) --tmpfs /var/lib/postgresql \
		-e POSTGRES_USER=orders -e POSTGRES_PASSWORD=orders -e POSTGRES_DB=orders $(E2E_PG) -c shared_buffers=32MB >/dev/null
	@docker run -d --name titen-e2e-valkey --network $(E2E_NET) $(E2E_VALKEY) --maxmemory 32mb >/dev/null
	@docker run -d --name titen-e2e-redpanda --network $(E2E_NET) $(E2E_KAFKA) redpanda start --mode dev-container \
		--smp 1 --memory 300M --overprovisioned --kafka-addr 0.0.0.0:9092 --advertise-kafka-addr titen-e2e-redpanda:9092 >/dev/null
# Alloy reads the container socket to discover services: as root, and without the SELinux label Podman's VM
# enforces.
	@docker run -d --name titen-e2e-alloy --network $(E2E_NET) --user 0 --security-opt label=disable -v /var/run/docker.sock:/var/run/docker.sock \
		-v "$(ROOT)/deploy/alloy/config.alloy:/etc/alloy/config.alloy:ro" \
		-e LOKI_URL=http://titen-e2e-lgtm:3100/loki/api/v1/push $(E2E_ALLOY) run /etc/alloy/config.alloy >/dev/null
	@until docker exec titen-e2e-postgres pg_isready -U orders >/dev/null 2>&1; do sleep 1; done
	@until docker exec titen-e2e-lgtm test -f /tmp/ready; do sleep 2; done
	@until docker exec titen-e2e-redpanda rpk cluster health 2>/dev/null | grep -q 'Healthy:.*true'; do sleep 2; done
	@docker exec titen-e2e-redpanda rpk topic create orders.confirmed -p 3 >/dev/null # topics are provisioned, not auto-created
	@$(MAKE) --no-print-directory e2e-pods
	@echo "e2e stack is up"

.PHONY: e2e-pods
e2e-pods:
	@for i in $$(seq 1 $(E2E_PODS)); do \
		docker run -d --name titen-e2e-orders-$$i --network $(E2E_NET) --restart on-failure:5 --memory 256m --cpus 0.5 \
			--label titen.service=orders-example --label titen.env=e2e \
			-v "$(CACHE)/orders:/orders:ro" $(E2E_APP_ENV) -e PRICING_URL=http://titen-e2e-orders-$$i:8080 \
			-e STOCK_TARGET=dns:///titen-e2e-orders-$$i:50051 \
			$(GO_IMAGE) /orders >/dev/null; done

.PHONY: e2e-reload
e2e-reload: ## Rebuild examples/orders and replace the e2e pods (new containers, so Alloy picks up their logs)
	@$(GO_RUN) go build -o .cache/orders ./examples/orders
	@docker rm -f $$(docker ps -aq --filter name=titen-e2e-orders-) >/dev/null 2>&1 || true
	@$(MAKE) --no-print-directory e2e-pods
	@echo "pods replaced"

.PHONY: e2e-test
e2e-test: ## Send traffic to the running e2e stack and assert telemetry arrived (make e2e-up first)
	@docker run --rm -i --network $(E2E_NET) -v "$(ROOT):$(ROOT)" -w "$(ROOT)" \
		-v titen-gomod:/go/pkg/mod -v titen-gocache:/root/.cache/go-build \
		-e GOFLAGS=-buildvcs=false -e GOTOOLCHAIN=local -e GOWORK="$(ROOT)/go.work" -e GOGC=50 \
		-e E2E_PODS=$(E2E_PODS) $(GO_IMAGE) go run ./test/e2e $(ARGS)

.PHONY: e2e-down
e2e-down: ## Stop and remove the e2e stack
	@docker rm -f $$(docker ps -aq --filter name=titen-e2e-) >/dev/null 2>&1 || true
	@docker network rm $(E2E_NET) >/dev/null 2>&1 || true
	@echo "e2e stack removed"

