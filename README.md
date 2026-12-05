# Alauda Service Registry

Alauda is a self-hosted service registry and service discovery platform for registering services, environments, instances, endpoints, health checks, incidents, and execution results. It gives teams a clear operational view of distributed services without depending on a hosted control plane.

[Release notes for v0.4.0](docs/releases/v0.4.0.md) · [Changelog](CHANGELOG.md)

Run Alauda with the public container image:

```sh
docker pull oamm/alauda:latest
```

To build v0.4.0 from its source tag, run `docker build -t alauda:0.4.0 .`.

## Features

- Service, environment, instance, and endpoint registration
- Protocol-specific health checks, scoped monitoring policies, execution history, incidents, and recovery workflows
- REST and ConnectRPC APIs with OpenAPI documentation
- Web console for day-to-day operations
- `alauda` CLI for automation and public management workflows
- PostgreSQL and SQLite-backed persistence
- Runtime registration and service discovery workflows
- Discovery Insights with persisted lookup counts, last discovery timestamps, and activity filters
- Consumer Insights with optional caller identity, incoming and outgoing discovery relationships, and attribution coverage
- Interactive service topology for observed discovery relationships
- System and custom service categories with grouping, filtering, and bulk assignment

## Web Console

These screenshots show Alauda v0.4.0 running against an isolated demo registry.

**Dashboard** with service and instance counts, health, active incidents, and recent events.

![Dashboard with health summary, active incidents, and recent events](docs/assets/screenshots/alauda-dashboard.png)

**Service Explorer** grouped by category, with compact health indicators, last discovery times, and instances grouped by environment.

![Service Explorer beside the API Gateway instance list, grouped by environment](docs/assets/screenshots/alauda-service-inventory.png)

**Category administration** with protected system categories, custom categories, and service counts. [Service Categories](docs/SERVICE_CATEGORIES.md)

![Category administration showing system and custom categories](docs/assets/screenshots/alauda-service-categories.png)

**Health check configuration** with protocol-specific fields and execution policy. [Health Monitoring Engine](docs/HEALTH_MONITORING.md)

![Health check dialog showing HTTP configuration and execution policy](docs/assets/screenshots/alauda-health-check-editor.png)

**Health execution history** with filters and results from real check executions.

![Health execution history showing successful and failed checks](docs/assets/screenshots/alauda-health-results.png)

## Discovery and Consumer Insights

In Services, open a service's Overview to see its last recorded discovery, total discoveries, known consumers, and observed relationships. The service explorer can sort and filter by discovery activity independently of health.

Clients can send `X-Alauda-Consumer` and optionally `X-Alauda-Consumer-Namespace` on discovery requests. Use the calling application's stable name across replicas. .NET applications using the companion Lynx SDK can set `ConsumerName` and `ConsumerNamespace` in `AddAlaudaClient`, or use `ALAUDA_CONSUMER_NAME` and `ALAUDA_CONSUMER_NAMESPACE`.

Consumer identities are self-reported. A relationship records successful resolution through Alauda. It does not establish subsequent application traffic. See [Service Discovery](docs/SERVICE_DISCOVERY.md#consumer-insights) and [configuration](docs/CONFIGURATION.md#discovery-insights).

![Dark-mode Service Overview showing discovery totals, registered and external consumers, and identification coverage](docs/assets/screenshots/alauda-consumer-insights.png)

Select **View topology** in Discovery relationships to explore the same observations as a directed graph. Follow arrows from consumers to discovered services, adjust the traversal scope, and inspect individual relationships. [Service Topology](docs/SERVICE_TOPOLOGY.md)

![Service topology showing API Gateway, its consumers, and services it discovered](docs/assets/screenshots/alauda-service-topology.png)

## Choose a Storage Provider

Alauda supports SQLite for a simple single-node installation and PostgreSQL for shared or production deployments. Set both `ALAUDA_STORAGE_PROVIDER` and `ALAUDA_DATABASE_URL` explicitly in production.

### SQLite

SQLite is convenient for local development, evaluation, and a single Alauda instance:

```sh
docker volume create alauda-data
docker run --name alauda \
  -p 9700:9700 \
  -v alauda-data:/data \
  -e ALAUDA_STORAGE_PROVIDER=sqlite \
  -e ALAUDA_DATABASE_URL=/data/alauda.db \
  oamm/alauda:latest
```

The database is stored in the `alauda-data` volume. Back up that volume or the database file before upgrading or moving the installation.

### PostgreSQL

PostgreSQL is recommended when multiple users, replicas, or shared operational data are expected. The following example starts PostgreSQL and Alauda on the same Docker network:

```sh
docker network create alauda

docker run --name alauda-postgres --network alauda -d \
  -e POSTGRES_DB=alauda \
  -e POSTGRES_USER=alauda \
  -e POSTGRES_PASSWORD=change-me \
  postgres:16-alpine

docker run --name alauda --network alauda -p 9700:9700 -d \
  -e ALAUDA_STORAGE_PROVIDER=postgres \
  -e ALAUDA_DATABASE_URL='postgres://alauda:change-me@alauda-postgres:5432/alauda?sslmode=disable' \
  oamm/alauda:latest
```

Use a managed PostgreSQL service or a secret manager for real deployments. Do not keep the example password in production configuration.

## Command-Line Interface

The `alauda` CLI provides automation-friendly access to service registration, discovery, health checks, and results:

```sh
alauda services list
alauda services resolve Authentication.Grpc --environment production --output value
alauda health checks list --service Authentication.Grpc --environment production
```

Set `ALAUDA_URL` and `ALAUDA_TOKEN` for scripts and CI jobs. The CLI uses the server API and does not require direct database access. See the [CLI guide](docs/CLI.md).

## API and Documentation

- [API overview](docs/API.md)
- [Public API](docs/PUBLIC_API.md)
- [UI API reference](docs/UI_API.md)
- [CLI guide](docs/CLI.md)
- [Configuration](docs/CONFIGURATION.md)
- [Docker usage](docs/DOCKER.md)
- [Architecture](docs/ARCHITECTURE.md)
- [Service discovery](docs/SERVICE_DISCOVERY.md)
- [Service topology](docs/SERVICE_TOPOLOGY.md)
- [Service categories](docs/SERVICE_CATEGORIES.md)
- [Health Monitoring Engine](docs/HEALTH_MONITORING.md)
- [Health model](docs/HEALTH.md)
- [Development guide](docs/DEVELOPMENT.md)

The web console is served by the registry binary. The default server port is `9700`; use `registry server --help` or the configuration documentation for available options.

## Contributing

Read the project documentation and run the Go and frontend test suites before opening a pull request. Keep API contracts and migration behavior documented when changing server or UI workflows.

## License

Alauda is licensed under the [Apache License 2.0](LICENSE).
