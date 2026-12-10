# Deployment Guide

## Deployment options

Run the verified versioned `oamm/alauda` image as a standalone Docker container with a persistent volume at `/data`. Use managed HTTPS to provision a dedicated server CA in that volume, or mount administrator-issued certificate files read-only. [Standalone Docker](DOCKER.md) · [TLS modes and migration](SERVER_TLS.md)

An existing Compose deployment can reference the published image and retain its volumes and runtime settings. The `run-app.ps1` script and building with the repository's base Compose file are development workflows. [Development setup](DEVELOPMENT.md)

For native deployment, start `registry server` with `REGISTRY_CONFIG` pointing to the authorized configuration file. Build the web assets into the server binary when distributing the console.

Keep `server.devMode: false`. On the first startup, Core creates the `root` administrator and writes a one-time credential to `auth.bootstrapCredentialPath`. Retrieve it through authorized access and change the password at first sign-in.

## Upgrades

Record the current version, image digest, database engine, volumes and settings. Back up and restore into an isolated target before proceeding. Stop writers, start Core with the same storage configuration, and allow its migrations to complete. Verify readiness, version, permissions, history and agent health. Consult the [release notes](../CHANGELOG.md) before rolling back a migrated database.

See [Agent operations](AGENT.md) for distributed checks and [Agent identity](AGENT_IDENTITY.md) for certificate trust, renewal, and custody.

## Health And Metrics

| Endpoint   | Purpose                                                                                               |
| ---------- | ----------------------------------------------------------------------------------------------------- |
| `/healthz` | Process liveness                                                                                      |
| `/readyz`  | Database readiness                                                                                    |
| `/version` | Running Core version, channel, and available build metadata. Requires authentication with read scope. |
| `/metrics` | Prometheus text metrics; requires unrestricted environment scope and `metrics.read`                   |

## Storage Providers

Select PostgreSQL explicitly for multiple Alauda replicas, HA and higher write concurrency. Use a reachable connection URL with `sslmode=verify-full`. SQLite is the default and supports single-instance deployments on a local filesystem with low or moderate write volume. Persist its data directory, restrict access to the Core identity and keep the database file dedicated to one instance. See [Storage Providers](STORAGE.md) for configuration and limitations.

## SQLite Backups

Run SQLite in WAL mode, which the server enables on startup. Back up the database with the SQLite online backup API where possible. If filesystem backups are used, copy the `.db`, `.db-wal`, and `.db-shm` files together while the server is stopped or quiesced.

Recommended schedule:

- Hourly backups for high-change environments.
- Daily retained backups for 30 days.
- Monthly retained backups for 12 months.
- Restore tests at least quarterly.

## Retention

Historical cleanup is configured in Settings and starts paused. The scheduler applies persisted retention policies in bounded batches, and audit logs remain protected. See [Network security and data retention](ADMINISTRATION.md) for migration and recovery.

## Security Checklist

For unencrypted registry access from RFC6598 addresses, isolate the listener at
ingress and explicitly allow the approved clients in **Trusted HTTP Source Networks**.
Check the source address visible after NAT or proxying. Core cannot determine tunnel
membership or verify firewall isolation. [HTTP deployment examples](HTTP_API_COMPATIBILITY.md#deployment-examples)

- Keep authentication enabled; production cannot disable it.
- Keep `server.devMode` disabled.
- Protect the bootstrap credential file and remove it after securely recording the temporary credential.
- Replace the temporary root password on first login.
- Set `rateLimit.enabled`.
- Store config secrets outside source control.
- Scrape `/metrics` and alert on `/readyz` failures.
