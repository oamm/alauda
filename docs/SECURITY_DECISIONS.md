# Architecture decisions

| Decision | Context and choice | Alternative considered and trade-off | Verification or gate |
| --- | --- | --- | --- |
| ADR-01 Modular monolith | Registry, schedule and evidence share transactional data. Keep one Go Core and explicit package ownership. | Separate services would add independent failure and identity domains. The single process currently shares privileges. | Architecture tests, transaction tests, five-plane map. |
| ADR-02 Credentialless default | Most checks need reachability or protocol evidence. Existing configurations keep Authentication Mode None. | Storing service credentials would expand Core's obligations. Protected operational health can remain unknown. | Evidence evaluator and credentialless adapter tests. |
| ADR-03 Outbound agents | The Go Agent initiates versioned HTTPS polling with an individual revocable credential. Core issues expiring snapshots of authorized monitor assignments. The Agent schedules one execution at a time and persists results in SQLite. Bounded leases carry on-demand work. Both modes invoke the installed one-shot executor and enforce the deployment ceiling. | An inbound listener or generic tunnel would add reachability and arbitrary-operation risk. Offline monitoring incurs a bounded revocation window. | Verify credentials, replay protection, owner fencing, local restrictions and restart-safe delivery before upgrading a deployment. |
| ADR-04 External secret providers | Provider owns each credential. Core stores references, approvals and usage revisions. A bounded Core memory cache reuses individually authorized values within absolute expiry. | A provider outage can prevent operational verification after expiry. Out-of-band revocation can be observed through a target authentication rejection or the next provider read. | Test live authorization, revision changes, expiry, request coalescing, one safe authentication retry and diagnostic redaction. |
| ADR-13 Agent certificate identity | Offer dedicated client-certificate trust and preserve existing individual credentials across upgrades. Core checks the certificate fingerprint and current agent row on every request. | Native TLS requests optional client proof so first enrollment and the web application can use the same HTTPS listener. Per-request verification binds agent sessions to an authorized client certificate. | Verify single-use enrollment, custody recovery, staged renewal and retirement, external mapping, and revocation on a reused TLS connection. |
| ADR-05 Independent executor policy | Treat an authenticated controller as a potentially compromised issuer. Local environment, egress and credential-use limits belong to the executor deployment. | Trusting the controller's job payload would simplify rollout but remove the independent boundary. | The offline host rejects changed revisions, unsupported operations and destinations outside its local policy. An explicit Agent-source grant and a matching local revision are required for remote dispatch. |
| ADR-06 Evidence-based health | Keep check outcome, verified stages, operational health, source and freshness independent. | A single health badge loses uncertainty. History and aggregation keep more fields. | Redis authentication challenge, evidence freshness and application-source tests. |
| ADR-07 Production secret isolation | Production Core can register and verify providers over native HTTPS. Protected reusable group reads require custody, a compatible provider and exact consumer approval. Legacy execution retains its development gate. | Encrypted custody protects the database. Operators must grant least-privilege provider identities and independently control egress. | Test the production execution gate separately from registration and verify authorized reusable group consumption. |
| ADR-08 Layered network policy | Persisted rules authorize fixed monitoring operations. Mandatory destination checks and explicitly retained operator ceilings constrain them. Validate every resolved address and verify the connected peer. | Registered endpoints alone cannot grant egress. Existing installations relying on empty CIDRs must provision allowed networks explicitly. | No-dial, revocation, mixed DNS, TLS and peer tests. |
| ADR-12 Independent transport policies | PostgreSQL storage delegates explicit non-opportunistic modes to pgx under an operator-set minimum. The monitoring deployment floor applies to each credential source. Credential management, Agent, and secret-provider channels retain their own HTTPS requirements. | An explicitly configured monitored connection may use weaker transport when the deployment permits it. Exact destination and current credential-use approval remain independently enforced. | Verify the selected transport against local database servers, enforce no-dial on denied probes, and test stale reference revisions. |
| ADR-09 Registry integrity | Restrict machine registrations to deployment-owned service and environment grants. Audit transactionally. Expose an optional ETag precondition for endpoint updates. | A general ownership or approval service would change the product model. Human write roles and unconditional legacy callers remain privileged. | Writer binding, stale revision, environment matrix and registration tests. |
| ADR-10 SDK failure isolation | Bound token retrieval, response size, cumulative time and retries. Cache discovery briefly in the consuming adapter. | Resolving each business request increases coupling. Unbounded last-known-good data keeps revoked endpoints alive. Existing consumers gain typed failures at the new limits. | SDK origin, oversize, Retry-After, cancellation and compatibility tests. |
| ADR-11 Local execution host | Validate process separation with an operator-installed definition and a one-shot Go host that delegates to the existing engine. Scope the local host to credentialless exact DNS, TCP, TLS and HTTP(S) status checks. The installed operator policy pins methods and paths and permits only GET or HEAD. Manual Agent execution requires a saved monitor, Agent acknowledgment and a revocable lease bound to the saved revision. | A daemon accepting jobs would need an authenticated, revocable control channel and live policy distribution. The local host incurs process startup. The separate polling agent owns leases, replay persistence and authenticated reporting. | Run the process harness, stale-revision, invalid-policy, deadline and cancellation tests. Deployment verifies OS identity, quotas and egress separately. |

## Runtime network authorization consolidation

ADR-14 uses the existing revisioned policy snapshot for service sockets. On fresh installations an exact public hostname, IP or CIDR is a rule destination. Protected destinations, operator and installed executor limits, explicit Deny, all-answer validation, pinned peers and verified TLS remain independent safeguards. Default deny applies to unmatched connections. Legacy eligibility and deployment grants remain active only for installations awaiting an operator-reviewed transition. See [migration semantics](NETWORK_AUTHORIZATION.md).

## Reusable secret definitions and explicit consumption
Secret groups intentionally extend protected authenticated execution beyond the former development-only legacy reference workflow. Native TLS and valid custody are required; groups alone confer no consumption permission. Global human security administrators authorize exact stable consumer bindings, while monitoring editors cannot attach arbitrary reusable credentials. Group verification is a distinct administrative read and does not authorize a destination. Legacy restrictions migrate unchanged. No agent receives retrieved values.
Status presentation groups are stored in existing revisioned settings rather than registry categories. Public visibility requires both explicit composition approval and existing check publication approval. Saved empty layouts stay empty; internal authenticated all-monitored fallback never becomes public.

### ADR — Registry HTTP compatibility

Retain secure primary TLS and Agent channels. An independently bound registry-only
HTTP capability checks operation eligibility, source classification, and explicit
CIDR admission before existing
bearer/resource authorization. Bootstrap seeds one application setting once;
complete updates and audit commit atomically with CAS. Read committed policy per
request instead of a mutable admission cache. This trades one bounded database
read per eligible request for immediate fail-closed revocation across pooled
connections and shared-database Core instances. HTTP source restrictions cannot
provide confidentiality or cryptographic identity. A persisted private-and-shared
mode represents explicit RFC6598 opt-in independently of the authorized CIDRs.
Existing documents inherit private-only behavior. Infrastructure remains responsible
for the origin and protection of traffic on shared-address paths.

## ADR - Reviewed environment lifecycle

Environment deletion is a human administrator operation on the existing registry.
It uses the retained environment row and existing deployment associations, not a
cascade or a resource migration service. The revisioned review and exact source
name are mandatory on execution. Empty environments need no destination; active
deployments move intact only to an enabled, non-conflicting destination. A retained
destination deployment still owns its existing uniqueness constraint and is not
merged or resurrected implicitly.

Active environment-specific credentials, provider mappings, policy, status publication,
identity assignments and Agent state block reassignment until their owning
administration flows resolve them. Even a valid destination secret mapping does
not authorize retargeting an existing binding. Configure and authorize a new
binding explicitly after transfer. Registry metadata movement never provisions
infrastructure, copies Allow rules or grants destination access.

Disabled source credential and policy metadata stays retained without becoming destination authority. Cancelled Agent jobs must pass their existing execution deadline before transfer.

A single transaction validates the reviewed resources, preserves historical
observation identity in existing metadata, moves deployment associations, resets
only current health projections, soft-deletes the environment and audits counts.
Source/destination health history stays separated without a schema migration.
Internal check revision guards fence queued claims and late result writes without
changing existing credential fingerprints. Source observation metadata is assigned
by the server and cannot be supplied by the health client as authority.

The former identifier-only DeleteEnvironment RPC cannot express confirmation or
a reviewed dependency revision and now returns failed_precondition. The existing
CLI uses the reviewed REST lifecycle with --preview, --destination-id, --revision
and --confirm-name. Ordinary registry/discovery SDK routes are unchanged.

## Existing outbound engine consolidation

Retain `health.Executor` as the only application destination-policy engine.
Share its rule predicates, health scope derivation and finite address-evidence
validation instead of introducing policy interfaces for each consumer. Preserve
recipient pins, inbound admission, secret bindings and Agent-local ceilings as
independent boundaries. The CLI transports requests to the authenticated API;
saved-check evaluation resolves authoritative attributes on the server. No
schema migration or permission expansion is required. Legacy response rendering,
legacy network deployment mode and fixed-operation adapters remain compatibility
adapters, not second authorization engines.

### Exact hostname defaults and optional justification

Fresh policy-only installations start with Default deny. Exact public hostname Allows use the shared evaluator without a separate eligibility switch. Removing previous eligibility predicates requires an operator-reviewed migration that preserves effective permissions. Rule mutations remain audited with or without justification.

## One outbound policy document per rule

Extend the existing revisioned rule model with bounded destination and scope
lists. Preserve singular selectors for existing data and clients, including
the historical scope of wildcard Allow rules. HTTP route constraints are
optional and enforceable at runtime through the same connection scope.

Ship the relevant application rules in the existing acknowledged Agent
snapshot. A deployment-owned opt-in delegates check definitions while retaining
the local infrastructure ceiling. Independent exact definitions remain
available for older deployments and operators that require path-level approval
outside Core. Migration 059 preserves their data and makes older readers fail
closed on the upgraded policy table.
