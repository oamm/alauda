# Core boundaries and authorization

The deployed Core is a Go modular monolith. The React management UI and the separate .NET consumer SDK call the same registry. REST and Connect share storage and the health executor. Package boundaries help review code. Core's HTTP handlers, scheduler, database client and development credential resolver share one process identity and address space.

| Plane | Code and durable state | Authority |
| --- | --- | --- |
| Management | `web/src`, `internal/api`, `registryctl` | UI and CLI submit requests. Middleware authenticates each protected operation. Handlers resolve resource IDs. |
| Control | `internal/discovery`, registry repositories, health and retention workers | Registration changes discovery metadata. Scheduling selects existing checks. Registration grants no outbound permission. |
| Security | `internal/auth`, `internal/address`, `internal/health/network_policy.go`, deployment configuration and credential bindings | Key, session, deployment and scope checks run server-side. A denied operation stops before delivery. |
| Execution | `internal/health`, `internal/secrets`, `internal/alerts` | Core runs fixed protocol operations. Reusable group bindings allow individual reads for fixed authenticated Core operations over verified TLS; legacy references retain their development gate. The optional Linux agent authenticates to a dedicated polling API and invokes the existing one-shot executor for its locally installed TCP, TLS or HTTP(S) definition. |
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
| Core health scheduler, test and recovery | `health.Executor` checks protected destinations, declared operator limits, applicable explicit Deny and Allow rules, then denies unmatched service sockets. Every hostname answer must pass before pinned dialing. The actual peer and configured TLS identity are verified. See [legacy compatibility](NETWORK_AUTHORIZATION.md). |
| Standalone DNS probes | Only the system resolver. Deployment setting `health.allowedDnsNames` permits exact questions. Resolution uses an absolute DNS name. Answers are observations. |
| Health protocol adapters | Core reuses revisioned Network admission and peer pinning for fixed operations. Credentialed PostgreSQL, Redis, HTTP, and HTTPS checks share the authenticated executor. The selected transport must meet the deployment TLS floor. Direct envelopes and current Secret Provider approvals remain bound to their exact configured use. |
| Infisical | Restricted Universal Auth and individual read, with exact deployment profile, pinned transport, request budgets and bounded responses. Production Core admits the protected group adapter only with native TLS and working credential custody; legacy resolution remains gated. The profile catalogue exposes deployment metadata through scoped administration. Invalid and duplicate declarations admit no adapter, and connection tests verify identity without reading secrets. Development requires three explicit settings described in [External Secret Providers](EXTERNAL_SECRET_PROVIDERS.md). |
| Notifications | HTTPS POST to an exact URL with a deployment-pinned IP, TLS identity validation, no redirects or ambient proxy. Four concurrent connections per pin and at most five attempts per channel delivery. Unbound webhooks and legacy SMTP return an error. |
| Storage, observability and SDK | The deployment provisions DB access separately. Core's telemetry package currently installs a tracer without an OTLP exporter. SDK calls go to its configured registry origin. SDK bearer tokens require HTTPS except local loopback. |

No additional schema change is needed for runtime registration. Existing reference and binding revisions remain in migrations 031–034. Runtime credentials are encrypted with a separate custody key. Core can use them for provider authentication testing over an independently authorized connection. A compromised Core with access to the database and key can decrypt them. Keep credentials out of the process environment and workload identity, and preserve the separate legacy resolution gate. Reusable group execution requires an administrator-created exact consumer binding; a group definition or network Allow is not credential-use authority.

## Evidence and client failure isolation

Instance membership is recorded in `instance_environments` and drives registry
visibility, discovery, and catalog counts. The owning deployment retains the
instance's service identity and registration continuity. Every registered
Health Check persists an independent execution environment. The shared
`health_check_scope` view verifies the current membership and resolves that
environment's deployment controls. Network, provider, credential, and Agent
admission use the check's resolved context. Shared address and endpoint writes
require authority over the full membership. Scoped registry reads project
visible environment IDs. Historical evidence carries its observed environment.

The primary instance is an assignment on a membership to its existing
service/environment deployment. Administrators change the assignment under the
same transaction lock as membership edits. A unique database index protects
the deployment slot, including when the assigned instance is disabled.

The backend records check outcome, reachability, protocol and operational state independently. A valid authentication challenge can satisfy a protocol objective. Policy denial, provider failure and TCP success do not establish operational failure or success. Records from consumer applications retain issuer, environment, observed time and expiration. Legacy records keep the evidence available when created. See [health monitoring](HEALTH_MONITORING.md).

The .NET client bounds reads to 4 MiB and shares the configured timeout across token retrieval, all attempts, delays and content reads. Long Retry-After values surface the upstream failure. The client reads Core's selection on each lookup. The Lynx discovery adapter caches successful lookups for 30 seconds by service and optional instance name, within an adapter's fixed SDK environment, endpoint filter, and health policy. Assignment changes and revocations have that cache propagation window. End-to-end identity of a discovered service still depends on the caller's transport and certificate policy.

See the [threat model](THREAT_MODEL.md), [decisions](SECURITY_DECISIONS.md), [operations](SECURITY_OPERATIONS.md) and [verification results](SECURITY_VERIFICATION.md).

## Local execution contract

Core uses `Config.CorePolicy` when constructing the shared `health.Executor`. API tests, manual checks, recovery and the scheduler use the same protocol implementations. The engine uses persisted rules with optional operator restrictions and maintains prior semantics for legacy installations. Standalone DNS still requires its separate exact-name grant. Loopback needs a prefix inside the loopback range.

`cmd/alauda-executor` is a one-shot offline host for one of up to eight locally installed exact DNS, TCP reachability, TLS trust or credentialless HTTP(S) definitions. Its only inputs are two local regular JSON files, each limited to 16 KiB. The policy binds one executor ID and a bounded definition catalog. Each definition specifies a configuration ID, environment, service, canonical host, port, protocol and objective. The policy sets a CIDR ceiling and time budget of 1?30 seconds. The job contains IDs, two SHA-256 revisions and an absolute deadline. The executor selects the definition from its own file. Changing the installed definition or ceiling invalidates an existing request. Manual Agent requests use the existing bounded lease after an explicit acknowledgment of the current saved monitor revision. Core and Agent validate the current scoped authorization. Request evidence stays in the execution queue and does not create availability or incident records. Monitor assignments and due times are persisted independently of the single leased slot. An operator-approved DNS expansion and address pin are bound to the definition. Core checks explicit Deny for both names and the address before authorizing the lease. An unknown field, unsupported operation, expired deadline or mismatched binding stops before dialing. Stdin, HTTP listeners, queues, provider profiles, secret bindings and arbitrary protocol settings are outside this host's contract.

The same socket authorization, DNS pinning, TLS validation and evidence evaluator run in both binaries. The local host uses an exact local rule plus its local CIDR ceiling. For a distributed hostname, the local ceiling is further intersected with one installed IP pin. Core rechecks the saved target and the Agent-specific grant for the hostname and pin without resolving DNS, then binds the pin in the lease's configuration revision. The offline binary independently resolves and checks every answer against the pin before dialing. Output includes the requested execution ID, configured executor identity, revisions, stages and measured evidence. It writes to stdout and opens no Registry database. One invocation admits one check. Multiple invocations require deployment-level quotas.

Agent certificates authenticate through proof of possession on Core's native TLS listener. Core checks the dedicated client trust chain, the authorized agent fingerprint, its environment and current status on machine requests. A certificate session retains the short-lived token and replay counter and requires the active client certificate on every request. The managed client CA is independent of the deployment's HTTPS server identity and secret-provider credentials. See [agent trust and recovery](AGENT_IDENTITY.md).

The Agent initiates authenticated schedule and result requests on that same control channel. Core issues finite, identity-scoped schedule grants and persists their policy and monitor revisions. Grant issuance rechecks assignments and central policy under transaction locks. The Agent verifies snapshot scope, freshness and digest and uses its private SQLite database to atomically reconcile schedules and reserve result storage. The independent one-shot executor rechecks the installed destination ceiling, executable operation and deadline before network access. The Core database retains receipt context for bounded retransmission and fences ownership changes until the outstanding grant expires. Core remains the history authority. See [Agent synchronization](AGENT.md#synchronization-and-disconnected-execution).

| Boundary | Verified behavior | Deployment dependency |
| --- | --- | --- |
| Logical | Shared engine, fixed operations and independent denial before dialing | All future protocol adapters must use the guarded transport. |
| Process | A separate executable ran a controlled check, returned local provenance and exited. | Install policy files and the binary under an operator-controlled parent directory. |
| Identity | The executor ID binds a request to installed configuration. | Use a dedicated least-privilege account. File ownership, caller identity and workload attestation require independent controls. |
| Network | Application policy restricts hosts, ports, resolved IPs and connected peers. | Verify OS/container egress policy from the actual executor context. |
| Production isolation | Legacy production resolution stays disabled; explicitly bound reusable groups use the protected native-TLS Core path. Distributed credentialless execution defaults off. | Verify the actual non-root installation, signed artifacts, trusted control ingress and subnet firewall. See [Agent operations](AGENT.md). |

The local revisions are consistency checks. Anyone with OS permission to replace both files and launch the process can select a different locally reachable target. The host does not authenticate a remote issuer or persist replay history. Keep the policy directory read-only to the runtime account and control who may invoke the binary. Use the [operator runbook](SECURITY_OPERATIONS.md) to reproduce the harness.


For deployments opted into central Agent policy, the same application rules are
sent in the bounded authenticated schedule grant. The Agent stores the scoped
rules with the monitor roster and acknowledges the revision after the SQLite
commit. Its one-shot execution process evaluates those rules with the same
socket and protocol code as Core. Operator domain, port, protocol and network
ceilings are read locally and intersected with the application authorization.
Agents using exact installed definitions retain their existing execution
contract and pins.

## Runtime network policy

The existing network revision row and rules form one atomic snapshot. Fresh installations authorize service sockets with persisted rules. Managed CIDRs, public-hostname eligibility and the permissive fallback exist only in explicitly retained legacy modes. The operator-approved migration validates effective scopes under the revision lock. OS, operator and executor limits remain independent of application roles.

## Reusable definitions and presentation composition
Migration 049 makes secret definitions independent of groups. It preserves historical
destination approvals and stores group membership by stable secret ID. Local values
use the existing custody key with authenticated encryption bound to the secret ID
and environment. External values still pass through the protected provider adapter.
The shared credential runtime admits only exact Core bindings. Local administrative
tests verify custody and authorization and return an outcome without value disclosure.
Secrets and group metadata contain no resolved external values. Core's shared
credential runtime can retain external values in memory until the earliest
configured TTL or adapter credential deadline. Live identity, target, binding,
provider and Network admission still apply to consumption. Revisioned policy
and invalidation metadata use the application database. Agents continue to
receive only credentialless execution definitions. [Secret resolution caching](EXTERNAL_SECRET_PROVIDERS.md#secret-resolution-caching)
Status composition extends the existing revisioned settings document. Anonymous output uses a separate allowlisted DTO, explicit environment approval, public component visibility and current per-check publication approval. No public fallback exists. Internal All monitored services applies repository environment access before aggregation. Draft previews require a global human administrator and use the same sanitized public projection.

### Registry-only HTTP compatibility

The dedicated server.httpPort listener uses the existing registry handlers after
source classification, explicit CIDR and operation admission, then normal bearer
authorization. RFC6598 eligibility requires explicit opt-in. Its persistent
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
Saved-check diagnostics and runtime share `transportDenial` for the deployment TLS floor. The repeated Core, provider and authenticated-operation all-address loops now
call `evaluateAddresses`, against one atomic snapshot per admission. DNS lookup,
capacity admission, credential guards and TLS are deliberately outside that pure
function. Invalid/empty evidence is denied. Every new operation re-reads the
snapshot, including after a bounded queue; provider traffic also rechecks after
TLS. There is no decision cache, synchronization service or new policy entity.
Expiration uses the time of admission and revocation governs subsequent checks;
already admitted bounded operations can finish.

The evaluation endpoint may accept a saved check selector instead of an explicit
simulation context. It rejects combined overrides and derives assignment/source,
port overrides, protocol and scopes from server-owned configuration. Policy only
skips DNS. An explicit destination validation request from a global human
administrator can resolve eligible Core service hostnames using the executor's
trusted resolver and all-address policy checks. Both modes leave service
connections and credential retrieval to the Health Check executor. The phase and recommended resolution are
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
registry-facing DTOs. The Network evaluator retains the full authorized view.

Runtime configuration UX uses the same revision row and evaluator. Exact hostname rules cover eligible public or ordinary private answers. Former public-only grants retain that scope after migration. Independent operator limits continue to apply. Optional
rule justification changes validation only, preserving actor/change audits.
CLI mutations delegate to the same handlers as the Web UI. Provider policy
feedback opens the existing evaluator and explicit rule confirmation, without
retrieving credentials or silently granting access. See [migration details](NETWORK_AUTHORIZATION.md).
