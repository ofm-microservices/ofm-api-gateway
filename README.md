# OFM API Gateway

Public HTTP entry point. Validates/authenticates requests, routes to owning services and applies configured monolith fallback; owns no business data or saga state.

## Ownership and flow

HTTP/JSON to clients; gRPC to microservices; configured HTTP fallback to monolith; Stripe webhooks enter here.

## Technologies and libraries

Go, Fiber v2, gRPC/protobuf, Redis, Fx, zap, Prometheus, OpenTelemetry HTTP/gRPC.

| Library | Role |
|---|---|
| `go.uber.org/zap` / `ofm-common/pkg/logging` | Structured JSON application logs. |
| `gofiber/fiber` | HTTP routing and middleware at this service’s HTTP boundary. |
| `google.golang.org/grpc` + protobuf | Typed internal RPC APIs and generated wire contracts. |
| `go-redis/v9` | Redis client for derived read models, coordination, or session state. |
| `prometheus/client_golang` / shared metrics | Counters, histograms and `/metrics` exposition. |
| OpenTelemetry SDK + OTLP | Distributed trace creation/export; HTTP/gRPC instrumentation where the service has those boundaries. |
| `go.uber.org/fx` | Explicit dependency composition and lifecycle wiring. |

## Environment variables

| Variable | Required / default | Purpose |
|---|---|---|
| `APP_ENV` | Optional; default is configured in code | Selects the runtime environment. |
| `APP_OBSERVABILITY_MODE` | Optional; default is configured in code | Selects production or development transport log detail. |
| `AUTH_SERVICE_ADDRESS` | Optional; default is configured in code | Address of the downstream service gRPC endpoint. |
| `CHAT_SERVICE_ADDRESS` | Optional; unset unless needed | Address of the downstream service gRPC endpoint. |
| `FAULT_INJECTION_DELAY` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `FAULT_INJECTION_ENABLED` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `FAULT_INJECTION_MAX_FAILURES` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `FAULT_INJECTION_PROFILE` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `FAULT_INJECTION_RATE` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `FAULT_INJECTION_TARGET` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `FAULT_INJECTION_TEST_TOKEN` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `FAULT_INJECTION_TTL` | Optional; default is configured in code | Local fault-injection profile and target controls. |
| `GIG_SERVICE_ADDRESS` | Optional; default is configured in code | Address of the downstream service gRPC endpoint. |
| `HTTP_HOST` | Optional; default is configured in code | HTTP listener configuration. |
| `HTTP_PORT` | Optional; default is configured in code | HTTP listener configuration. |
| `JWT_ACCESS_SECRET` | Optional; default is configured in code | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `LOG_LEVEL` | Optional; default is configured in code | Sets the minimum application log level. |
| `METRICS_ENABLED` | Optional; default is configured in code | Enables or disables the Prometheus endpoint. |
| `METRICS_HOST` | Optional; default is configured in code | Prometheus listener host. |
| `METRICS_PATH` | Optional; default is configured in code | Prometheus scrape path. |
| `METRICS_PORT` | Optional; default is configured in code | Prometheus listener port. |
| `MIGRATION_AUTH_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_AUTH_READ_FALLBACK` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_GIG_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_ONBOARDING_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_ORDER_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_PAYMENT_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_REDIS_DB` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_REDIS_HOST` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_REDIS_PASSWORD` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `MIGRATION_REDIS_PORT` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_REGISTRATION_LEGACY_WRITES_DISABLED` | Optional; unset unless needed | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_REGISTRATION_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_REVIEW_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_SEARCH_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_SESSION_AFFINITY_TTL` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_USER_MODE` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_USER_READ_FALLBACK` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_WRITE_FALLBACK` | Optional; default is configured in code | Migration routing, recovery, audit, or relay configuration. |
| `MONOLITH_BASE_URL` | Optional; default is configured in code | Endpoint or service URL. |
| `MONOLITH_HTTP_TIMEOUT` | Optional; default is configured in code | Timeout for the named operation. |
| `MONOLITH_RATE_LIMIT_BYPASS_TOKEN` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `ORDER_SAGA_ADDRESS` | Optional; default is configured in code | Service-specific setting; see the owning config package for behavior. |
| `ORDER_SERVICE_ADDRESS` | Optional; unset unless needed | Address of the downstream service gRPC endpoint. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Optional; default is configured in code | OpenTelemetry exporter endpoint or protocol. |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | Optional; default is configured in code | OpenTelemetry exporter endpoint or protocol. |
| `PAYMENT_SERVICE_ADDRESS` | Optional; default is configured in code | Address of the downstream service gRPC endpoint. |
| `REGISTRATION_SAGA_ADDRESS` | Optional; default is configured in code | Address of the downstream service gRPC endpoint. |
| `REVIEW_SERVICE_ADDRESS` | Optional; default is configured in code | Address of the downstream service gRPC endpoint. |
| `SEARCH_SERVICE_ADDRESS` | Optional; default is configured in code | Address of the downstream service gRPC endpoint. |
| `SERVICE_VERSION` | Optional; default is configured in code | Version attached to telemetry resource attributes. |
| `STRIPE_FAKE_ENABLED` | Optional; default is configured in code | Stripe API, webhook, or Connect configuration. |
| `STRIPE_FREELANCER_ONBOARDING_WEBHOOK_SECRET` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `STRIPE_PAYMENT_WEBHOOK_SECRET` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `TRACING_ENABLED` | Optional; default is configured in code | Enables OpenTelemetry trace export. |
| `TRACING_SAMPLE_RATIO` | Optional; default is configured in code | Fraction of traces sampled. |
| `USER_SERVICE_ADDRESS` | Optional; default is configured in code | Address of the downstream service gRPC endpoint. |

The table follows the runtime configuration in `config/` (or `internal/config/`). See [`.env.example`](.env.example) for a local template. Never commit real credentials.

## Observability

Services use Uber `zap` structured JSON logs, Prometheus metrics and OpenTelemetry traces. Logs flow through Vector to ClickHouse/Grafana; Prometheus scrapes metrics; OTLP traces flow through the Collector to Tempo/Grafana. See observability configuration in [ofm-infra](https://github.com/ofm-microservices/ofm-infra).

## Tests

`go test ./...` runs Go handler, routing, middleware, and fallback tests. The repository uses Ginkgo/Gomega suites and GoMock boundary doubles. No Testcontainers suite is declared, so tests do not verify live downstream services.

## Local development

```sh
cp .env.example .env
just run
go test ./...
```

To start the complete local stack, open [ofm-infra](https://github.com/ofm-microservices/ofm-infra) and run `just up`. The service Dockerfile and Helm values are deployment sources.

## Related references

- Shared contracts: [ofm-common](https://github.com/ofm-microservices/ofm-common)
- Local infrastructure: [ofm-infra](https://github.com/ofm-microservices/ofm-infra)
