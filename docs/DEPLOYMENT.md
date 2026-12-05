# Deployment Guide

## Production Startup

```powershell
$env:REGISTRY_CONFIG="config.production.yaml"
registry server
```

Use `server.devMode: false`. Production API resources are protected by default. On the first start, Alauda creates the `root` administrator and writes a one-time temporary credential to `auth.bootstrapCredentialPath` (default `./data/bootstrap-admin-credential`) with restrictive permissions. Retrieve that file once, sign in, and change the password. The credential is never regenerated or printed on later restarts.

## Health And Metrics

| Endpoint   | Purpose                                                                             |
| ---------- | ----------------------------------------------------------------------------------- |
| `/healthz` | Process liveness                                                                    |
| `/readyz`  | Database readiness                                                                  |
| `/version` | Binary version metadata; authenticated                                              |
| `/metrics` | Prometheus text metrics; requires unrestricted environment scope and `metrics.read` |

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

- Keep authentication enabled; production cannot disable it.
- Keep `server.devMode` disabled.
- Protect the bootstrap credential file and remove it after securely recording the temporary credential.
- Replace the temporary root password on first login.
- Set `rateLimit.enabled`.
- Store config secrets outside source control.
- Scrape `/metrics` and alert on `/readyz` failures.
