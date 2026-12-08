# Core boundaries and authorization

The deployed Core is a Go modular monolith. The React management UI and the separate .NET consumer SDK call the same registry. REST and Connect share storage and the health executor. Package boundaries help review code. Core's HTTP handlers, scheduler, database client and development credential resolver share one process identity and address space.

| Plane | Code and durable state | Authority |
| --- | --- | --- |
| Management | `web/src`, `internal/api`, `registryctl` | UI and CLI submit requests. Middleware authenticates each protected operation. Handlers resolve resource IDs. |
| Control | `internal/discovery`, registry repositories, health and retention workers | Registration changes discovery metadata. Scheduling selects existing checks. Registration grants no outbound permission. |
| Security | `internal/auth`, `internal/address`, `internal/health/network_policy.go`, deployment configuration and credential bindings | Key, session, deployment and scope checks run server-side. A denied operation stops before delivery. |
| Execution | `internal/health`, `internal/secrets`, `internal/alerts` | Core runs fixed protocol operations. Reusable group bindings allow individual reads for fixed authenticated Core operations over verified TLS; legacy references retain their development gate. The optional Linux agent authenticates to a dedicated polling API and invokes the existing one-shot executor for its locally installed TCP/TLS definition. |
| Data | SQLite or PostgreSQL via `internal/storage` | Inventory, provenance, rollups, audit and retention share the database. Production PostgreSQL uses a verified server identity. Local DB administrators remain trusted. |

## Identities and Registry writes

Human sessions and personal API tokens are tied to a live user. Application keys have separate scopes, expiry, disablement and optional environment assignments. Opaque bearer verifiers are checked against the database. JWT signature, issuer and audience validation is inapplicable to these credentials. Login remains public. Cookies are HttpOnly and SameSite. Production and external HTTPS use Secure cookies unless the deployment explicitly authorizes an HTTP-only origin for browser sessions. Source IP attribution uses the socket peer except when configured external ingress supplies a single client IP from a trusted proxy. Frontend preferences and consumer-name headers carry no authority. Human tokens are restricted by the intersection of their issued scopes and the current user role.

Scope selection for a service path uses its operation segment and HTTP method. Environment-scoped Connect calls use the decoded protobuf request as the authorization input. Query overrides and unsupported frames fail closed. Global security and retention surfaces reject environment-restricted principals. Incident recovery requires incident resolution and health execution. Global metrics require `metrics.read` or administrator authority.

An application key with `registry.write` can register or deregister runtime instances through the public REST API only for explicitly assigned service and environment IDs. Machine identities cannot use generic catalog or endpoint mutations or create administrative identities. Human operators retain responsibility for direct inventory management. Separate the administrative identity from the writer. Assign the following deployment metadata to each writer before migrating automation. Restart all replicas together when changing this static list. Revoking the application key cuts off further authenticated calls.

```yaml
auth:
  enabled: true
  registryWriters:
    - applicationKeyId: "<key ID, never its value>"
      serviceId: "<registered service ID>"
      environmentId: "<authorized environment ID>"
```

Public registration serializes changes within the deployment. Material changes to the public registration's discovery address or endpoint set write a correlated audit entry in the transaction. It contains service/environment IDs, endpoint counts and digests, excluding arbitrary endpoint paths and metadata. The digest supports comparison with a trusted snapshot. It cannot reconstruct the old endpoint. Connect `GetEndpoint` returns an ETag. Send it as `If-Match` on `UpdateEndpoint` to detect a stale editor. Old clients can still omit it. Full service ownership for human operators, two-person approval and preconditions for every mutation remain open.

## Outbound operations

| Caller | Permitted use and boundary |
| --- | --- |
| Core health scheduler, test and recovery | `health.Executor` applies protected restrictions, deployment CIDRs and ports, explicit Deny, destination eligibility, explicit Allow, inherited deployment grants and the application fallback in that order. Default deny remains the initial fallback. A confirmed administrator change can allow unmatched Core health destinations inside the mandatory limits. Legacy empty deployment CIDRs block service sockets. Runtime-managed CIDRs establish eligibility only, and optional external ceilings stay mandatory; see [network authorization](NETWORK_AUTHORIZATION.md). Hostnames undergo initial evaluation and every returned address is checked. The dialer receives a literal IP and verifies the actual TCP peer. TLS uses the intended name. |
| Standalone DNS probes | Only the system resolver. Deployment setting `health.allowedDnsNames` permits exact questions. Resolution uses an absolute DNS name. Answers are observations. |
| Health protocol adapters | TCP, configurable TLS for PostgreSQL, Redis and gRPC, fixed HTTP checks and credentialless operations. Core enforces the deployment floor before dialing. Authenticated operations require a current approved binding and full verification, with an explicit development-only exception for precisely granted cleartext PostgreSQL or Redis reference revisions. |
| Infisical | Restricted Universal Auth and individual read, with exact deployment profile, pinned transport, request budgets and bounded responses. Production Core admits the protected group adapter only with native TLS and working credential custody; legacy resolution remains gated. The profile catalogue exposes deployment metadata through scoped administration. Invalid and duplicate declarations admit no adapter, and connection tests verify identity without reading secrets. Development requires three explicit settings described in [External Secret Providers](EXTERNAL_SECRET_PROVIDERS.md). |
| Notifications | HTTPS POST to an exact URL with a deployment-pinned IP, TLS identity validation, no redirects or ambient proxy. Four concurrent connections per pin and at most five attempts per channel delivery. Unbound webhooks and legacy SMTP return an error. |
| Storage, observability and SDK | The deployment provisions DB access separately. Core's telemetry package currently installs a tracer without an OTLP exporter. SDK calls go to its configured registry origin. SDK bearer tokens require HTTPS except local loopback. |

No additional schema change is needed for runtime registration. Existing reference and binding revisions remain in migrations 031–034. Runtime credentials are encrypted with a separate custody key. Core can use them for provider authentication testing over an independently authorized connection. A compromised Core with access to the database and key can decrypt them. Keep credentials out of the process environment and workload identity, and preserve the separate legacy resolution gate. Reusable group execution requires an administrator-created exact consumer binding; a group definition or network Allow is not credential-use authority.

## Evidence and client failure isolation

The backend records check outcome, reachability, protocol and operational state independently. A valid authentication challenge can satisfy a protocol objective. Policy denial, provider failure and TCP success do not establish operational failure or success. Records from consumer applications retain issuer, environment, observed time and expiration. Legacy records keep the evidence available when created. See [health monitoring](HEALTH_MONITORING.md).

The .NET client bounds reads to 4 MiB and shares the configured timeout across token retrieval, all attempts, delays and content reads. Long Retry-After values surface the upstream failure. The Lynx discovery adapter caches a selected endpoint for 30 seconds per service in an adapter instance. Consumers must scope that instance to one environment. Revocations have a cache propagation window. End-to-end identity of a discovered service still depends on the caller's transport and certificate policy.

See the [threat model](THREAT_MODEL.md), [decisions](SECURITY_DECISIONS.md), [operations](SECURITY_OPERATIONS.md) and [verification results](SECURITY_VERIFICATION.md).

## Local execution contract

Core uses `Config.CorePolicy` when constructing the shared `health.Executor`. API tests, manual checks, recovery and the scheduler use the same protocol implementations. The engine preserves the legacy deployment-managed ceiling or uses persistent runtime eligibility with an optional external ceiling. Standalone DNS still requires its separate exact-name grant. Loopback needs a prefix inside the loopback range.

`cmd/alauda-executor` is a one-shot offline host for a locally installed TCP reachability or TLS trust check. Its only inputs are two local regular JSON files, each limited to 16 KiB. The policy binds one executor ID, configuration ID, environment, service, canonical host, port, protocol, objective, CIDR ceiling and time budget of 1?30 seconds. The job contains IDs, two SHA-256 revisions and an absolute deadline. Changing the installed definition or ceiling invalidates an existing request. An unknown field, unsupported operation, expired deadline or mismatched binding stops before dialing. Stdin, HTTP listeners, queues, provider profiles, secret bindings and arbitrary protocol settings are outside this host's contract.

The same socket authorization, DNS pinning, TLS validation and evidence evaluator run in both binaries. The local host uses an exact local rule plus its local CIDR ceiling. Output includes the requested execution ID, configured executor identity, configuration and policy revisions, stages and measured evidence. It writes to stdout and opens no Registry database. For an assigned distributed check, Core rechecks the saved target and the Agent-specific network grant. The authenticated agent polls for a bounded lease and invokes the binary. The offline binary independently enforces its immutable local policy. One invocation admits one check. Multiple invocations require deployment-level quotas.

Agent certificates authenticate through proof of possession on Core's native TLS listener. Core checks the dedicated client trust chain, the authorized agent fingerprint, its environment and current status on machine requests. A certificate session retains the short-lived token and replay counter and requires the active client certificate on every request. The managed client CA is independent of the deployment's HTTPS server identity and secret-provider credentials. See [agent trust and recovery](AGENT_IDENTITY.md).

| Boundary | Verified behavior | Deployment dependency |
| --- | --- | --- |
| Logical | Shared engine, fixed operations and independent denial before dialing | All future protocol adapters must use the guarded transport. |
| Process | A separate executable ran a controlled check, returned local provenance and exited. | Install policy files and the binary under an operator-controlled parent directory. |
| Identity | The executor ID binds a request to installed configuration. | Use a dedicated least-privilege account. File ownership, caller identity and workload attestation require independent controls. |
| Network | Application policy restricts hosts, ports, resolved IPs and connected peers. | Verify OS/container egress policy from the actual executor context. |
| Production isolation | Legacy production resolution stays disabled; explicitly bound reusable groups use the protected native-TLS Core path. Distributed credentialless execution defaults off. | Verify the actual non-root installation, signed artifacts, trusted control ingress and subnet firewall. See [Agent operations](AGENT.md). |

The local revisions are consistency checks. Anyone with OS permission to replace both files and launch the process can select a different locally reachable target. The host does not authenticate a remote issuer or persist replay history. Keep the policy directory read-only to the runtime account and control who may invoke the binary. Use the [operator runbook](SECURITY_OPERATIONS.md) to reproduce the harness.


## Runtime network eligibility

The existing network revision row stores the managed networks, public-hostname
switch and management mode in the same atomic snapshot as rules and default
behavior. The immutable process configuration supplies any independent ceiling;
its fingerprint fences replicas with mismatched effective restrictions. No
separate authorization cache or policy engine exists.

Evaluation applies protected destinations and operator restrictions, applicable
Deny, eligibility, applicable Allow and permitted fallback. An exact hostname
Allow may establish eligibility for public addresses only with its separate
switch enabled. Every DNS answer is validated before the pinned dial. Managed
CIDRs alone never grant a connection. The application administrator now controls
Core eligibility in runtime mode; an external ceiling remains available for
operators requiring an independent limit. Agent-local ceilings, identities,
capabilities and environment grants remain independently enforced.

## Reusable definitions and presentation composition
Migration 044 adds provider-owned secret groups and reference membership. It does not rewrite legacy destination/environment approvals. New references have no consumer scope; bindings authorize stable reference IDs, definition revisions and the exact registered service, environment, endpoint, operation, executor and configuration fingerprint. Only global human administrators can establish or modify reusable bindings. Alias renames do not change identity; location, provider, target or environment changes invalidate consumption authority.
Independent retrieval tests are administrative reads through the existing protected Infisical client. The server discards values and optionally returns only a fixed mask plus at most four safe ASCII suffix characters for sufficiently long values. Audit records contain outcomes, never previews. Core/DB/custody-key compromise remains outside credential confidentiality guarantees.
Status composition extends the existing revisioned settings document. Anonymous output uses a separate allowlisted DTO, explicit environment approval, public component visibility and current per-check publication approval. No public fallback exists. Internal All monitored services applies repository environment access before aggregation. Draft previews require a global human administrator and use the same sanitized public projection.

### Registry-only HTTP compatibility

The dedicated server.httpPort listener uses the existing registry handlers after
private source/operation admission and normal bearer authorization. Its persistent
http_api_transport application setting is read for every request; it is independent
of outbound eligibility and primary TLS/Agent transport. No browser cookies or
privileged routes are admitted. Trusted proxy networks reuse ingress parsing and
remain deployment-owned for this listener. See [HTTP compatibility](HTTP_API_COMPATIBILITY.md).

## Enforcement inventory and ownership

This inventory identifies active responsibilities, rather than treating every
network operation as an application health destination.

| Domain / entry points | Authority and configuration | Shared implementation / independent limit |
| --- | --- | --- |
| Human sessions, PATs, application keys; REST and Connect middleware | Live identity records, current role intersected with issued scopes, environment/service writer assignments | `auth.Service`, `HasScope`, resource-aware handlers and repositories; API authentication does not authorize egress |
| Inbound registry HTTP | Revisioned `http_api_transport`, operator proxy declarations and listener configuration | `httpaccess` admission plus normal bearer/resource authorization; no outbound rule can admit an inbound request |
| Inbound TLS and certificate activation | Deployment transport floor, managed TLS custody or operator certificates, trusted ingress | `servertls`; self-probes target the configured local listener, outside destination policy |
| Network policy management | `network_policy_revision` and `network_policy_rules` in one SQL snapshot | Storage normalization, transactional CAS revision and audit; `Config.CorePolicy` supplies independent deployment restrictions |
| Core scheduler, manual checks, recovery | Registered check and endpoint, actual Core execution source | `ClaimHealthCheck` excludes Agent assignments atomically for manual Core execution; `HealthConnectionScope` -> `Executor.evaluateConnection`; `evaluateAddresses` applies the same decision to the entire DNS evidence set |
| Secret-provider verification, renewal and retrieval | Exact provider origin/environment; same network snapshot; independent profile, custody and binding authority | Same evaluator and all-address gate, pinned TLS transport, no redirects/proxy; credential permission remains a separate check |
| Agent Core preflight and lease/report admission | Current registered target, authenticated agent, assigned environments, central revision and installed fingerprints | Same scope derivation/evaluator; transactional `validateAgentGrant` fences concurrent changes, identity and capability checks remain mandatory |
| Agent and standalone local execution | Operator-installed exact definition, executor ID, local CIDRs, budget and SHA-256 revisions | `NewLocalExecution` builds an exact rule for the same `Executor`; local job cannot supply target, service, environment or protocol |
| DNS-only probes | Exact deployment `health.allowedDnsNames` and applicable Deny | Same initial policy evaluator; system resolver only, answers are observations and confer no socket permission |
| Notifications | Operator-approved exact HTTPS URL/IP pin | `address.WebhookTarget` and `DialPinned`; independent recipient/data-delivery boundary, not an implicit health/service grant; unbound webhooks/SMTP remain disabled |
| PostgreSQL storage | Operator DSN and minimum TLS policy | Driver transport validation; bootstrap infrastructure is not authorized by application egress rules |
| Agent control client, management CLI and separate SDK | Explicit registry origin, credential and TLS identity | Control-plane clients call server authorization; they cannot construct workload permissions |
| CLI diagnostics and Web evaluator | Global human administrator, same administration endpoints | No local authorization engine; saved-check context is derived server-side; older response messages are displayed without reinterpreting their decision |

### Consolidation and invariants

`ConnectionScope` remains the network authorization context. Application protocol
is derived once by `HealthConnectionScope`; transport requirements remain in the
existing execution/transport model and are independently enforced. Redis and
PostgreSQL with TLS retain their application protocols. Legacy transport-only
adapters map to TCP; TCP is not equivalent to other application protocols.

Rule attribute predicates now feed both enforcement and near-match diagnostics.
Saved-check diagnostics and runtime also share `transportDenial` for known deployment TLS floors and exact cleartext exceptions. The repeated Core, provider and authenticated-operation all-address loops now
call `evaluateAddresses`, against one atomic snapshot per admission. DNS lookup,
capacity admission, credential guards and TLS are deliberately outside that pure
function. Invalid/empty evidence is denied. Every new operation re-reads the
snapshot, including after a bounded queue; provider traffic also rechecks after
TLS. There is no decision cache, synchronization service or new policy entity.
Expiration uses the time of admission and revocation governs subsequent checks;
already admitted bounded operations can finish.

The static endpoint may accept a saved check selector instead of an explicit
simulation context. It rejects combined overrides and derives assignment/source,
port overrides, protocol and scopes from server-owned configuration. It never
resolves DNS or retrieves credentials. Its phase and recommended resolution are
server-produced; connectivity remains untested. Runtime evidence retains the
same reason, origin and revision in `DiagnosticPolicy`; provider diagnostics adapt
that decision into their existing credential-domain response without granting
credential access.

The local Agent policy is not a replica of the mutable central database. Central
admission and the immutable installed ceiling intersect. Offline local execution
requires matching installed revisions and has no permissive synchronization
fallback; disconnection prevents new Core-issued leases. A lease already admitted
can finish within its deadline. The host's OS identity, read-only installation and
external firewall remain operator responsibilities. Applying global managed
policies to standalone jobs without a trusted distribution contract would expand
this architecture and is intentionally not inferred.

DNS questions are now explainable through the same offline endpoint using protocol
`dns` and port zero. This does not add DNS Allow-rule semantics: only the existing
exact deployment name grant can authorize the question, and existing Deny rules
still apply. Answers remain observations, never destination/socket authority.

The external Redis investigation and its measured revision chronology are retained
in [network authorization](NETWORK_AUTHORIZATION.md#verified-external-redis-incident-evidence-2026-12-08).
Public health CLI output now projects the same stable policy reason/phase through
the existing visibility filter; administrative rule metadata is omitted from
registry-facing DTOs. The Security evaluator retains the full authorized view.
