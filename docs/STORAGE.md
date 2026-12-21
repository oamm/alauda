# Storage Providers

SQLite is the default for local development and single-instance deployments. PostgreSQL is available for multiple Core replicas and workloads with higher write concurrency. Both engines use the same repositories and API contracts.

## Configuration

```yaml
storage:
  provider: sqlite
  connectionString: "./data/registry.db"
  busyTimeout: 5s
```

Use `ALAUDA_STORAGE_PROVIDER` to select `sqlite` or `postgres`. Set `ALAUDA_DATABASE_URL` to a SQLite file path or a PostgreSQL connection URL for the chosen provider. `REGISTRY_STORAGE_PATH` sets the legacy SQLite path when no connection string is configured. Existing PostgreSQL URLs and the `ALAUDA_POSTGRES_*` component settings continue to select PostgreSQL when a provider is omitted. Explicit provider settings take precedence. An unavailable PostgreSQL database causes startup to fail.

SQLite turns on foreign keys for each connection and uses WAL on writable files. The default busy timeout is five seconds. Four pooled connections support concurrent reads while write transactions obtain the writer lock before reading state they intend to change. SQLite allows one writer at a time. Use local storage with reliable file locking and dedicate the file to one Core instance. New files on Unix use owner-only permissions and new data directories are private. On Windows, protect the directory with inherited access controls. Review the permissions on existing databases and their directory.

Each Core can retain up to 12 idle PostgreSQL sessions between request bursts. A session becomes eligible for closure after one idle minute. Account for these sessions per replica when sizing PostgreSQL connection capacity. The protected metrics endpoint reports closures caused by the idle limit and by idle expiration separately.

## Development

```sh
./scripts/dev.sh
./scripts/dev.sh --db sqlite
./scripts/dev.sh --db postgres
```

### PostgreSQL transport

`ALAUDA_DATABASE_URL` overrides the YAML connection URL and the component variables. When constructing the URL from components, `ALAUDA_POSTGRES_SSLMODE` overrides its `sslmode` and defaults to `verify-full` if the YAML URL has no mode. The independent storage policy `storage.postgresMinimumTLSMode` defaults to `verify-full` in production and permits explicit `disable` in development. Use `ALAUDA_POSTGRES_MINIMUM_TLS_MODE` to override the deployment minimum. An external PostgreSQL connection requires a single explicit `sslmode`. The driver modes `allow` and `prefer` are rejected because they may attempt an unencrypted connection.

| Mode          | pgx behavior                                                                                                 |
| ------------- | ------------------------------------------------------------------------------------------------------------ |
| `disable`     | No TLS negotiation or CA loading                                                                             |
| `require`     | TLS required. With a root CA supplied, pgx also verifies the chain. Hostname verification is not guaranteed. |
| `verify-ca`   | TLS with CA chain and validity verification                                                                  |
| `verify-full` | TLS with chain, validity and server-name verification                                                        |

Start SQLite from the repo root with `.\scripts\run-app.ps1`. For a disposable local PostgreSQL instance that accepts cleartext, supply the password using the deployment environment or a protected PostgreSQL password file.

```powershell
$env:ALAUDA_DATABASE_URL = 'postgres://registry@localhost:5432/alauda?sslmode=disable'
.\scripts\run-app.ps1 -Database PostgreSQL
```

For production, provision the connection URL with the actual server hostname and mount a trusted CA if necessary. The default minimum is already `verify-full`.

```yaml
storage:
  provider: postgres
  postgresMinimumTLSMode: verify-full
  connectionString: "postgres://registry@postgres.internal:5432/alauda?sslmode=verify-full&sslrootcert=/etc/alauda/certs/ca.pem"
```

On an isolated private deployment where cleartext is an explicit operational requirement, set both `postgresMinimumTLSMode: disable` and `sslmode=disable` in the storage URL. Apply network segmentation appropriate for traffic containing database credentials and data. With the external PostgreSQL Compose overlay, set the minimum through `ALAUDA_POSTGRES_MINIMUM_TLS_MODE` and supply the URL including its mode. Existing verified installations can retain their configuration. [pgx transport implementation](https://github.com/jackc/pgx/blob/v5.9.2/pgconn/config.go)

### Health Check transport

PostgreSQL, Redis and gRPC accept `metadata.tlsMode` in the same four modes. HTTP and HTTPS retain their scheme-specific transports. TCP reachability and DNS do not negotiate TLS. A TLS certificate check still verifies identity and expiry. The default Core floor `health.minimumTLSMode: disable` retains existing transport behavior. Set `verify-full` to require full verification for application probes. The transport floor operates alongside the existing network ceiling and managed rules. Agent TCP/TLS operations retain their independently installed policies and the Core-Agent channel retains its HTTPS requirement.

Examples for a registered and network-authorized target:

| Type                  | Metadata                                                   | Evidence                                                         |
| --------------------- | ---------------------------------------------------------- | ---------------------------------------------------------------- |
| PostgreSQL, cleartext | `{"tlsMode":"disable","operation":"postgres-connect"}`     | Fixed credentialless startup exchange                            |
| PostgreSQL, TLS       | `{"tlsMode":"verify-full","operation":"postgres-connect"}` | PostgreSQL SSL negotiation and verified handshake                |
| Redis, cleartext      | `{"tlsMode":"disable","operation":"redis-ping"}`           | Bounded PING response, with a challenge reported as blocked      |
| Redis, TLS            | `{"tlsMode":"verify-full","operation":"redis-ping"}`       | Verified transport and successful PING for an unprotected server |

Core uses its OS trust by default. An operator can mount a PEM trust bundle and set `health.tlsRootCAFile` for Health Checks. This bundle replaces the system roots for those checks. The form shows the trust source category and the registered identity. It accepts neither arbitrary paths nor a user-supplied server-name override.

PostgreSQL, Redis, and gRPC default to Verify full. Saved checks keep their selected modes. A TLS failure stops the check before protocol authentication or secret resolution, with no plaintext fallback.

The same deployment floor applies to all credential sources. Existing Direct envelopes and Secret Provider approvals remain bound to their configured use. An explicit change to a bound transport requires replacing the Direct credential or approving the Secret Provider binding again through the existing workflow. Remove the retired `health.cleartextCredentialGrants` setting from deployment configuration. Set `health.minimumTLSMode` to the required minimum for monitored service connections. Use trusted, isolated networks for plaintext checks. Core management, Agent communication, and Infisical retain their independent HTTPS requirements.

The SQLite launcher persists data at `.artifacts/alauda-dev.db` by default. With PostgreSQL, provide `ALAUDA_DATABASE_URL` for an existing server or let the helper start the bundled development container. The bundled database is published on the Docker host's loopback interface. With a remote Docker context, run the helper on that host or use an existing authorized forwarding setup and configure `ALAUDA_POSTGRES_HOST` and `ALAUDA_POSTGRES_PORT`. [Development and Compose commands](DEVELOPMENT.md)

Use `go test ./...` to exercise SQLite. Run the suite with `ALAUDA_TEST_POSTGRES_URL` pointing to a disposable PostgreSQL instance to include the PostgreSQL migration and repository contracts.

For the native transport integration tests, provision loopback PostgreSQL and Redis fixtures with separate cleartext and TLS listeners. Use a short-lived fixture CA and a server certificate for the listener address. Set `ALAUDA_TEST_POSTGRES_URL` and `ALAUDA_TEST_POSTGRES_TLS_URL` to the fixture database URLs and `ALAUDA_TEST_TRANSPORT_CA` to the PEM bundle. Use the same synthetic credentials on both PostgreSQL listeners, with access to the `postgres` database. Set the `ALAUDA_TEST_MONITOR_POSTGRES_CLEAR`, `ALAUDA_TEST_MONITOR_POSTGRES_TLS`, `ALAUDA_TEST_MONITOR_REDIS_CLEAR` and `ALAUDA_TEST_MONITOR_REDIS_TLS` variables to the corresponding loopback addresses with ports. Run the transport integration tests with:

```sh
go test ./internal/storage ./internal/health -run 'TestPostgresTransportAgainstLocalServers|TestLiveMonitoringTransports|TestCredentialedPostgresTransportAgainstLocalServers' -count=1 -v
```

## Migrations

The migration runner applies the shared ordered migration sequence transactionally and records each filename in `migrations`. SQLite uses the existing migration SQL; PostgreSQL has provider-specific fragments for migrations 005 and 023 to preserve the logical schema while using portable physical types and chronology indexing. PostgreSQL uses native boolean columns and partial indexes. IDs are generated by the application as UUID strings. JSON documents are serialized as text in both providers, with JSON operations adapted inside storage.

## Production And Backups

PostgreSQL is recommended for production clusters, multiple server replicas, HA, high concurrency, and larger operational histories. Configure TLS and credentials through a secret manager or protected environment variables. The application never starts Docker or provisions a database at runtime.

For PostgreSQL, use database-native backups and test restores. For SQLite, prefer the online backup API. If copying files directly, stop or quiesce the server and account for the database, WAL, and shared-memory files together. Keep SQLite data on a local filesystem with reliable locking; do not share the database file across hosts.

Some SQL remains provider-specific inside `internal/storage`: PostgreSQL placeholder syntax, JSON extraction/update, boolean literals, timestamps, and conflict handling are adapted there. SQLite remains a single-writer database, so a higher write rate may increase request latency even with WAL enabled.

### Independent Health Check migration

Migration `048_independent_health_checks.sql` makes the Registry association optional and adds direct target and measurement-boundary fields to `health_checks`. Direct targets reference an Environment. Existing checks keep their IDs, Registry associations, credential envelopes, and provider bindings. Health Results and incidents keep their historical IDs and references. SQLite rebuilds the affected tables transactionally and checks foreign keys before committing. PostgreSQL alters the existing tables in place. Concurrent startup attempts recheck the migration ledger after taking the migration lock.

Core writes the resolved target context to new result history. Earlier versions may have recorded only partial destination details. An earlier measurement cannot contribute to current health or availability after reassociation. Back up the data and custody key before upgrading. A binary built for the earlier schema cannot administer direct targets.

Migration `052_secret_environment_scope.sql` adds explicit multi-environment
scopes for secret groups and stable mapping IDs for both new and existing
aliases. Existing IDs, scalar scopes, binding revisions and ciphertext are
preserved. New local envelopes bind a canonical set of environment IDs when
several are selected. Upgrade Core replicas together before using the new
fields. Restore a compatible backup for a downgrade.

Migration `053_agent_host_pin.sql` adds an optional last-reported address pin for assigned Agent hostname checks. It preserves existing identities, environment grants and literal-check revisions. Upgrade Core replicas before installing Agents configured to use hostname pins.
