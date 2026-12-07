# Alauda

**Know your services. Understand their health. See their dependencies.**

Alauda is a lightweight, self-hosted service registry and health monitoring platform. Teams use it to find services across environments, track endpoints and availability, and understand which applications discover their services. Alauda runs alongside application traffic. Clients resolve endpoints through the registry and connect to them directly.

[Releases](https://github.com/oamm/alauda/releases) · [Changelog](CHANGELOG.md) · [Docker Hub](https://hub.docker.com/r/oamm/alauda/tags) · [Apache-2.0](LICENSE)

[Version 0.9.0 notes](docs/releases/v0.9.0.md) cover managed Core HTTPS, certificate renewal, and Web Console refinements.

## Service visibility

![Alauda Service Explorer showing a categorized catalog, discovery counts, inventory, and monitoring coverage](docs/assets/screenshots/alauda-service-inventory.png)

[Service Details](docs/assets/screenshots/alauda-service-cockpit.png) · [Dependency topology](docs/assets/screenshots/alauda-service-topology.png) · [Agents](docs/assets/screenshots/alauda-agents.png) · [Agent identity settings](docs/assets/screenshots/alauda-agent-identity.png)

Screenshots use isolated demo data.

- **Registry and discovery** The catalog tracks services, environments, instances, and protocol-aware endpoints. Discovery insights show lookup activity and observed dependencies. [Discovery and consumer attribution](docs/SERVICE_DISCOVERY.md)
- **Health and availability** Core runs scheduled and manual checks, records protocol evidence and monitoring coverage, and supports incident and notification rules. [Health Monitoring](docs/HEALTH_MONITORING.md)
- **Distributed monitoring** Linux agents initiate connections to Core and run locally authorized, credentialless TCP or TLS checks. [Agent operations](docs/AGENT.md)
- **Service Status** Select health checks for a scoped internal view, with optional anonymous publication of explicitly approved evidence. [Status page configuration](docs/SERVICE_STATUS.md)

## Quick start

Run a single Core instance with SQLite and a persistent volume. Set `ALAUDA_IMAGE` to a Core build that includes managed TLS. To build the current source locally, use `docker build --target core --build-arg BUILD_VERSION=0.9.0 -t alauda:0.9.0 .` and set `ALAUDA_IMAGE=alauda:0.9.0`. Published versions are listed in [GitHub Releases](https://github.com/oamm/alauda/releases).

```sh
docker volume create alauda-data
docker run --name alauda -d \
  -p 127.0.0.1:9700:9700 \
  -v alauda-data:/data \
  -e REGISTRY_TLS_MODE=auto -e REGISTRY_TLS_HOSTS=localhost,127.0.0.1,::1 \
  "$ALAUDA_IMAGE"
```

Export the public CA with `docker cp alauda:/data/tls/ca.crt ./alauda-ca.crt` and establish client trust before signing in at `https://127.0.0.1:9700`. On first startup, Core writes a temporary `root` administrator credential to `/data/bootstrap-admin-credential`. Retrieve it through authorized container access and change the password on first sign-in. [Managed TLS and trust provisioning](docs/SERVER_TLS.md) · [Docker and bootstrap instructions](docs/DOCKER.md)

For development from a source checkout, run `.\scripts\run-app.ps1` on Windows or `docker compose up --build`. The base Compose file starts Core with SQLite. [Development setup](docs/DEVELOPMENT.md)

## Deployment and security

Core serves the web console and authenticated REST and ConnectRPC APIs. It stores registry records, check definitions, results, and audit history in SQLite or PostgreSQL. The shared health executor enforces the deployment’s outbound policy. Distributed agents also enforce their own local execution policy before checking a service.

Use SQLite on a local filesystem with one Core instance. Select PostgreSQL explicitly for multiple Core replicas or higher write concurrency. Persist `/data` for SQLite and for managed server TLS even when the database is PostgreSQL. Review TLS verification, backup restoration and migration compatibility before upgrading an existing deployment. [Deployment guide](docs/DEPLOYMENT.md) · [Storage](docs/STORAGE.md)

Keep authentication enabled and configure trusted HTTPS for remote access. Review environment permissions and outbound destination rules before enabling checks. Agent certificate enrollment uses direct HTTPS or TLS passthrough. Its optional managed CA has separate key custody. Infisical is optional and credential resolution is limited to explicitly enabled authenticated development deployments. [Security architecture](docs/SECURITY_ARCHITECTURE.md) · [Agent enrollment and certificate recovery](docs/AGENT_IDENTITY.md) · [Infisical](docs/EXTERNAL_SECRET_PROVIDERS.md)

### Install an Agent

Official releases provide Linux AMD64 and ARM64 packages for systemd. Download `install.sh` and verify it with Cosign before installing. The installer downloads public assets without a GitHub login. [Download install.sh](https://github.com/oamm/alauda/releases/latest/download/install.sh) · [Verification and installation guide](docs/AGENT.md#install-an-official-release)

Enable Agents on Core with `REGISTRY_AGENTS_ENABLED=true` and `REGISTRY_AGENTS_CORE_URL` set to the reachable HTTPS origin. Provision the Core server CA to the Agent hosts. To issue managed Agent client certificates, configure the separate Agent CA and its custody key, then initialize it from **Settings → Agent identity**. [Agent identity setup](docs/AGENT_IDENTITY.md)

## Integration and development

- [REST and ConnectRPC APIs](docs/API.md) · [CLI](docs/CLI.md) · [Runtime configuration](docs/CONFIGURATION.md)
- [Architecture](docs/ARCHITECTURE.md) · [Production checks and incident procedures](docs/SECURITY_OPERATIONS.md)
- [Development workflow](docs/DEVELOPMENT.md) · [Issue tracker](https://github.com/oamm/alauda/issues)

Alauda is licensed under the [Apache License, Version 2.0](LICENSE).
