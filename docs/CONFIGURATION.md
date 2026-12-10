# Configuration Reference

Internal process values resolve from deployment enforcement, saved application overrides, explicit CLI flags or environment variables, YAML, and built-in defaults, in that order. Deployment-controlled properties are resolved during startup. [Configuration inventory and ownership](CONFIGURATION_INVENTORY.md)

## Core Settings

```yaml
server:
  address: "0.0.0.0"
  port: 9700
  devMode: false
  logLevel: "info"
  readTimeout: 15s
  writeTimeout: 15s

storage:
  provider: sqlite
  path: "./data/registry.db"
  busyTimeout: 5s

auth:
  enabled: true
  bootstrapAdminUsername: "root"
  bootstrapAdminEmail: "root@example.local"
  bootstrapCredentialPath: "./data/bootstrap-admin-credential"
  sessionCookieName: "alauda_session"
  tokenTTL: 24h

rateLimit:
  enabled: true
  requestsPerMinute: 600
  burst: 60
```

### Core transport

`server.api.sourceNetworkMode` selects `private-only` (default) or
`private-and-shared`. The latter makes RFC6598 ranges eligible for explicit
entries in `server.api.allowedHttpNetworks`. `REGISTRY_API_SOURCE_NETWORK_MODE`
overrides the YAML bootstrap value. The persisted policy takes precedence and
can be changed at runtime. [HTTP registry compatibility](HTTP_API_COMPATIBILITY.md)

`server.tlsMode` selects `auto`, `manual`, `external`, or `disabled`. Settings can activate all four modes on the same bound port. Set `server.tlsOwnership: deployment` or `REGISTRY_TLS_OWNERSHIP=deployment` to keep deployment ownership. A confirmed transport transaction persists the listener protocol, public origin and trusted proxies. In external mode, specify an HTTPS origin in `server.publicBaseURL` and the proxy's source IP addresses or CIDRs in `server.trustedProxies`. The deployment overrides are `REGISTRY_TLS_MODE`, `REGISTRY_PUBLIC_BASE_URL`, and `REGISTRY_TRUSTED_PROXIES` (comma-separated). [Transport configuration, deployment examples, and recovery](SERVER_TLS.md)

## Discovery Insights

```yaml
discoveryInsights:
  enabled: true
  flushInterval: 15s
  recentlyDiscoveredThreshold: 1h
  inactiveThreshold: 24h
  consumerTracking:
    enabled: true
    maxConsumersPerService: 1000
    maxConsumerRelationships: 100000
    maxConsumerNameLength: 128
    maxConsumerNamespaceLength: 128
```

Durations must be positive. The inactivity threshold must exceed the recent threshold. Disabling collection preserves the stored counts and timestamps. This setting is independent of OpenTelemetry. See [Service Discovery Insights](SERVICE_DISCOVERY.md#service-discovery-insights) for classification, persistence, and visibility.

Consumer limits must be positive. The identity lengths can be lowered to match the installation's naming policy, with 128 as the maximum. General `discoveryInsights.enabled: false` stops both kinds of collection. Setting only `consumerTracking.enabled: false` preserves consumer relationships and continues recording general discovery activity as historical unclassified. Lowering the cardinality limits preserves existing records and constrains new relationships. All Alauda replicas should use the same limits.

## Service Topology

```yaml
serviceTopology:
  defaultDepth: 1
  maxDepth: 3
  defaultMaxNodes: 100
  maxNodes: 250
  maxEdges: 500
```

All limits are positive integers. Deployments can lower the maximum depth, number of nodes, and number of edges. The hard ceilings are 3 levels, 250 nodes, and 500 edges. Default depth and default nodes must fit their configured maxima. Topology reads existing consumer observations when collection is disabled.

## Environment Variables

| Variable                                  | Description                                                                                                                                          |
| ----------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `REGISTRY_CONFIG`                         | YAML config file path                                                                                                                                |
| `REGISTRY_ADDRESS`                        | HTTP bind address                                                                                                                                    |
| `REGISTRY_PORT`                           | HTTP bind port                                                                                                                                       |
| `REGISTRY_TLS_CERT`                       | PEM server certificate chain file                                                                                                                    |
| `REGISTRY_TLS_KEY`                        | PEM server private key file                                                                                                                          |
| `REGISTRY_TLS_MODE`                       | Native server TLS mode. See [server TLS settings](SERVER_TLS.md).                                                                                    |
| `REGISTRY_TLS_HOSTS`                      | Comma-separated DNS names and IP SANs for managed TLS.                                                                                               |
| `REGISTRY_TLS_DIRECTORY`                  | Dedicated persistent directory for managed server TLS state.                                                                                         |
| `REGISTRY_TLS_AUTO_RENEW`                 | Enable automatic server certificate renewal in managed mode. Defaults to true.                                                                       |
| `REGISTRY_AGENTS_ENABLED`                 | Overrides `agents.enabled` with a boolean                                                                                                            |
| `REGISTRY_AGENTS_CORE_URL`                | Overrides `agents.coreUrl` with the HTTPS Agent origin                                                                                               |
| `ALAUDA_AGENT_CA_KEY`                     | Optional deployment secret for [managed agent certificates](AGENT_IDENTITY.md). Standard Base64 encoding of 32 independently generated random bytes. |
| `REGISTRY_DEV_MODE`                       | Enables development bypasses                                                                                                                         |
| `REGISTRY_STORAGE_PATH`                   | SQLite database path                                                                                                                                 |
| `ALAUDA_STORAGE_PROVIDER`                 | `postgres` (default) or `sqlite`                                                                                                                     |
| `ALAUDA_DATABASE_URL`                     | PostgreSQL URL or SQLite database file                                                                                                               |
| `ALAUDA_POSTGRES_HOST`                    | PostgreSQL host when building the URL from components                                                                                                |
| `ALAUDA_POSTGRES_PORT`                    | PostgreSQL port when building the URL from components                                                                                                |
| `ALAUDA_POSTGRES_USER`                    | PostgreSQL user when building the URL from components                                                                                                |
| `ALAUDA_POSTGRES_PASSWORD`                | PostgreSQL password when building the URL from components                                                                                            |
| `ALAUDA_POSTGRES_DATABASE`                | PostgreSQL database when building the URL from components                                                                                            |
| `ALAUDA_POSTGRES_SSLMODE`                 | PostgreSQL sslmode when building the URL from components                                                                                             |
| `ALAUDA_POSTGRES_MINIMUM_TLS_MODE`        | Deployment minimum for PostgreSQL storage, overriding YAML                                                                                           |
| `REGISTRY_HEALTH_WORKERS`                 | Health worker count                                                                                                                                  |
| `REGISTRY_TELEMETRY_ENABLED`              | Enable OpenTelemetry provider                                                                                                                        |
| `REGISTRY_OTLP_ENDPOINT`                  | OTLP endpoint reserved for exporter wiring                                                                                                           |
| `REGISTRY_AUTH_ENABLED`                   | Require auth for API routes                                                                                                                          |
| `REGISTRY_BOOTSTRAP_ADMIN_USERNAME`       | Bootstrap admin username                                                                                                                             |
| `REGISTRY_BOOTSTRAP_ADMIN_EMAIL`          | Bootstrap admin email                                                                                                                                |
| `REGISTRY_BOOTSTRAP_CREDENTIAL_PATH`      | One-time restricted bootstrap credential file                                                                                                        |
| `REGISTRY_AUTH_SESSION_COOKIE`            | Browser session cookie name                                                                                                                          |
| `REGISTRY_AUTH_TOKEN_TTL`                 | Login token TTL, for example `24h`                                                                                                                   |
| `REGISTRY_RATE_LIMIT_ENABLED`             | Enable API rate limiting                                                                                                                             |
| `REGISTRY_RATE_LIMIT_REQUESTS_PER_MINUTE` | Per-client refill rate                                                                                                                               |
| `REGISTRY_RATE_LIMIT_BURST`               | Per-client burst capacity                                                                                                                            |

## Validation

The server validates the storage provider, positive health scheduler values, token TTL, rate-limit values, and security bootstrap settings before startup. Production authentication cannot be disabled. See [Storage Providers](STORAGE.md) for development and deployment guidance.

## Health Monitoring

Fresh installations authorize health service sockets through **Administration / Network / Network policies**, with Default deny. Legacy management modes and explicit operator ceilings require a reviewed transition. Standalone DNS questions retain their exact-name resolver restriction. Existing `health.resultRetentionHours` values seed the persisted retention policy. See [network migration and restrictions](NETWORK_AUTHORIZATION.md) and [retention](ADMINISTRATION.md).

## Optional Infisical integration

Register application-managed credentials in Settings on native Core HTTPS. An exact **Secret provider HTTPS** Allow rule for the host, port, Alauda environment, and Core is required within the existing deployment network limits. The application binds encrypted credentials to the chosen origin, authentication method, and access scope. Provider registration, connection verification, replacement, and retirement apply at runtime.

Individual secret resolution and authenticated health checks still require isolated development configuration with `server.devMode: true`, `auth.enabled: true`, and `secretProviders.enableDevelopmentResolution: true`. Existing deployment profiles use `secretProviders.authenticationProfiles` and the credentials supplied through their referenced environment variables. Direct scope declarations under `secretProviders.applicationCredentials.connections` retain their deployment limits.

Core can initialize its encryption key in the persistent data directory. A deployment-managed `keyFile` takes precedence over the legacy `ALAUDA_INFISICAL_CUSTODY_KEY`. Changes to deployment profiles and key files require a Core restart. [Provider registration, deployment options, and key recovery](EXTERNAL_SECRET_PROVIDERS.md)

## Network authorization

[Runtime allowed networks, deployment ceilings, precedence, environment overrides, and legacy migration](NETWORK_AUTHORIZATION.md). An explicitly configured but unavailable configuration file now fails startup.
