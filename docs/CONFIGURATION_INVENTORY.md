# Configuration ownership

On standalone binaries, Docker, Docker Compose, and Kubernetes, a running Core reads Settings from its application database. Keep the database or its data volume across upgrades and container recreation. The development launcher supplies bootstrap values to the same Core binary. Operational configuration changes do not require a database migration or access to the container orchestrator.

## Resolution and recovery

For operational properties, Core uses the following order.

1. Deployment enforcement for a named property.
2. A saved application override.
3. The explicit command-line flag or environment variable supported for the property. An explicit `--log-level` takes precedence over `REGISTRY_LOG_LEVEL`.
4. YAML from `--config`, `REGISTRY_CONFIG`, or `config.yaml`.
5. Built-in defaults.

Existing installations keep their saved overrides and audit history on upgrade. The operational endpoint is read-only. To migrate a legacy value, inspect **Settings > General > View diagnostics**, set the desired deployment value and list its property in `enforceOperational` (or `REGISTRY_ENFORCE_OPERATIONAL`). Restart all Core replicas and verify the effective value and source in diagnostics. Leave enforcement in place while the deployment owns the property. Removing enforcement reactivates the retained override. New installations use deployment values directly.

## Internal process diagnostics

| Property | Bootstrap sources | Behavior |
| --- | --- | --- |
| `server.logLevel` | YAML, `REGISTRY_LOG_LEVEL`, `--log-level`, default | Applies immediately to Core logging |
| `health.checkInterval` | YAML, default | Applies immediately to scheduling cadence. Existing checks retain their own intervals |
| `health.perDestination` | YAML, default | Applies immediately to admission of checks for a destination. Existing work completes |
| `health.workerCount` | YAML, `REGISTRY_HEALTH_WORKERS`, default | Restart rebuilds the scheduler's worker pool and Core executor concurrency limit |
| `server.readTimeout`, `server.writeTimeout` | YAML, defaults | Restart creates the HTTP server with the new request deadlines |
| `discoveryInsights.enabled`, `discoveryInsights.flushInterval` | YAML, defaults | Restart creates or stops the collector and sets its cadence. Stored discovery activity is retained |

## Existing application administration

| Property or record | Sources and precedence | Behavior and location | Sensitivity or boundary |
| --- | --- | --- | --- |
| Public status publication, title, description, history range and grouping | Database over built-in defaults | Live in **Settings → Public status page** | Published content is intentionally public. Check publication approval remains explicit |
| Retention policies and cleanup schedule | Database. `health.resultRetentionHours` seeds legacy retention once | Live through **Data retention** and **Storage & maintenance** | Destructive retention uses the existing preview and confirmation rules |
| Default network policy and managed rules | Database within independently enforced deployment policy | Live through **Network → Network policies** | Administrative authorization and audit. A rule cannot override protected destinations or the deployment ceiling |
| Infisical providers, references, credential registration, and scope bindings | Database. Deployment profiles and keys retain their existing policy restrictions | Live through **Secret providers**, **Secret references**, and **Credential management** | Credentials are encrypted and write-only. Provider origins require explicit authorization |
| Agent registration, enrollment, certificate issuance, and revocation | Database plus approved trust material | Live through **Agents** and **Settings → Agent identity** where available | Enrollment tokens and private keys remain protected. Agent identity and local execution grants are independently validated |
| Users, roles, application keys and API tokens | Database within bootstrap authorization | Live through **Security → Access Management** | Scoped mutations and credential rotation retain existing approval and audit behavior |
| Health check definitions and authorization bindings | Database, REST or console | Live per check under **Health** | Existing check settings remain authoritative. The legacy global timeout and success/failure threshold fields are not live defaults used by check creation |
| Alert rules, channel settings and incidents | Database within delivery and network policy | Live in **Alerts** and **Incidents** | The deployment continues to authorize pinned outbound delivery |
| Listener protocol, public endpoint, external proxy trust, certificates, approved SAN selection and renewal | Confirmed TLS journal before bootstrap. Approved host ceiling and custom trust belong to deployment | Transactional in **Settings → TLS & Certificates**. Core verifies the actual listener and requires confirmation at the candidate origin before the 180-second deadline | Native Managed HTTPS defaults to application ownership. Set `tlsOwnership: deployment` to retain deployment ownership. Protect the private journal and CA |

## Deployment-controlled properties

| Property or family | Sources | Location and reason |
| --- | --- | --- |
| `server.address`, `server.port` | YAML or equivalent deployment arguments | Core retains its bound socket during transport changes. Port publication and host firewall rules belong to the deployment |
| `server.tlsCert`, `server.tlsKey`, `server.tlsDirectory`, `server.tlsActivationCAFile`, and bootstrap `server.tlsHosts` | YAML or documented environment aliases | **TLS & Certificates** can stage an approved native certificate. Mounted paths, CA trust, and SAN approval are controlled by the deployment as part of recovery and trust |
| `storage.provider`, `storage.path`, `storage.connectionString`, `storage.busyTimeout`, `storage.postgresMinimumTLSMode` | YAML, storage and PostgreSQL environment variables, defaults | **General** shows the provider. Storage and database trust are required before Settings can be loaded. Changing database identity or paths requires a coordinated deployment or migration |
| `health.allowedNetworks`, `allowedNetworksAsBoundary`, `allowedPorts`, `allowedDnsNames`, `minimumTLSMode`, `tlsRootCAFile`, and `cleartextCredentialGrants` | YAML and defaults | Fresh service socket permissions come from persisted Network policies. Legacy networks and ports can retain an independent operator ceiling. DNS question names govern standalone resolver checks. TLS floors, trust roots and credential restrictions remain deployment-owned. See [Network authorization](NETWORK_AUTHORIZATION.md) |
| `health.checkQueueCapacity`, `health.resultQueueCapacity`, `health.defaultTimeout`, `health.defaultFailureThreshold`, `health.defaultSuccessThreshold` | YAML and defaults | Queue capacity is an operational resource bound. The result capacity and global defaults lack a current configurable consumer. Actual check controls are in **Health** |
| `agents.enabled`, `agents.coreUrl`, `agents.certificates.*` | YAML, Agent enablement and origin environment aliases, defaults | **Agents** and **Agent identity** display the deployment gate and trust. Client-certificate verification, advertised origin, signing-key custody, and Agent security policy depend on deployed ingress and startup identity |
| `auth.enabled`, `auth.bootstrapAdminUsername`, `auth.bootstrapAdminEmail`, `auth.bootstrapCredentialPath`, `auth.registryWriters`, `auth.sessionCookieName`, `auth.tokenTTL`; `server.devMode` | YAML, documented auth and development environment variables and flags, defaults | Bootstrap identity, machine-writer assignments and authentication boundaries are needed before management access. Changing them in-place could invalidate sessions or expand workload permissions |
| `secretProviders.enableDevelopmentResolution`, `authenticationProfiles`, `applicationCredentials.connections`, `applicationCredentials.allowRegistration`, and custody key paths | YAML and existing protected key or credential sources | **Secret providers** and **Credential management** show capability. Deployment ceilings and encryption custody remain independent. Live credential registration does not widen secret-execution authorization |
| `discoveryInsights.recentlyDiscoveredThreshold`, `inactiveThreshold`, `consumerTracking.*`, `serviceTopology.*` | YAML and defaults | Existing deployment controls for interpretation, cardinality, and response limits. No Settings editor is added for these advanced limits |
| `rateLimit.*`, `telemetry.*`, `alerts.webhookTargets`, `alerts.enabled`, `alerts.cooldown`, `alerts.maxRetries` | YAML, documented rate-limit and telemetry environment variables, defaults | Ingress safeguards and pinned delivery are controlled at deployment time. Current telemetry exporter and global alert compatibility fields are not exposed as editable controls |
| Host port publication, proxy routing, data mounts, runtime resources, encryption roots, Agent CA key, and local Agent executor configuration | Container or host configuration, protected files and environment | Infrastructure and key custody require independently authorized access. The console never returns secret values or attempts to reconfigure the host |

[TLS requirements and recovery](SERVER_TLS.md) · [Network and storage administration](ADMINISTRATION.md) · [External provider custody](EXTERNAL_SECRET_PROVIDERS.md)
