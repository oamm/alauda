# Docker Image

The production image contains Core, the Web Console, and the public CLI. Set `ALAUDA_IMAGE` to the versioned `oamm/alauda` image listed in the [official release notes](https://github.com/oamm/alauda/releases).

```bash
docker pull "$ALAUDA_IMAGE"
docker run --name alauda -d -p 127.0.0.1:9700:9700 -v alauda-data:/data \
  -e REGISTRY_TLS_MODE=auto -e REGISTRY_TLS_HOSTS=localhost,127.0.0.1 \
  "$ALAUDA_IMAGE"
```

The example serves managed HTTPS and writes its certificate state to the persistent volume. Export the public CA and provision client trust before signing in. Use `registry probe` to check HTTPS readiness from the container. [TLS mode, trust, and renewal instructions](SERVER_TLS.md)

For custom certificates, an HTTPS reverse proxy, or an explicitly private HTTP listener, use the corresponding transport settings with the same image and persistent volume. Core probes its own listener, which uses HTTP in external and disabled modes. [Standalone Docker transport examples](SERVER_TLS.md#standalone-docker-with-nginx)

The image defaults to SQLite at `/data/alauda.db` for a single-node deployment. For external PostgreSQL, supply `ALAUDA_DATABASE_URL` through your deployment environment. Use a hostname reachable from the container that matches the server certificate, `sslmode=verify-full` and a trusted CA. Percent-encode special characters in URL credentials.

```bash
docker run --name alauda -p 127.0.0.1:9700:9700 -v alauda-data:/data -d \
  -e REGISTRY_TLS_MODE=auto -e REGISTRY_TLS_HOSTS=localhost,127.0.0.1 \
  -e ALAUDA_STORAGE_PROVIDER=postgres -e ALAUDA_DATABASE_URL \
  "$ALAUDA_IMAGE"
```

The image also supports the `ALAUDA_POSTGRES_*` component variables. [Configuration reference](CONFIGURATION.md) ? [Compose options](DEVELOPMENT.md#docker-compose)

## Upgrade an existing container

Record the current port bindings, networks, environment settings, mounts, and restart policy. Back up the registry data and verify restoration before starting the upgraded Core. Preserve the deployment's database connection and transport settings. If enabling managed HTTPS for a PostgreSQL-backed Core, mount persistent storage at `/data` for the server CA and certificate state. Recreate the container with the new image and original runtime settings. Keep the previous container and image until the new listener and data are verified.

Check readiness with `docker exec alauda registry probe`. Export the public `ca.crt` from `/data/tls` and verify the advertised HTTPS endpoint from a client that trusts that CA. Recreating the Core with the same TLS volume preserves its identity.

### Automate a standalone PostgreSQL upgrade

Use `scripts/update-production.py` for a standalone Core with managed HTTPS, PostgreSQL, a named `/data` volume, and read-only configuration files on Docker's default bridge. Run it on the Linux Docker host or supply an existing SSH target. Use an installed PostgreSQL image matching the database major version and a root-owned GPG passphrase file with mode `0600`.

```sh
python scripts/update-production.py v0.18.6 --ssh-target root@registry.example \
  --origin https://registry.example:9700 --postgres-image postgres:17-alpine \
  --backup-directory /root/alauda-upgrades --backup-key /root/.config/alauda/backup-key
```

The updater reads the digest from the published stable release, checks its version and revision on the Docker host, and creates encrypted database, data volume, and configuration backups. It restores and starts the candidate on an isolated network before taking production offline for the cutover. It checks the existing HTTPS identity and anonymous access boundary, and retains the previous container. Use `--rehearse-only` to stop after the restore rehearsal.

For v0.17.0 to v0.18.0, the updater verifies that migration 049 is the sole addition to the migration journal and checks the existing secret providers, references, groups, memberships, and bindings against the migrated data. If cutover fails after the schema changes, use the encrypted cutover backup to recover v0.17.0. Other schema-changing upgrades require their release-specific migration procedure.

For v0.18.0 to v0.18.1, the updater expects exactly migrations 050 and 051. It checks that every existing instance and registered monitor retains its environment, and verifies the original instances, endpoints, Network policy, and credential configuration. After a schema-changing cutover, use the matching encrypted cutover backup to restore v0.18.0.

For v0.18.4 to v0.18.6, the updater expects exactly migration 052. It verifies the existing providers, encrypted secret definitions, instance and Health Check environments, group scopes and aliases, and Health Check bindings. The comparison checks that each migrated mapping uses the original secret ID and that ungrouped credentials retain null mapping IDs. After a schema-changing cutover, use the matching encrypted cutover backup to restore v0.18.4.

For v0.18.6 to v0.18.7, the updater expects exactly migration 053. It verifies the existing Agent identities, assignments and environment grants, and confirms the new address pins start empty. Upgrade the Agent and executor after Core. Use the matching encrypted cutover backup to restore v0.18.6.

## Enable Agent enrollment

On the existing Core container, add `REGISTRY_AGENTS_ENABLED=true` and set `REGISTRY_AGENTS_CORE_URL` to the actual HTTPS origin reachable by the Linux Agents. Include that name or IP in the server certificate and distribute the public server CA to the Agent hosts. Deployments issuing managed Agent client certificates also configure `agents.certificates.managed: true` and supply the independently provisioned `ALAUDA_AGENT_CA_KEY` through their deployment secret mechanism. Initialize the Agent CA from **Settings → Agent identity** on a trusted HTTPS connection. [Agent identity and certificate custody](AGENT_IDENTITY.md#deploy-core)

## First sign-in

On first production startup, the container writes the one-time root bootstrap credential to `/data/bootstrap-admin-credential`. Mount `/data` to persist it, or read it directly from the running container:

```bash
docker exec alauda cat /data/bootstrap-admin-credential
```

The container starts the server through `/usr/local/bin/registry server`. The canonical CLI is `/usr/local/bin/alauda`; `registryctl` remains a compatibility alias:

```bash
docker run --rm --entrypoint alauda "$ALAUDA_IMAGE" --help
docker run --rm --entrypoint registryctl "$ALAUDA_IMAGE" services --help
```

For a registry publish, choose the fully qualified image name explicitly:

```bash
docker build -t ghcr.io/example/alauda:0.1.0 .
docker push ghcr.io/example/alauda:0.1.0
```

The Make target accepts the same override: `make docker-build IMAGE=ghcr.io/example/alauda:0.1.0` and `make docker-push IMAGE=ghcr.io/example/alauda:0.1.0`.

## Optional Infisical integration

An existing standalone Core container can use Infisical in an isolated authenticated development deployment. Reuse the deployed image and supply the Core YAML, trust files, and environment variables through its runtime configuration. The [standalone Docker instructions](EXTERNAL_SECRET_PROVIDERS.md#docker-standalone) explain when to restart or recreate the container and how to preserve its storage and network settings.

## Standalone executable

Build the native CLI without running Docker:

```bash
go build -o bin/alauda ./cmd/registryctl
```

On Windows, use `go build -o bin/alauda.exe ./cmd/registryctl`. The CLI consumes the public server API; it does not require a local database. Supply ALAUDA_URL and ALAUDA_TOKEN through the environment. CLI configuration never stores bearer credentials.
