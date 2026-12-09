# Alauda

**Know your services. Understand their health. See their dependencies.**

Alauda is a lightweight, self-hosted Service Registry and Service Discovery platform with optional Health Checks. Teams use it to find services across isolated environments, track endpoints and availability, and understand which applications discover their services. Health Checks run fixed protocol operations through centralized Network authorization. Supported Core checks can use encrypted direct credentials or reusable Secret Provider references. Clients resolve endpoints through the CLI, API, or SDK and connect to them directly. Discovery works independently of monitoring.

[Releases](https://github.com/oamm/alauda/releases) · [Changelog](CHANGELOG.md) · [Docker Hub](https://hub.docker.com/r/oamm/alauda/tags) · [Apache-2.0](LICENSE)

[Version 0.16.3 notes](docs/releases/v0.16.3.md) cover the migration fix and upgrade instructions for standalone Health Checks, explicit TLS settings, Network evaluation, and Service Status. Official Core images and Linux Agent packages are published through the protected release workflow.

## Service visibility

![Alauda Service Explorer showing a categorized catalog, discovery counts, inventory, and monitoring coverage](docs/assets/screenshots/alauda-service-inventory.png)

[Service Details](docs/assets/screenshots/alauda-service-cockpit.png) · [Dependency topology](docs/assets/screenshots/alauda-service-topology.png) · [Agents](docs/assets/screenshots/alauda-agents.png) · [Agent identity settings](docs/assets/screenshots/alauda-agent-identity.png)

Screenshots use isolated demo data.

- **Registry and discovery** The catalog tracks services, environments, instances, and protocol-aware endpoints. Discovery insights show lookup activity and observed dependencies. [Discovery and consumer attribution](docs/SERVICE_DISCOVERY.md)
- **Health and availability** Core runs scheduled and manual checks against registered instances and standalone destinations. Both use centralized Network authorization and the same protocol evidence, monitoring history, incidents, and notifications. [Health Monitoring](docs/HEALTH_MONITORING.md)
- **Distributed monitoring** Linux agents initiate connections to Core and run locally authorized, credentialless TCP or TLS checks. [Agent operations](docs/AGENT.md)
- **Service Status** Select health checks for a scoped internal view, with optional anonymous publication of explicitly approved evidence. [Status page configuration](docs/SERVICE_STATUS.md)

## Quick start

Run a single Core instance with SQLite and a persistent volume. Use the versioned Core image from [GitHub Releases](https://github.com/oamm/alauda/releases).

```sh
ALAUDA_IMAGE=oamm/alauda:0.16.3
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

Core can serve a managed or administrator-provided certificate, accept HTTP on a private hop behind a trusted HTTPS proxy, or serve explicitly configured private HTTP. **Settings → TLS & Certificates** shows the effective mode and its configuration source. [Transport modes and proxy configuration](docs/SERVER_TLS.md)

Core serves the web console and authenticated REST and ConnectRPC APIs. It stores registry records, check definitions, results, and audit history in SQLite or PostgreSQL. The shared health executor enforces the deployment’s outbound policy. Distributed agents also enforce their own local execution policy before checking a service.

Use SQLite on a local filesystem with one Core instance. Select PostgreSQL explicitly for multiple Core replicas or higher write concurrency. Persist `/data` for SQLite and for managed server TLS even when the database is PostgreSQL. Review TLS verification, backup restoration and migration compatibility before upgrading an existing deployment. [Deployment guide](docs/DEPLOYMENT.md) · [Storage](docs/STORAGE.md)

Keep authentication enabled and configure trusted HTTPS for remote access. Review environment permissions and outbound destination rules before enabling checks. Agent certificate enrollment uses direct HTTPS or TLS passthrough. Its optional managed CA has separate key custody. Infisical is optional. On explicitly authorized, authenticated development Core deployments, administrators can use a deployment profile or register encrypted provider credentials in Settings over HTTPS. Back up the provider encryption key separately from the database. [Security architecture](docs/SECURITY_ARCHITECTURE.md) · [Agent enrollment and certificate recovery](docs/AGENT_IDENTITY.md) · [Infisical configuration and recovery](docs/EXTERNAL_SECRET_PROVIDERS.md)

### Install an Agent

Official releases provide Linux AMD64 and ARM64 packages for systemd. Download `install.sh` and verify it with Cosign before installing. The installer downloads public assets without a GitHub login. [Download v0.16.3 install.sh](https://github.com/oamm/alauda/releases/download/v0.16.3/install.sh) · [Verification and installation guide](docs/AGENT.md#install-an-official-release)

After installation, open **Agents → Add agent** to copy the join command and watch for the first authenticated heartbeat. Use the hidden prompt or protected stdin when tokens must stay out of process arguments. Deleting an Agent revokes its identity and preserves check history. Reassign or detach assigned checks before deleting an Agent. [Enrollment and lifecycle](docs/AGENT.md#enroll-authorize-and-observe)

Enable Agents on Core with `REGISTRY_AGENTS_ENABLED=true` and `REGISTRY_AGENTS_CORE_URL` set to the reachable HTTPS origin. Provision the Core server CA to the Agent hosts. To issue managed Agent client certificates, configure the separate Agent CA and its custody key, then initialize it from **Settings → Agent identity**. [Agent identity setup](docs/AGENT_IDENTITY.md)

## Integration and development

- [REST and ConnectRPC APIs](docs/API.md) · [CLI](docs/CLI.md) · [Runtime configuration](docs/CONFIGURATION.md)
- [Architecture](docs/ARCHITECTURE.md) · [Production checks and incident procedures](docs/SECURITY_OPERATIONS.md)
- [Development workflow](docs/DEVELOPMENT.md) · [Issue tracker](https://github.com/oamm/alauda/issues)

Alauda is licensed under the [Apache License, Version 2.0](LICENSE).

Configure outbound health destinations in **Administration / Network / Network policies**. Existing independent deployment restrictions remain effective until operator migration. See [network authorization and migration](docs/NETWORK_AUTHORIZATION.md).

## Build version 0.16.3 from source

Build the current Core and embedded Web Console together:

```sh
docker build --target core --build-arg BUILD_VERSION=0.16.3 --build-arg BUILD_TYPE=local -t local/alauda:0.16.3 .
```

Local builds retain a visible local build identity. The bundled CLI uses the same server authorization as the Web Console. Use `alauda health checks --help` to configure and test monitoring, and `alauda security network-policies --help` to inspect destination authorization. [CLI](docs/CLI.md) · [Network authorization](docs/NETWORK_AUTHORIZATION.md)
