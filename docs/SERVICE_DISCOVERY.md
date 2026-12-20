# Service Discovery

Current Check, Instance and Service state aggregation is defined in [HEALTH_STATE.md](HEALTH_STATE.md). Discovery consumes that shared projection.

Alauda discovery is intentionally small: resolve a Service key in an Environment key, inspect candidates, or resolve a named Endpoint. Discovery respects enabled Instances and Endpoints and excludes known unhealthy or disabled Instances by default. Unknown health is retained as a usable candidate so a newly registered service can be discovered before its first check executes.

## Endpoint semantics

Service is the logical resource. Instance is the running/network location with a host-only address. Endpoint is a consumable interface of that Instance. EndpointKind describes that interface. Address is hostname/IP only, port is numeric, and path is optional only for HTTP/HTTPS.

Alauda discovers network endpoints. Canonical stored addresses are bare DNS names, IPv4 or IPv6, never schemes, embedded ports, credentials or paths. Registration rejects addresses that include a URI scheme, embedded port, credentials, query, fragment or path. Ports are 1..65535. Endpoint kind is explicit: `HTTP`, `HTTPS`, `GRPC`, `POSTGRES`, `REDIS`, `TCP`, `UDP`, or `CUSTOM`. Only HTTP/HTTPS have a URI scheme and optional path. gRPC, PostgreSQL, Redis, TCP, UDP and Custom return structured address + port + kind, and value formatting is host:port.

Example resolve payloads:

```json
{"service":"postgres","environment":"development","instance":{"name":"postgres-01","address":"192.168.0.109"},"endpoint":{"name":"default","kind":"POSTGRES","port":5432,"primary":true,"enabled":true},"resolvedValue":"192.168.0.109:5432"}
{"service":"api","environment":"development","instance":{"name":"api-01","address":"api.internal"},"endpoint":{"name":"default","kind":"HTTP","port":8080,"path":"/","primary":true,"enabled":true},"resolvedValue":"http://api.internal:8080/"}
```

Alauda does not manufacture technology-specific connection strings such as PostgreSQL DSNs, Redis URIs, Kafka bootstrap security settings or gRPC TLS URLs. Consumers own credentials, database names, Redis DB numbers, Kafka auth/TLS material and gRPC cleartext/TLS transport policy.

The list returns all eligible candidates, ordered by health and instance name.
Its `selection` carries the same instance and endpoint IDs that Core resolves,
or an error code when the assigned primary is unavailable.

Resolve by service key and environment. Add `instance=api-02` to select that
exact instance, independent of which instance is primary. An omitted instance
selects the explicitly assigned primary for that service and environment.
An assigned instance that is disabled, deregistered, excluded by the selected
health policy, or has no matching eligible endpoint returns
`primary_instance_unavailable`. Request another instance or list eligible
replicas when the caller is prepared to use an alternative.

Without a primary assignment, an eligible instance named `default` is preferred.
Other candidates rank Healthy first, then by instance name within each health
class. Within the selected instance, use the requested endpoint, the enabled
primary endpoint, or the first endpoint by name. An endpoint called `default`
has no effect on instance selection. With an explicit instance or assigned
primary, an endpoint filter is evaluated within that instance. With no
assignment or explicit instance, the existing endpoint filter limits replica
candidates before ranking. Core resolves deterministically.

Policies: `health=usable` (default) allows Healthy/Unknown/Degraded and excludes known Unhealthy/Disabled; `health=healthy` requires actual Healthy; `health=all` includes health states but still excludes disabled Instance/Endpoint and disabled Environment. Invalid policies fail validation. `healthy` means actual Healthy, not usable; `healthState` is explicit. No active check, monitoring disabled, or state older than the greater of five minutes and three active-check intervals means Unknown. Unknown is usable until a fresh check reports otherwise. Registration reports this same effective state, never invented health. Discovery replies use `Cache-Control: no-store`; clients may add deliberate short-lived local caching.

Checks bound to disabled/deleted Endpoints are not active checks. Invalid timestamps or timestamps more than one minute in the future also become Unknown. This prevents an unusable historical target or malformed clock value from indefinitely controlling routing.

A C# client needs one request for either the list endpoint or resolve. Prefer a structured model such as `DiscoveryEndpoint(string Address, int Port, EndpointKind Kind, string? Path)`. Compatibility helpers named like `GetFullAddress` should format HTTP/HTTPS as URI and non-URI kinds as host:port; they must not assume `http://` or invent `grpc://`/`tcp://`.

## Service Discovery Insights

Successful GETs on `/api/v1/discovery/{serviceKey}` and `/api/v1/discovery/{serviceKey}/resolve` record one discovery for the returned service and environment. The discovery response stays unchanged. Inspect the recorded activity on the existing administrative service list and detail responses.

| Activity | Default condition |
| --- | --- |
| `RECENT` | Less than one hour since the last recorded discovery |
| `IDLE` | At least one hour and less than 24 hours |
| `INACTIVE` | At least 24 hours |
| `NEVER_DISCOVERED` | Tracking is enabled and the service has no recorded discovery in scope |

The count measures successful Alauda lookups. A response with multiple instances or endpoints still counts once for the logical service. Administrative reads, registrations, health checks, reconciliation, failed requests, and empty results contribute no activity. A client's cached resolution, direct application traffic, and native Kubernetes DNS resolution bypass the Alauda discovery handler and contribute no activity. Older services start with no recorded history at migration.

`discoveryInsights` contains `trackingEnabled`, nullable UTC `lastDiscoveredAt`, `discoveryCount` as a decimal string to preserve 64-bit precision in JSON clients, and nullable `activityStatus`. For example:

```json
{"discoveryInsights":{"trackingEnabled":true,"lastDiscoveredAt":"2026-12-04T18:20:00Z","discoveryCount":"1284","activityStatus":"RECENT"}}
```

Administrative responses aggregate counters and the latest timestamp across the caller's visible environments. Environment-scoped responses show that environment's activity. The service list accepts `discoveryActivity` and the discovery sort values `discovered-desc`, `discovered-asc`, `discovery-count-desc`, and `discovery-count-asc`. These combine with environment, health, search, and tag filters before pagination. Timestamp sorts put unrecorded services last. Counter sorts include zero. Name and service ID break ties. The list returns `totalSize` for the filtered scope. Disabling tracking exposes `trackingEnabled: false` and retains historical values. A disabled service with no recorded history has null `activityStatus`.

Each Alauda process enqueues activity without waiting for storage. A background collector groups accepted requests by service and environment, then writes batches of up to 128 keys. SQLite and PostgreSQL update counts atomically and keep the greatest timestamp. A replica's batch sequence is committed in the same transaction as its increments, so retrying an ambiguous commit does not repeat that batch. The collector retries failed batches with exponential backoff up to 30 seconds and a one-hour window for the pending batch. It buffers up to 16,384 requests and 8,192 distinct pending keys per process, in addition to the in-flight batch. When a buffer fills or a batch exceeds its retry window, records may be dropped and the process logs diagnostics. Writer receipts are pruned after seven days of inactivity.

Insights are eventually consistent. The normal flush interval is 15 seconds. Graceful shutdown attempts a final flush with a four-second persistence deadline. A crash, terminated process, or prolonged storage outage can lose activity that has yet to persist. See [configuration](CONFIGURATION.md#discovery-insights) for switches and thresholds. Discovery availability remains independent of insight persistence.

The console shows persisted activity in the Service Explorer and Overview. It refreshes visible services and the selected service on the existing 30-second health-refresh cadence while Services is open. Discovery filters and sorts request one server-side page at a time. Text matching in these server-side modes follows the database's case-folding rules. SQLite's built-in case folding is ASCII.

## Consumer Insights

Clients can set the optional `X-Alauda-Consumer: order-service` and `X-Alauda-Consumer-Namespace: production` headers on either discovery GET. Use a stable application name shared by all replicas. Names and namespaces are case-sensitive keys of at most 128 ASCII letters, digits, hyphens, underscores, or periods. Surrounding whitespace is trimmed. A missing name, duplicate headers, invalid characters, or a malformed namespace make a successful discovery unidentified. The target environment is never used as the consumer's namespace.

Identity is always `SELF_REPORTED`. Alauda derives `REGISTERED` from an exact, currently visible registry match. A namespaced identity uses an environment key and an active deployment of the matching service there. A name with no namespace matches an active deployment in the observation environment and remains a separate identity from every explicitly namespaced one. A valid identity without such a match is `EXTERNAL`. External identities do not create registry entries. The headers never affect permissions or which endpoint discovery returns.

Each persisted discovery belongs to exactly one accounting category:

| Category | Meaning |
| --- | --- |
| Identified | A valid identity with a stored relationship to the target |
| Unidentified | Missing or invalid identity while consumer tracking is enabled |
| Unattributed | A valid identity for which a relationship could not be recorded within an attribution limit |
| Historical unclassified | Activity recorded before consumer tracking was introduced or while it was disabled |

The categories sum to the total in the caller's scope. Identification coverage divides identified discoveries by identified, unidentified, and unattributed discoveries combined. Historical unclassified discoveries are excluded. No percentage is shown when the denominator is zero.

Consumer Insights uses the existing discovery collector, flush interval, retry policy, and shutdown deadline. The collector persists total activity, categorized counts, the earliest and latest observation in UTC, and relationship increments in the same transaction as the batch receipt. Storage serializes relationship admission across replicas. The per-service limit counts relationships across the target's environments. Identical identities observed in multiple environments consume separate slots. Existing stored relationships keep updating at the database limit. If the bounded pending identity buffer fills during a storage outage or load spike, discoveries beyond that pending capacity can be recorded as unattributed even when a relationship already exists in storage. If the discovery queue itself fills, the whole observation may be dropped. Abrupt shutdown can lose unflushed observations. A deleted target's pending observations cannot create relationships on a replacement service of the same name.

Service Overview shows incoming consumers and the services the selected service was observed discovering. A recorded relationship is evidence of successful resolution through Alauda. It does not establish verified identity, runtime dependencies, or a subsequent exchange of application traffic. Direct calls, native Kubernetes DNS, and client cache hits that bypass Alauda do not add activity. See [configuration](CONFIGURATION.md#discovery-insights) and the [read API](PUBLIC_API.md#consumer-insights).
