# Alauda Public API

Services own instances. An instance can belong to several environments and keeps one set of endpoints. Each registered Health Check targets the instance or one of its endpoints and runs in one environment. Deployment records are internal implementation details. Service catalog records include canonical `healthStatus`. Instance records include canonical `healthState` and `healthy=true` only for Healthy. See [HEALTH_STATE.md](HEALTH_STATE.md).

## Authentication

Machine registration and deregistration require both `registry.write` and a deployment-owned `auth.registryWriters` assignment for the authenticated application key, service and environment IDs. Human administrators manage assignments outside the API. Read-only discovery clients do not need a writer assignment. See [authorization and deployment examples](SECURITY_ARCHITECTURE.md).

Send an API token or application key as `Authorization: Bearer <token>`. Discovery clients should receive only `discovery.read`, optionally restricted to permitted environments. Capabilities include `registry.read`, `registry.write`, `health.read`, `health.write`, `health.execute`, `incident.read`, `incident.resolve`, `events.read`, and `admin`.

OpenAPI and Swagger require authentication and any read capability; discovery-only keys can read the contract without administrative privileges.

Legacy `read` maps to public read capabilities; legacy `write` maps to registry/health mutations and operational execution. `admin` permits all capabilities, but never overrides Environment restrictions. Audit data and notification-channel administration require admin. Notification testing is POST-only.

Environment restrictions apply at the backend boundary, including legacy REST and Connect RPCs. Catalog restrictions are applied before pagination. Scoped credentials must supply an explicit authorized Environment or scoped resource filter for legacy operations that cannot enumerate safely; global mutations and notification administration are unavailable to Environment-scoped credentials. Public discovery always requires an Environment key. Existing legacy contracts remain, but authorization bypasses are not compatibility guarantees.

## Registration

Registration accepts `environments`, a list of distinct environment keys that
replaces the instance's memberships. The optional `environment` key selects
the lookup scope and must appear in the list when both fields are present.
With only `environments`, its first key selects the lookup scope. With only
`environment`, an existing instance keeps its memberships and a new instance
receives that one membership. The registered instance and its endpoints retain
their IDs. Instance names are unique within a service and environment.

```json
{
  "environment": "development",
  "environments": ["development", "staging"],
  "instance": {"name": "shared-postgres", "address": "postgres.internal"},
  "endpoints": [{"name": "database", "kind": "POSTGRES", "port": 5432}]
}
```

List and detail responses expose caller-visible `environmentIds` for the
registry instance. Discovery selects candidates in the requested environment.
An environment-addressed deregistration can retire a single-membership
instance. Manage shared instances from the instance editor or the
`UpdateInstance` RPC. Updating shared infrastructure requires authority for
every affected environment. Runtime writer credentials are limited to their
assigned service and environment.

The environment in a named Health Check URL is its execution context. Lists
and executions use checks configured for that context. For Connect clients,
`CreateHealthCheck` accepts `executionEnvironmentId` and requires it when the
instance has multiple memberships. `UpdateHealthCheck` can change the context
explicitly. Core clears the previous credential binding on a target change.

## Endpoint semantics

Service is the logical resource. Instance is a running/network location with a host-only `address`. Endpoint is a consumable interface of that Instance. EndpointKind is the semantic type of that interface, using `HTTP`, `HTTPS`, `GRPC`, `POSTGRES`, `REDIS`, `TCP`, `UDP`, or `CUSTOM`. `port` is always separate. `path` is kind-dependent and supported only for HTTP/HTTPS. Alauda discovers these network facts; consumers build technology-specific connection strings.

PostgreSQL example: address `db.internal`, port `5432`, kind `POSTGRES`, resolved value `db.internal:5432`.

gRPC example: address `lynx-authentication.lynx`, port `81`, kind `GRPC`, resolved value `lynx-authentication.lynx:81`.

HTTP example: address `api.internal`, port `8080`, kind `HTTP`, path `/api`, resolved value `http://api.internal:8080/api`.

`POST /api/v1/services/{serviceKey}/instances` requires an existing Service and Environment. Registration resolves both by key and returns `404` with `service_not_found` or `environment_not_found` when either is missing.

```json
{
  "environment": "stg",
  "instance": {"name": "authentication-01", "address": "lynx-authentication.lynx"},
  "endpoints": [{"name": "default", "kind": "HTTP", "port": 81, "path": "/", "primary": true}]
}
```

Registration is an atomic UPSERT keyed by Service + Environment + Instance name. Matching endpoints are updated, new endpoints are created, and omitted endpoints are preserved. Omitted mutable fields preserve stored values, including Enabled, description, tags and metadata; explicit empty strings/maps clear those fields where valid. Null is not a clear operation. New resources require address/kind/port; Enabled defaults true. `protocol` is not a public field. Set `replaceEndpoints: true` to retire omitted endpoints. Responses contain the full active endpoint set.

Concurrent UPSERTs are serialized transactionally; later successful updates win for the fields they supply. SQLite busy/locked snapshots retry the complete transaction with a bounded backoff; exhaustion returns temporarily_unavailable, never a raw constraint or duplicate resource. A response/transport failure after commit can be retried safely with the same identity.

For a new Instance, one endpoint with Primary omitted defaults Primary=true. Incremental singleton updates never infer promotion. Explicit true atomically demotes the previous Primary; explicit false is respected. Zero Primary endpoints are permitted and discovery uses deterministic endpoint-name fallback. `mode` may be omitted or `upsert`; other modes are rejected. Service/Environment must already exist; disabled Environments cannot register or discover.

An administrator can supply `instance.primary` in registration to assign or
clear that instance as primary in the registration environment. Omitting it
preserves the assignment. A shared instance can be primary independently in
each of its environments. Management and discovery results expose `primary`
for the environment requested. An assigned primary stays reserved through
disablement and deregistration until replaced, cleared, or detached from that
environment.

Deregistration soft-deletes only the Instance, preserving endpoints, checks and history. Repeated deletion returns 204. Re-registration restores the same identity and retained resources without re-enabling explicitly disabled resources; explicit replacement retires omitted endpoints. Checks bound to inactive endpoints are never executed through the Instance's fallback port. History is intentionally retained. Internal association restoration is automatic and does not appear in the public contract.

## Discovery

Endpoint kinds are `HTTP`, `HTTPS`, `GRPC`, `POSTGRES`, `REDIS`, `TCP`, `UDP`, and `CUSTOM`. Kind describes endpoint semantics and presentation behavior; it is not automatically a URI scheme. Only HTTP/HTTPS support an optional path, without query, fragment, authority or control characters. gRPC/PostgreSQL/Redis/TCP/UDP/Custom require an empty or omitted path; incompatible supplied paths return `validation_failed` with a field error. Kind changes clear incompatible retained paths when Path is omitted. Health Check path overrides are separate configuration, not generic gRPC service/method paths.

Discovery and endpoint-management responses are structured: endpoint `address` is the bare host/IP, `port` remains numeric, `kind` is explicit, and `path` is present only for HTTP/HTTPS. HTTP/HTTPS value formatting is `http://host:port/path` or `https://host:port/path`; non-URI kinds format as `host:port` for CLI value output. No `tcp://`, `udp://`, `grpc://`, database DSN, Redis URI, Kafka URI, credentials, database name, TLS material or secret data is generated by Alauda.

Example PostgreSQL resolve response:

```json
{
  "service": "postgres",
  "environment": "development",
  "instance": {"name": "postgres-01", "address": "192.168.0.109"},
  "endpoint": {"name": "default", "kind": "POSTGRES", "port": 5432, "primary": true, "enabled": true},
  "resolvedValue": "192.168.0.109:5432"
}
```

Connection strings are client responsibility. For PostgreSQL, Redis, Kafka and similar systems, applications combine Alauda's address/port/kind with their own database name, credentials, TLS policy and Secret Manager configuration. For gRPC, Alauda returns address + port + `GRPC`; the consuming client decides cleartext/TLS transport from its own policy.

`GET /api/v1/discovery/{serviceKey}?environment=stg` returns all enabled instances and endpoints. Known unhealthy and disabled health states are excluded by default; unknown health is usable until a check reports otherwise. Add `health=all` to inspect all enabled candidates.

`GET /api/v1/discovery/{serviceKey}/resolve?environment=stg` returns one structured
endpoint. Use `instance=api-02` for exact instance selection and `endpoint=grpc`
when an explicit interface is needed. Without an explicit instance, Core
prefers the assigned primary, then an eligible instance named `default` when
there is no assignment. Missing explicit instances return `instance_not_found`.
If an assigned primary is unavailable, Core returns
`primary_instance_unavailable`. Lists remain available for selecting other
eligible replicas. [Selection and health policies](SERVICE_DISCOVERY.md)

`DELETE /api/v1/services/{serviceKey}/instances/{instanceName}?environment=stg` deregisters by human-readable identity.

## Bootstrap and management

Explicit bootstrap uses `POST /api/v1/services` with `name`, optional `displayName`, `description`, `tags`, `metadata`; and `POST /api/v1/environments` with `key`, optional `name`, `description`, `tags`. Both return 201 and require `registry.write` on an unrestricted credential. Registration never creates either implicitly.

Management is independent of discovery eligibility:

- `GET /api/v1/services?environment=stg`
- `GET /api/v1/services/{serviceKey}?environment=stg`
- `GET /api/v1/services/{serviceKey}/instances?environment=stg`
- `GET /api/v1/services/{serviceKey}/instances/{instanceName}?environment=stg`
- `GET /api/v1/services/{serviceKey}/instances/{instanceName}/endpoints?environment=stg`
- `GET /api/v1/environments`
- `GET /api/v1/environments/{environmentKey}`
- `GET /api/v1/environments/{environmentKey}/services`
- `GET /api/v1/environments/{environmentKey}/services/{serviceName}`

Management includes disabled active resources, excludes soft-deleted resources, and requires `registry.read`. Missing named Instances return `instance_not_found`, never an unfiltered list. List pagination uses `pageSize` (1..200, default 50), `pageToken`, and top-level `nextPageToken`. Tokens are offsets returned by the server; pagination is not a snapshot during concurrent changes. Environment-scoped catalog predicates run before pagination. Canonical Environment responses retain the old nested `pagination` field temporarily as an additive compatibility bridge.

Health Check routes use the same resource keys:

- `GET|POST /api/v1/services/{serviceKey}/instances/{instanceName}/health-checks?environment=stg`
- `POST /api/v1/services/{serviceKey}/instances/{instanceName}/health-checks/{checkName}/run?environment=stg`
- `GET /api/v1/services/{serviceKey}/health-results?environment=stg`

Create accepts `name`, `endpoint`, the provider `type`, `enabled`, description, metadata, and the threshold and interval fields documented in OpenAPI. Defaults are an enabled check every 30 seconds with a five-second timeout, a failure threshold of 3, and a recovery threshold of 2. The Endpoint is resolved internally. Read, write, and execute operations require `health.read`, `health.write`, and `health.execute`, respectively. Results accept `instance`, `endpoint`, `check`, `from`, `to`, and public pagination. Timestamps use UTC RFC3339. History remains visible after deregistration. Disabled targets and environments cannot execute checks. Scheduled monitoring respects deployment monitoring settings.

Public `http` checks inherit HTTP or HTTPS transport from the registered Endpoint. Use `grpc` for gRPC Health Checking or `tcp` for connectivity. See the [provider catalogue](HEALTH_MONITORING.md#provider-catalogue) for verification levels.

| Method and route | Required capability | Result |
| --- | --- | --- |
| `GET /api/v1/health/providers` | `health.read` | Provider definitions and editable template defaults |
| `POST /api/v1/health/test/run` | `health.execute` | Sanitized temporary result without persistence |
| `POST /api/v1/services/{serviceKey}/health-policies` | `health.write` | Upsert a named service or environment policy |
| `POST /api/v1/health/reporter-bindings` | Unrestricted administrator | Bind an application key to a registered instance |
| `POST /api/v1/health/reports` | Bound application key with `health.report` | `202` with accepted and ignored counts |
| `GET /api/v1/services/{serviceKey}/health-observations` | `health.read` | Latest reported observations, optionally filtered by environment |

Report payloads use registered reporter and target keys, observation time, and up to 32 checks with a fixed status and reason. See [Reported Health setup](HEALTH_MONITORING.md#reported-health-setup).

## Errors and compatibility

Public REST failures use `application/problem+json` with type/title/status/code/detail and optional field-level `errors`. Stable codes include `validation_failed`, `service_not_found`, `environment_not_found`, `instance_not_found`, `endpoint_not_found`, `no_healthy_instance`, `environment_disabled`, `authentication_required`, `permission_denied`, `resource_conflict`, `rate_limited`, `temporarily_unavailable`, and `server_error`. Internal exception/SQL text is not a public response. Unsupported JSON fields and trailing documents are rejected. Keys use 1..128 ASCII letters/digits/dot/underscore/hyphen and are case-sensitive. Environment display names are not aliases. Paths are decoded once by the HTTP server; slash/percent are not supported key characters. Request body limit is1MiB; audit logging does not truncate handler input.

The obsolete `/api/v1/catalog/*`, `/api/v1/discovery/services/*` and RegistryService discovery RPCs have been removed, including their unused implementations and generated discovery contract. They return 404; no compatibility promise remains. Connect RPCs still used for UI editing, topology and operations are internal contracts, not the public integration API. The UI uses public key-addressed registration and public paginated catalog reads. New integrations should use this document and `/openapi.json`.
### Administrative discovery insights

Service list and detail responses, including environment-scoped reads, expose `discoveryInsights` with `trackingEnabled`, a nullable UTC `lastDiscoveredAt`, a decimal-string `discoveryCount`, and nullable `activityStatus`. The discovery response schemas are unchanged.

Service lists accept `discoveryActivity` (`RECENT`, `IDLE`, `INACTIVE`, or `NEVER_DISCOVERED`), `sort` (`discovered-desc`, `discovered-asc`, `discovery-count-desc`, or `discovery-count-asc`, plus the catalog's name, health, and instance orders), and optional `health`, `search`, `tag`, and `ids` filters. Pass up to 200 comma-separated service IDs in `ids`. `totalSize` describes the filtered scope. Read the exact parameters and schemas from `/openapi.json` and the activity guarantees in [Service Discovery](SERVICE_DISCOVERY.md#service-discovery-insights).

## Service Topology

`GET /api/v1/services/{serviceKey}/topology` returns the bounded graph of observations visible to a credential with `registry.read`. See [Service Topology](SERVICE_TOPOLOGY.md#administrative-api) for query parameters and response semantics.

## Service Categories

Category fields and filters in administrative service responses are documented in [Service Categories](SERVICE_CATEGORIES.md#administrative-api). Consumer discovery payloads are unchanged.

## Consumer Insights

Discovery clients may send `X-Alauda-Consumer` and optionally `X-Alauda-Consumer-Namespace` on list or resolve requests. Discovery payloads, authorization, and resolution remain compatible with clients that omit both. A browser installation with a cross-origin allowlist on its proxy can allow these two additional header names on existing permitted origins.

Service detail responses add `discoveryInsights.consumerInsights` with `trackingEnabled`, numeric `knownConsumerCount`, and four decimal-string counters: `identifiedDiscoveryCount`, `unidentifiedDiscoveryCount`, `unattributedDiscoveryCount`, and `historicalUnclassifiedDiscoveryCount`. A known consumer is a distinct identity in the requested scope. Counters describe discovery events.

| GET route | Records |
| --- | --- |
| `/api/v1/services/{serviceKey}/consumers` | Incoming relationships with `consumerName`, `consumerNamespace`, `consumerType` and an optional authorized `registeredServiceId` |
| `/api/v1/services/{serviceKey}/dependencies` | Outgoing observations with `serviceId`, `serviceName` and `displayName` |

Both routes require `registry.read` and apply existing environment visibility before filtering and paging. Both accept optional `environment`, `page` (1–100000), `pageSize` (1–100, default 10), `sort` (`recent`, default, `count`, or `name`), and literal substring `search` (incoming name/namespace or outgoing service name). Incoming queries also accept `consumerType` (`REGISTERED` or `EXTERNAL`). Responses contain `items`, `pagination` (`page`, `pageSize`, `total`) and the selected service's `discoveryInsights`. Each row includes `identityTrust: SELF_REPORTED`, UTC timestamps `firstDiscoveredAt` and `lastDiscoveredAt`, and a decimal-string `discoveryCount`. Pagination reflects current data and can change as a collector flushes. [Accounting and identity rules](SERVICE_DISCOVERY.md#consumer-insights).
