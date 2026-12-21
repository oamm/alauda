# Security invariants and STRIDE assessment

Assets include authoritative service routes, executor egress, session and application identities, binding revisions, provider bootstrap credentials, operation results and administrative evidence. The adversaries considered are untrusted clients, malicious registered services, privileged insiders, compromised machines, build dependencies and compromised operators.

The relevant crossings are browser or SDK → API → database, worker → DNS → destination, resolver → Infisical, application → evidence ingestion, and CI → release registry. Core and its database can each affect the inventory. Deployment administrators control Core binary, configuration and credentials. The assessment assumes an intact host kernel, working trust store and protected deployment inputs unless the row explicitly considers compromise. Severity reflects impact under the stated precondition. Likelihood is qualitative and depends on who can satisfy it.

| ID / STRIDE | Evidence and precondition | Impact, severity and likelihood | Control and verification | Residual |
| --- | --- | --- | --- | --- |
| ZT-01 Elevation | REST scope classification previously searched operation-like text anywhere in the path. A caller controlled the service key. | Unauthorized mutation of discovery data. Critical for consumers relying on these routes. Plausible with a read credential. | Fixed structural classification in `auth/middleware.go`. TestResourceNamesCannotSelectAuthorizationOperation. | Review every new operation and its required secondary capabilities. |
| ZT-02 Tampering | Previously a machine with broad write authority could replace unrelated endpoints. Runtime registration already resolves a deployment. | Traffic redirected to another dependency. High, plausible for a compromised writer. | Match verified key ID, stored service and environment at registration/deregistration. Restrict generic RPC mutations. TestMachineRegistryWriterRequiresDeployedServiceAndEnvironmentBinding. | A compromised authorized writer can still replace its own service. Human management is a privileged role. |
| ZT-03 Disclosure / elevation | Environment middleware used a map assembled from request fields and URL parameters. Scoped list or stream handlers may consume different fields. | Cross-environment metadata disclosure. High, given a scoped credential. | Canonical RPC message decoding, query rejection, SSE environment predicate and scoped repository reads. TestAllRPCResourceReferencesEnforceEnvironment and TestScopedApplicationKeyCannotBypassEnvironmentBoundary. | Future projections must constrain SQL and aggregation at their own resource boundary. |
| Event streaming | Sharing a database reader across subscribers could cross an environment boundary or let a slow client delay other clients. | Scoped registry disclosure and stalled delivery. | Authenticate and authorize each connection. Only share readers with identical effective environment grants and filters. Apply those grants in both cursor lookup and history SQL. Bound readers, subscribers and buffers. On a slow stream, reconnect from the last received durable ID. Tests cover foreign cursors, writes through a second connection and slow subscribers. | A subscriber keeps the authorization snapshot of its open stream as before. Reconnect reauthorizes. Retention can remove a resume anchor, requiring a fresh list before resuming. |
| ZT-04 Spoofing / repudiation | Forwarding headers were trusted for audit attribution. Application keys could appear as anonymous. | Misleading investigation. Medium, likely on directly accessible API. | Use socket peer, authenticated issuer ID and correlation ID. Runtime registration commits a scoped change digest. TestResourceNamesCannotSelectAuthorizationOperation. | Behind a reverse proxy, IP identifies the proxy. Database administrators can alter local evidence. |
| ZT-05 Disclosure / tampering | Ordinary webhook transport accepted channel URLs and redirects. SMTP accepted persisted configuration. An alert administrator could influence delivery. | Unapproved egress and disclosure of incident metadata. High, conditional on creating or editing a channel. | Exact HTTPS pin, bounded response headers, verified socket and TLS, no proxy or redirects. SMTP delivery disabled. TestDeploymentTransportBindsExactURLAndRejectsRedirects, TestRejectedSocketIsClosedBeforeProtocolUse. | Approved receivers see the incident payload. Legacy DB copies can retain old channel credentials. |
| ZT-06 Elevation | Managed Allow could grant target access without a ceiling when deployment networks were empty. Standalone DNS used the resolver without a name grant. | Expansion beyond deployment intent. High, plausible for policy or check administrators. | Every engine constructor now enforces the network ceiling and DNS name grant. Broad CIDRs cannot implicitly include loopback. Negative policy matrix, revocation and no-dial tests. | Deployment must choose narrow prefixes. An allowed DNS name can still query adversary-operated authoritative DNS. |
| ZT-07 Disclosure | A registered profile was sufficient to activate the Infisical client in Core. Core shares the management process identity. | Exposure of monitoring credentials after Core compromise. Critical when production bootstrap material is mounted. | Legacy production adapters remain unavailable merely because a profile exists. Reusable group execution additionally requires native TLS, custody and a human administrator-approved exact binding. TestProductionRegistersNoSecretAdapters and TestAuthenticatedRedisWithExternalProvider. | Withhold identities outside the approved provider scope. Core necessarily handles authorized credentials transiently in memory. |
| ZT-08 Spoofing | An authenticated issuer can request observations from a separately deployed credentialless agent. A compromised workload can falsify its own results or disclose its bearer. | Remote execution or credential misuse from compromised Core. Critical if enabled with broad local identity. | Agent enrollment and access use separate verifier domains, scoped assignments and bounded leases. TestAgentLifecycleTLS and the lease contracts check revocation, replay, ownership and stale grants. The local definition remains operator-owned, including HTTP(S) method, path, status and optional DNS expansion. Manual dispatch requires an acknowledged saved monitor revision and uses a one-job lease bound to the intended Agent and policy revision. An approved DNS expansion is checked against explicit Deny for both names and the pinned address. TestAgentSystemdLifecycle covers the actual process on a disposable runner. | Bearer theft enables impersonation within the grant until revocation. A running socket has a bounded cancellation window. Credentialless GET and HEAD still depend on the configured endpoint having safe semantics. Require independent firewall, protected local state, verified artifacts and systemd acceptance before rollout. |
| ZT-09 Denial of service | SDK content reads and server-directed delays lacked an operation-wide bound. Alert retry metadata could select unbounded attempt counts. | Memory pressure and stalled workers or consumers. High, plausible with a failing upstream. | SDK deadline, body ceiling, short retry window and origin check. Alerts cap backoff and attempts. SDK oversized-response, Retry-After and origin tests. | An injected SDK handler or an application callback can ignore cancellation internally. Apply independent process budgets. |
| ZT-10 Tampering / repudiation | Concurrent edits can use the same previous endpoint or category revision, including on coarse clocks. | Stale overwrite. Medium, plausible with two administrators. | SQL compare-and-update for endpoints, ETag/If-Match, monotonic update timestamps, registry audit. TestEndpointRevisionProtectsConcurrentUpdate and category lifecycle regression. | Some routes allow unconditional edits for compatibility. Audited digests are insufficient for point-in-time reconstruction. |
| ZT-11 Spoofing / disclosure | Development auth bypass, TLS-optional DB settings and bearer transport could be selected outside a protected boundary. | Identity or inventory exposure. High, conditional on deployment configuration. | Configured API always authenticates. Secure cookies in production, origin checks, role ceiling, metrics capability. PostgreSQL requires an explicit non-opportunistic mode and defaults to a production minimum of verify-full. TestServerDeploymentBounds, TestStorageTLSRequiresExplicitModeAndDeploymentConsent and the SDK origin test. | Trusted TLS ingress is required. Bearers remain replayable until expiration or revocation. An operator who authorizes a weaker DB mode accepts its exposure and must isolate the traffic. |
| ZT-14 Disclosure / spoofing | A monitoring operator can select plaintext or TLS without hostname verification. | Credential or evidence exposure. High for authenticated traffic if a less trusted system can observe or manipulate the network. | Core enforces the deployment TLS floor and centralized Network policy before dialing. It pins the peer, completes the selected TLS handshake where configured, and checks current credential-use approval before delivery. `TestMonitoringTransportDeniedBeforeDial` and `TestCredentialUseIsBoundToTheOperation` exercise these boundaries. | Plaintext can disclose credentials and returned evidence on the wire. TLS modes below Verify full give weaker peer identity guarantees. |
| ZT-15 Disclosure / tampering | Direct provider registration accepts credentials over HTTPS and encrypts them in Core. A privileged operator or a database attacker may attempt to reuse credentials against a different origin or scope. | Exposure of an Infisical Machine Identity and its approved secret reads. High if authorized inputs or deployment keys are compromised. | Require native Core TLS, role and environment authorization, an exact authorized origin and scope, pinned network policy, and versioned AES-256-GCM bound to provider identity and scope. Use body-free audit events, disable direct mode without a valid key and keep legacy production resolution disabled; require exact administrator-authorized bindings for reusable groups. Verify with TestDirectProviderRequiresTrustedIngressAndPersistsOnlyCiphertext and TestDirectCustodyBindsOriginScopeAndProvider. | A compromised Core or a party with both the database and the custody key can recover bootstrap credentials. A restored backup can contain an older credential until it is revoked in Infisical. |
| ZT-16 Availability / tampering | A custody key may be lost, replaced, or provisioned inconsistently across Core replicas. Concurrent changes can conflict with credential rotation or policy changes. | Previously registered provider credentials may become unavailable. Services are reported with unknown or blocked monitoring evidence where applicable. | Require a protected key outside the database, serialize automatic initialization with a persisted key identifier, and use revision checks for policy changes, credential replacement and removal. Validate candidate Universal Auth credentials before replacing ciphertext. Preserve previous key reads during a controlled maintenance rotation. Verify with TestAutomaticCredentialKeyAndStagedRotation and the SQLite/PostgreSQL credential storage contracts. | Deployment-owned keys require coordinated rollout and separate backup. Token Auth connectivity tests verify TLS only. Authentication and access require testing an approved secret reference. Removal from current storage cannot revoke upstream credentials or recover copies in backups. |
| ZT-17 Elevation / disclosure | A global administrator can select Default allow for unmatched Core health destinations. A hostname can resolve inside or outside the deployment boundary. | Broader Core egress inside a deployment's authorized networks. High when the deployment ceiling is broad and the setting is enabled. | Keep Default deny on upgrade. Require admin authorization, confirmation, revision checks and an atomic audit event for the change. Evaluate protected addresses, deployment CIDRs and ports, and explicit denials before the fallback. Revalidate DNS answers and use the existing pinned transport. Preserve independent agent and provider grants. TestNetworkDefaultsAndEvaluationTrace and TestNetworkDefaultRequiresAdminConfirmationAndPersists cover these boundaries. | Privileged administrators can broaden access inside the deployment ceiling. Use narrow CIDRs and independent egress enforcement. Upgrade all Core replicas before enabling the new mode. |
| ZT-16 Disclosure / resource exhaustion | Public Service Status creates an anonymous read boundary over private monitoring history. An untrusted client can repeatedly query it, and a privileged user can publish descriptive text. | High if internal inventory or pre-publication history is disclosed. Load is plausible for an exposed deployment. | Default-disabled switch, revision-bound per-check approval, strict public DTOs, date cutoff, no-store, bounded interval, fixed query shape, peer rate limit and concurrency cap. Internal queries bind environment grants before selecting evidence. TestServiceStatusPublicBoundary, TestServiceStatusOverallUsesOnlyCriticalVisibleEvidence and the dual-database projection contract verify the boundary. | Administrators can type sensitive text into fields explicitly marked public. Recipients can copy already published data, and an in-flight request may observe a snapshot taken immediately before a check is revoked. Protect the public route with ingress limits at scale. |
| ZT-12 Tampering | Release gates previously built and published without vulnerability or image gating. Dependency scans identified reachable Go advisories. | Compromised build or runtime. High, given a vulnerable or compromised input. | Targeted version changes, locked workflow actions, source and release-image gates plus SBOM. See [verification](SECURITY_VERIFICATION.md). | A scanner misses unknown issues. Signatures, protected CI ownership and release verification at deployment require operational setup. |
| ZT-13 Spoofing / integrity | Consumer names can be client metadata. Several consumers can observe different results for the same service. | Misleading global availability, medium, plausible for an authorized consumer. | Bound application reports, distinct observations, expiration and backend evidence dimensions. Existing reported-health and evidence tests. | An authenticated reporter can report false observations within its grant. An attacker controlling the database can fabricate history. |
| ZT-17 Agent issuer compromise / enrollment replay | A network attacker, stolen invitation, copied client key, compromised Core or rolled-back database attempts to establish agent identity. | High for forged monitoring evidence and unauthorized polling. | Verified HTTPS bootstrap, proof-of-possession CSR, atomic invitation consumption, AES-256-GCM signing-key custody, independent client trust and per-request fingerprint, agent status and environment checks. Replacement keys are staged before activation, which invalidates the prior certificate and session. | An authorized copied key can act as its agent until revocation. A compromised Core can use its loaded signing key. Review restored state against trusted revocation evidence before opening ingress. Legacy credentials retain their bearer risk. |
| ZT-18 Agent distribution tampering | A substituted script or archive is supplied to a privileged installer, or an untrusted job attempts to publish it. | High for installer-host compromise. | Official product tags are protected and must reference source reachable from `main`. Read-only jobs build and test both targets. The privileged publishing job verifies its attested assets and remote downloads. Operators verify the scripts before running them, and the installer verifies an exact-tag publisher attestation and extracts only known regular files. | Repository release permissions, GitHub's public trust roots and the operator's privileged verification environment remain trusted. Root compromise and execution of an unverified installer are outside those guarantees. |

## Invariants for changes

Direct Health Checks add an authorized destination without registering a dependency. Core resolves the Environment from the target and checks it against the caller's grants. A direct check supplies no Service identity to Network matching. Environment and execution source still participate in policy evaluation, and runtime DNS and peer binding still apply. Reassociation invalidates saved credentials and starts a new evidence window. Published results require explicit revision-bound approval and omit addresses and execution diagnostics. The authenticated CLI and custody fixtures exercise service-scoped Allow isolation, explicit Deny, scheduling, and credential removal after a destination change. A broad Environment or deployment policy can still authorize broad egress for a privileged operator.

External TLS trusts the last proxy to enforce client-side HTTPS, validate the host and overwrite forwarding headers. Core accepts application requests only from a configured proxy peer with one HTTPS protocol and the exact public authority. An optional single proxy-supplied client IP affects rate limits and audit attribution. No proxy metadata supplies a native TLS connection or client certificate. Direct requests are limited to unauthenticated health and readiness probes. The private HTTP hop exposes request data to parties able to observe or control that hop. Restrict it independently and keep trust ranges narrow. HTTP-only browser sessions require an explicit HTTP origin in production. Tests exercise untrusted IPs, incorrect schemes and hosts, list-form headers, cross-origin writes, and Secure cookies through an actual TLS reverse proxy.

A shared Agent retains one machine identity. Migration 042 preserves each original grant. An authorized lifecycle operation covers every environment on the identity. Grant edits also check the new environments and the prior selection in the transaction. Core resolves the check's persisted execution environment and verifies current grants, policy revision and the actual assigned check before accepting execution evidence. Removing an assigned environment requires detaching its check first. The Linux executor accepts only the environment in the operator-installed local definition. A stolen Agent identity can act within its current grants until revocation. A previously issued network operation can finish within its lease deadline. The dual-engine lease tests, TestAgentLifecycleTLS and TestAgentMultiEnvironmentProcess exercise these boundaries.

Agent deletion is a transaction that invalidates invitations, machine credentials, sessions and jobs and records the deleting actor and assignment impact. Core locks the agent row within the caller's environment scope and rejects deletion while an assignment exists. The tombstone preserves historical job links. Reservations written by older versions remain in force. Deletion cannot recall an operation already in flight. TestAgentInvitationReplacementAndDeletion and the SQLite and PostgreSQL lease contracts check deletion races, scope and retained evidence. Copy-ready inline enrollment may expose the token to local history, process inspection or host command auditing until consumption or expiry. Use the hidden prompt or protected standard input to avoid that local exposure.

An offline Agent can run only the credentialless operations in its last scoped grant, until the earliest policy, certificate or grant expiry. The default window is 60 seconds and the maximum is 300 seconds. Core serializes authorization against changes to the Agent, monitor and policy and fences a new scheduler owner until the old grant expires. A connected Agent suspends execution on confirmed credential rejection. A disconnected Agent learns of revocation at reconnection or stops at expiry. Network operators can enforce immediate containment with independent egress restrictions.

Schedule authenticity relies on the enrolled Core TLS identity and the Agent's protected storage. The Agent checks identity, policy digest, increasing issue time and expiry when applying an update. The workload owner or a compromised Agent account can falsify observations or roll back private state within the remaining grant window. A compromised Core can issue bounded credentialless operations against destinations explicitly approved in the deployment ceiling. Use exact definitions for paths that require operator review and independent egress to contain the workload. No stored Core credentials are included in a grant. Epoch timestamps require synchronized Core and Agent clocks.

Buffered results retain their execution IDs and original measurement context. Core verifies the original lease and its scope before durable acknowledgement. Replayed receipts cannot create duplicate history. Results belonging to a prior measurement period remain historical. Imported observations have no incident or alert side effects. Tests exercise changed and unchanged snapshots, real local HTTP evidence, expired authorization, outbox restart, duplicate delivery and deployment ceiling rejection. The native Linux package and live workload recovery need their own distribution checks.

A rejected or revoked identity stays in private local storage for explicit recovery. Core remains the authority on its validity. The daemon stops requesting jobs after confirmed revocation and records a sanitized reason. A ready idle Agent reports no installed configuration revision, check or timeout, so the readiness heartbeat grants no execution. Saved Agent diagnostics use the monitor assignment and revision-bound lease. Draft diagnostics select a matching installed definition independently of scheduled assignments. For a hostname, Core authorizes its exact operator-installed address pin without resolving the name. The pin is bound to the configuration digest and checked during lease and completion. The local executor uses the shared network engine to reject the entire DNS answer set if any address is outside that single-address limit. The dial remains pinned and verifies the peer, and TLS verifies the registered hostname. A DNS outage or address change stops execution until the operator and current Core policy can authorize it. A lease already issued remains valid only through its short deadline, and Core rechecks the policy revision before accepting evidence. This still trusts the installed binaries, policy file permissions and independently enforced egress controls.

Managed ingress TLS adds a distinct server signing key to Core's deployment trust boundary. Core issues only its configured server SANs, protects local state with private permissions and a single-writer lock, and validates replacement material before activation. Missing or corrupt state with an initialization marker fails closed. A compromised Core account or readable backup can expose the server signing key. Deleting all state and its marker erases evidence of initialization. Clients must receive the public CA through an authenticated deployment channel and independently verify server identity. [Server TLS lifecycle and recovery](SERVER_TLS.md)

Runtime Infisical registration removes the YAML profile prerequisite. A provider administrator can select the application scope only within an origin independently allowed by a Secret provider HTTPS rule for the precise host, port, environment, and Core. The deployment network ceiling and network denials still apply. Core rechecks authorization before DNS and after the verified TLS handshake, including when a rule is revoked. Explicit deployment-defined direct scopes retain precedence. Native TLS, CSRF protections, revision checks, and authenticated encryption remain required. Production Core can perform provider verification and explicitly approved reusable-group reads through the existing protected client. Exact administrator-authorized bindings are required for group consumption; legacy reference resolution retains its original gate. A compromised Core with access to the key can recover registered credentials, and a compromised authorized Infisical endpoint can receive credentials sent for authentication. Use least-privilege Machine Identities and separate custody backups. `TestRuntimeProviderRegistrationWithoutProfiles` and `TestPersistedRedisCredentialBindingExecution` exercise the new route, no-dial denial, and existing execution boundary.

A shared Infisical provider increases the number of environments a single upstream identity may reach. Core authorizes the exact check destination, resolves its local environment through an explicit provider mapping, checks the persisted project and remote environment on the reference, and evaluates egress in that local environment on each dial. A provider update locks out competing reference writes and rejects changes that would retarget an existing reference. Token reuse includes the provider revision, profile and effective environment. Mapping-only credential resealing requires the existing registration controls, the same endpoint and project, and the original authenticated envelope. Use independent providers when credentials require separate upstream privileges. `TestInfisicalMappedExecution`, the secret metadata storage contracts and the runtime provider registration test exercise these boundaries.


Temporary certificate activation can interrupt administrative access. Core persists the candidate and deadline in the private TLS directory, verifies the candidate against the actual bound listener and deployment-authorized trust, and accepts confirmation only from the preparing administrator on a TLS connection bound to that candidate. Session tickets are disabled. Expiry and startup reconciliation restore the last confirmed identity. Browser disconnects and expired sessions cannot extend the deadline. A compromised Core, lost volume, expired recovery certificate, or failed storage can require local recovery. Private activation material has the same filesystem and backup exposure as the existing server key. External clients can have different trust anchors. [Safe certificate activation](SERVER_TLS.md#safe-certificate-activation)

A transport change can expose a private HTTP backend or interrupt administrative access. The same global human administrator prepares and confirms the candidate. Core binds each accepted connection to its transport policy, verifies the bound listener, checks the candidate public origin and enforces proxy peer and forwarding-header checks for external HTTPS. HTTP sessions after an explicit switch have a separate cookie name. Custom private key upload requires native HTTPS, including when a trusted proxy terminates public TLS. An administrator controls proxy trust and must isolate the backend. Client trust, proxy configuration and DNS remain independent of Core verification. The existing journal, deadline and recovery CA protect against an unreachable candidate. [Transport recovery](SERVER_TLS.md)

Legacy internal process overrides retain their recorded precedence. The operational endpoint provides read-only diagnostics. Deployment enforcement can supersede a retained override on each replica. [Configuration migration](CONFIGURATION_INVENTORY.md)

Authenticate privileged entry points, including diagnostic and infrastructure endpoints. Match permission, resource, environment, executor, operation and current revision. Treat human-issued tokens, app keys and agent credentials as distinct. Never expand local privileges from Core. Reject uncertain network decisions before dialing. Validate all DNS answers, the actual peer and TLS identity. Only a predefined operation may consume a bound secret. Persist only its sanitized result. Keep application and agent evidence distinct and expire it. Constrain allocations, retries, queue capacity, concurrent work and consumer impact. Lifecycle migrations must preserve live state, audit and evidence semantics.

Endpoint names select targets when scoped health policies materialize new checks. Reconciliation of an existing check under the same policy keeps the saved endpoint ID, including when the endpoint is disabled. Reusing an old name cannot redirect the existing check. Explicit selector changes and policy overrides still resolve targets in the owning deployment, and execution still requires the existing environment and network admission.

## Assessment references

The review uses the following specifications as engineering references. The repository has no formal certification. [NIST SP 800-207](https://doi.org/10.6028/NIST.SP.800-207), [OWASP ASVS 5](https://asvs.owasp.org/), [OWASP API Security Top 10 2023](https://api-security.owasp.org/editions/2023/en/0x11-t10/), [CWE-862](https://cwe.mitre.org/data/definitions/862.html).

The outbound controls, secret lifecycle, audit design, client lifetime and provider bootstrap were reviewed against the relevant primary guidance. [OWASP SSRF](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html), [OWASP Secrets Management](https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html), [OWASP Logging](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [Microsoft HttpClient](https://learn.microsoft.com/en-us/dotnet/fundamentals/networking/http/httpclient-guidelines), [Infisical Universal Auth](https://infisical.com/docs/documentation/platform/identities/universal-auth).


## Provider policy scope consolidation

Application provider traffic uses the existing Secret provider HTTPS purpose, exact host and port, Core source and an explicit Global or effective environment grant. Global grants carry no service association and do not bypass reference bindings or provider mappings. Generic HTTPS and historical protocol/source wildcard Allow rules retain their prior permissions. Generic HTTPS Deny rules continue to cover provider HTTPS. The shared evaluator checks protected destinations, deployment boundaries and Deny rules before the explicit provider grant. Deployment profiles retain their existing deployment authorization path through an internal context flag, which cannot be submitted through the evaluation API. Policy-only hostname results remain indeterminate pending validation of every resolved address. Residual uncertainty includes external DNS changes and upstream availability, which require the existing pinned dial and TLS identity checks.

Draft Network Policy evaluation accepts untrusted proposed rule fields only after
the existing evaluation permission and the corresponding create or update
permission are checked. It applies the draft to a private copy of one current
policy snapshot. A replacement requires the saved rule version and inherits its
migrated address restriction from that snapshot. System rules cannot be replaced.
The static evaluator cannot publish a rule, issue a grant, resolve DNS, dial a
socket or record a blocked attempt. The presented policy revision can change
before a later execution, and runtime DNS, peer and transport evidence remain
unavailable from this operation. The draft API and no-network regression tests
exercise these boundaries.


## Retired deployment authorization

Network Policies authorize service sockets. Startup rejects ambiguous permissions during migration and materializes only the effective legacy grants. Existing public-only hostname Allows retain their scope. New exact health-check hostname Allows can authorize normal private peers. Core validates every DNS answer, rejects mixed public and private hostname-only authorization, dials a pinned numeric address and verifies the connected peer. TLS validation and protected destinations still apply. Independent operator ceilings and executor-local bounds constrain the rules. The remaining trust assumption is that an operator who authorizes a hostname delegates its eligible address selection to DNS within these bounds.

### Inbound HTTP compatibility trust boundary

Explicitly authorized unencrypted registry consumption is an intentional transport
exception, disabled by default. Source IP is reachability evidence, not encryption
or cryptographic identity. The default permits explicitly listed RFC1918/ULA
ranges, and opt-in enables explicitly listed RFC6598 ranges. Whole-prefix
validation excludes public and other unsupported space. RFC6598 also appears on
ISP infrastructure. A shared address gives no evidence of VPN authentication or
tunnel encryption. Deployment routing and ingress controls must reject shared
addresses from unauthorized paths, including when a proxy or NAT obscures them.
The inbound setting grants no outbound destination permission. In addition,
ambiguous addresses, universal prefixes and duplicate canonical networks fail
validation. Explicit route/method allowlisting blocks management, secrets,
certificates, Agent and active-monitoring operations. Browser cookies are stripped.
Forwarding headers have authority only across operator-configured proxy boundaries;
chains stop at the nearest untrusted source and ambiguous evidence fails closed.

Per-request committed policy reads prevent keep-alive or cross-instance stale
authorization after revocation. Persistence failure denies compatibility; CAS and
transactional audit prevent partial/lost updates. Already-admitted requests may
complete after a revocation. Negative tests cover source spoofing, privileged
paths, shared opt-in, invalid downgrade, mapped IPs, invalid prefixes, empty policy, failed persistence, concurrent
updates and real pooled HTTP/HTTPS requests. Residual risks are plaintext bearer
disclosure, compromised approved hosts/proxies, NAT source collapse and deployment
port exposure; prefer verified HTTPS and independent infrastructure isolation.

## Secret choice listing and execution authority

### Registered secrets and reusable membership

Local secret registration adds an encrypted credential store within the
existing Core custody boundary. Native Core HTTPS, an unrestricted human
administrative identity, the deployment restriction, and the transactional
registration policy gate local value writes. Authenticated encryption binds the
envelope to its stable secret ID and environment. Metadata responses, audit
events, database definition documents, and test results exclude the value.

Group aliases do not confer access. A binding selects stable IDs and, where
applicable, exact group memberships. Core rechecks the registered target,
configuration, group membership, state, environment and network policy before
using any credential. Foreign keys prevent deletion of referenced definitions
or memberships. Replacing a value preserves the approved consumer binding.
Environment reassignment does not transfer credential authority. The existing
Agent path remains credentialless.

Negative cases include plaintext ingress, unauthenticated testing, stale and
disabled group bindings, duplicate aliases, deletion with live dependencies,
and persisted disclosure. Remaining uncertainty includes compromise of Core
with custody key access, provider availability, and copies held temporarily by
language and transport libraries. In-flight authorized protocol bytes cannot
be recalled after a concurrent revocation.

Reusable reference choices expose identifiers and aliases to existing unrestricted
human administrators in the resolved target environment. Listing does not retrieve
values or establish transport approval. Mapped provider and enabled group/reference
checks still apply. Binding, manual preview and scheduled execution continue to
validate the exact destination, operation, execution source, revision and transport
policy independently; a listed reference cannot authorize unverified TLS or Agent
credential delivery. Negative execution tests must continue to reject these cases.
Discovery reads registry metadata and health observations without resolving secrets.
A missing check remains Unknown, eligible under usable/all but excluded by healthy.
Production SDK/version and request evidence is required to attribute an incident;
local compatibility fixtures cannot establish what a deployed binary sent.

## Environment deletion and reassignment

Only an unrestricted human administrator can execute the reviewed lifecycle.
The existing environment identity is soft-deleted; services are never cascaded.
A dependency revision and exact source name confirmation are checked inside the
same transaction as registry reassignment, source deletion and correlated audit.
SQLite obtains its existing immediate write transaction; PostgreSQL takes short
metadata table locks to cover foreign-key and JSON-scoped dependency phantoms.
No network operation is part of that transaction.

Active credential bindings, source-scoped provider mappings/references, network rules,
Agent grants/assignments, reporter bindings, active incidents, health/alert policy,
identity assignments and status publication require explicit resolution through
their owning administration flows. No Allow, credential context, Agent grant or
application permission is copied. Destination deployment collisions, including
retained unique rows, fail closed. Deployment writer assignments in immutable
Core configuration also block the API operation.

Historical results retain their source through server-written observation metadata;
read authorization and history projections use that identity. Current health ignores
source observations after a move. Queued persisted checks carry an internal revision
which claiming and result recording revalidate; active leases block transfer.
Disabled source credential/policy definitions remain retained without transfer or destination authority.
Pending, leased and cancelled Agent jobs fence transfer until their existing deadline; cancellation is not proof that delivered work stopped.
Internal revision data is excluded from credential definition fingerprints to preserve
existing approvals. Already admitted bounded executions can finish without
persisting a result. Remote SDK discovery caches keep their existing expiry window;
Core cannot invalidate caches held by independently running consumers.

Negative and integration tests cover authorization, explicit security blockers,
destination conflicts, stale review/execution, concurrent deletion, transaction/audit
rollback and history isolation. SQLite and an isolated PostgreSQL cluster exercise
reassignment. Operators still own deployment configuration and external executor
limits; removing an environment never provisions or moves infrastructure.


### Independent Agent definitions and scheduled monitors

The authenticated heartbeat may advertise up to eight operator-installed definitions.
Core treats enrollment, supported operations, current readiness, monitor assignment,
and installed policy as separate inputs. Core rechecks the environment, scoped grant
and advertised definition when leasing and accepting evidence. The isolated process
selects the exact definition from its own file and verifies the requested revision and
deadline. A Core compromise cannot insert a definition into that file. A compromised
Agent can still falsify its observations. The global one-job lease remains enforced
even when the Agent is assigned multiple monitors. An asynchronous request never advances
any monitor's schedule or enters its history.

A DNS-only definition requires an explicit exact-name deployment grant and opens no
destination socket. The DNS resolver may still communicate upstream according to
deployment configuration. Hostname socket checks keep the address pin, protected
destinations, connected-peer checks, and verified TLS identity. Operator-approved
relative-name expansions are evaluated alongside the requested name and pinned
address. A fixed HTTP path is still expected to have safe GET or HEAD semantics.

### Policy freshness at dial and dispatch

A snapshot read can wait behind another transaction while a grant expires. Core checks time after retrieving the snapshot at each physical dial. Agent lease creation verifies the central revision under the transaction lock and caps the job deadline at the matched Allow expiry. A connected peer mismatch closes the socket and yields a system denial. Negative tests exercise expiry during a snapshot read, mixed DNS answers, mismatched peers and expired Agent leases. Committed revocations govern subsequent admissions. A connection already admitted or an unexpired lease already issued can finish within its original budget.

### Offline network diagnostics refinement

Diagnostics reuse the execution snapshot and matching predicates; they are not
an authorization engine. Global administrator admission protects rule metadata.
Only fixed scope/target fields are returned, never check metadata or credentials.
Agent authorization still requires an explicit Agent source;
the editor now labels that limitation and offers explicit Core. No persisted
wildcard is silently expanded. Negative tests cover mismatched protocol/scopes,
expired/disabled grants, wildcard source, protected answers and unchanged ceilings.
A live deployment's mode, public-hostname switch, ceiling and DNS remain uncertain
until observed from that deployment. Static matches cannot establish connectivity.

Destination validation adds a DNS side effect for explicitly requested Core
service diagnostics. Only global human administrators can request it. The
existing evaluator rate limit, four-request diagnostic concurrency limit,
shared executor lookup capacity, four-second deadline, and 256-answer limit
bound work. The audit records admission without hostnames or DNS answers.
Persisted policy must admit the lookup after any capacity wait. Core checks a
fresh snapshot after resolution and withholds addresses after a definitive
revocation. The diagnostic has no service dial, credential, or Agent path.
Tests exercise revocation, mixed answers, operator limits, and unsupported
contexts. A privileged administrator with an applicable IP or CIDR rule can
still cause DNS queries to reach the authorized resolver. Resolver policy and
upstream DNS behavior remain deployment responsibilities.

### Consolidation findings and residual uncertainty

Native Health Checks add protocol parsers to the existing Core execution boundary.
Technology metadata carries no execution authority. Native broker probes operate
on one authorized and pinned stream. The fixed requests have bounded line or
frame reads and run under the existing deadline. Advertised broker addresses and
protocol response text stay outside connection selection and diagnostics. SMTP
and NATS require their configured TLS negotiation to succeed before continuing.
Fixed HTTP operations allow only the declared method and path, avoid redirects,
and bind credential delivery to that path and the approved operation. Any
authorized endpoint can still misrepresent its own health or apply local effects
to received operations. Local protocol fixtures exercise rejection and resource
bounds. Vendor version and deployment-specific behavior require separate evidence.

The reviewed runtime paths already shared the destination evaluator and pinned
socket verifier. Duplication around them risked drift: static rule explanations
repeated scope predicates; Web saved-check selection repeated protocol/assignment
mapping; Core/provider/credential guards repeated all-address admission loops.
These now delegate to existing health-domain functions. A saved-check selector
cannot be combined with forged context overrides. Its read-only explanation is
not an execution ticket. Missing evidence, failed snapshot reads and stale local
revisions retain restrictive behavior. No credential binding or TLS floor is
replaced by a network grant.

Shared JSON vectors compare domain static/preflight/runtime decisions with real
API/CLI output. Actual Core and installed-executor transports compare evidence
and revision under identical local ceilings, including mixed DNS and peer
substitution. Existing Agent lease, revocation, concurrent update and credential
negative tests remain separate proof of independent boundaries. Source/AST
ownership tests supplement, and do not replace, behavioral tests. OS egress,
production provider credentials and actual Linux daemon deployment require
separate deployment evidence; an offline policy match cannot establish them.

### Health check direct credentials and response assertions

Core accepts direct monitoring credentials over its native TLS management
listener from an unrestricted human administrator with credential use and
execution authority. Stored AES-GCM envelopes use a check-specific context
that includes the registered instance, service, environment, endpoint,
transport, fixed operation and recipient. The database stores the envelope
separately from read and export projections. Credential writes compare the
current check revision and commit with sanitized audit records. Switching
sources or changing recipient settings removes obsolete credential authority.
Draft values remain request-local.

Core authorizes the destination through the existing Network snapshot, pins
the peer, and completes the configured handshake before opening a direct envelope.
It rechecks the live registered target, the policy and the stored envelope
before delivery. Agents retain their credentialless admission. No client
follows HTTP redirects during credential submission or authenticated probes.
HTTP assertions evaluate one bounded response and record an outcome instead
of the body or the selected JSON value. Missing and null fields have distinct
semantics. Each TLS mode applies the same checks for all credential sources.
Plaintext, Required, and Verify CA leave residual interception or identity risks.

Negative coverage includes plaintext management, missing Network authorization,
credential replacement or removal, recipient changes, bad credentials and
diagnostic redaction. A compromised Core with database and custody-key
access can still decrypt credentials. An admitted bounded request can finish
after concurrent revocation. HTTP acceptance is evidence from the configured
endpoint and depends on that endpoint enforcing its authentication policy.

Migration 046 changes the configuration representation. It carries a provider
binding forward only when its revision and fingerprint match the old registered
recipient and operation. Stale approvals remain stale. Direct envelopes keep
their authenticated context. The installed executor revisions remain wire
compatible and admit the same two fixed operations. Results and audit history
remain in their original formats.

### Consolidated outbound authorization

A compromised rule-management account can create explicit egress grants within independently installed ceilings. Consolidated mode requires a matching Allow for each service socket, applies IP/CIDR Denys to DNS answers and rejects private or special-use answers authorized only by hostname. An independent IP or CIDR rule can authorize permitted private peers. Tests cover mixed DNS, pinned TLS and a changed policy revision. Administrative access and transactional audit remain required even when justification is empty.

Removing a managed eligibility predicate can widen an existing grant. Migration checks the old intersection and deployment fingerprint under the revision write lock. A conflict rolls back the transaction. Disabled or expired rules confer no current authority. Legacy modes preserve restrictions pending review. Already leased jobs may finish within their existing deadline; an independently installed offline executor has no live Core synchronization channel.

### Service Status history and publication

Historical drill-down and filtered outcome totals use the existing authenticated Health Results boundary and execution-time environment attribution. A requested monitor list narrows the authorized query. Public and preview projections share classification and remove evidence counts, reasons tied to internal infrastructure, monitor identifiers and private targets. Cached browser publication responses remain disabled.

Anonymous history queries accept one fixed range and apply the same environment,
component and revision-bound check approvals at every range. Current and historical
status share the check approval cutoff with the internal projection for approved
checks. The public DTO admits aggregate counts and UTC interval timestamps. It
cannot serialize targets, check identifiers, diagnostic categories or execution
metadata. A draft preview uses the same DTO, requires an administrator and cannot
publish changes. Core retains the anonymous request budget, concurrency limit,
publication revision recheck and no-store response policy. Browsers discard a
public snapshot when refresh fails. Recipients can retain already published
information and an in-flight request observes a database snapshot. Regression
tests cover visibility, approval revocation, malformed query parameters and
projection parity.
## Shared instance membership

Primary instance designation is an administrator-only write to an existing
membership. Core verifies the instance and every affected environment. A save
that applies a primary change across all memberships uses the final membership
set and changes only that service's slot in each of those environments.
Clearing affects slots assigned to that instance. The membership lock and
unique index serialize competing writes, and a rejected save rolls back its
membership and designation changes together. An
assigned runtime writer can still make its own primary instance unavailable
through its existing registration authority. Discovery respects the caller's
health policy and returns an error for an unavailable assigned primary while
alternate instances remain available through explicit lookup and listing.

Migration 061 initializes empty primary slots for existing service and
environment memberships with exactly one enabled registered instance. Disabled
registrations count toward ambiguity. Existing assignments are preserved, even
when their instance is unavailable. The migration journal prevents later
startups from filling slots that administrators have cleared.

An instance save can contain pending endpoint changes. Core binds each operation
to the saved instance and applies the existing endpoint validation, membership
checks, and health dependency checks inside the instance transaction. A rejected
endpoint change rolls back the instance, membership, and primary changes.

A caller with access to one member environment could try to redirect a shared
endpoint or execute a monitor approved in a different environment. Registry
mutations verify every affected association in the transaction. The execution
scope resolves the monitor's persisted environment and verifies live instance
membership before applying the existing security and Agent controls. Scoped
reads limit membership metadata to authorized environments. Deletion or
editing cannot detach an environment used by a current monitor on a shared
instance. Changing a monitor target starts a new evidence window and detaches
its credential binding.

An authorized administrator can deliberately share one destination and its
configuration across environments. Environment-specific TLS identity, policy,
and credential approval remain independent. Infrastructure changes made outside
Core and already admitted bounded operations remain deployment responsibilities.

## Core secret cache threats

The cache extends the time that plaintext external credentials reside in Core
memory. Treat a process memory dump as sensitive. Entries and active provider
reads are bounded. Timer expiry, eviction and local invalidation clear owned
mutable buffers. Copies used by drivers and the Go runtime may remain until
reclaimed. Persistence, logs, metrics and diagnostics carry policy, stage
outcomes and timestamps only.

An attacker might try to reuse a cached value after changing a reference,
binding, role, token, environment, provider credential or allowed destination.
Consumption reuses live identity lookup and the existing credential and Network
guards. Keys bind current revisions and authorization context. In-flight
provider reads and waiters recheck those revisions before delivery, and local
invalidation detaches an older fill. Independent replicas read the same
revisioned metadata before use. A credential already delivered to an authorized
service cannot be recalled. A revoked upstream credential can remain eligible
until expiry when Core has no notification and the target still accepts it.

A compromised or malfunctioning service can return authentication rejections
to force additional provider traffic. Each execution can retry one recognized
authentication rejection within its original deadline using the existing
pinned transport. Redis and PostgreSQL retry before the fixed probe runs. HTTP
retries are restricted to GET and HEAD. The provider transport's admission,
concurrency and rate limits still apply. The cache keeps stale reuse disabled.


### Draft secret and group verification

Verification through the Settings API uses separate administrative authority
from Health Check consumption. Draft external reads require an unrestricted
human administrator with secret-use authority and an existing provider.
Core revalidates identity, scope, provider revision and the guarded provider
connection before returning an outcome. Saved local reads and application
provider credentials retain the native HTTPS requirement. Draft inputs and
resolved values stay request-local. Results use a fixed mask for opaque
values and a closed diagnostic vocabulary. Groups receive value-free
mapping results. Verification is limited to four concurrent requests per
Core process with a 30-second request deadline and the existing provider
budgets. Repeated aliases share a single verification in the selected
environment. Verification leaves TTL entries and their absolute expiry untouched.

Migration 052 retains existing scalar scopes and the exact group-to-secret
relationship of existing bindings. Multiple-environment local envelopes
authenticate the canonical scope set. Runtime checks the resolved execution
environment against the secret, group, and provider before consumption.
A saved binding constrains the selected mapping to its exact group and secret.
Dependency checks block scope changes that would invalidate existing authority.
A bounded admitted operation can still complete during a concurrent revocation.
Provider credential rotation and denial behavior require verification against
each deployment's actual provider and Network policies.


#### Acknowledged Agent configuration and queued execution

A downloaded revision is not evidence of durable application. Core accepts a
schema 1 acknowledgment for an issued, unexpired grant from the grant's Agent.
Core records the individual monitor revisions atomically. Before claim and
start, Core rechecks the saved assignment, environment, revision and applicable
network authorization. Agent validates the job against its persisted snapshot
and still enforces the operator deployment ceiling in the shared executor.

A stolen Agent credential can impersonate that Agent until revocation.
Disconnected Agents may use their last valid grant until it expires. An already
started operation is bounded by its local deadline. A lost start response or
interrupted local run can leave a request expired without a result. Recovery
does not replay an uncertain run. Central and local retention preserve result
retransmission deduplication within the supported delivery window.

## Synchronized Agent network policy

A Core administrator can authorize credentialless, assigned operations within
an operator-enabled deployment boundary. The operator retains the local file,
the independent ceilings and workload egress controls. A Core policy update
cannot enlarge those limits. Existing exact definitions retain their checks
and address pins until the operator replaces them.

The authenticated polling response binds the Agent identity, policy revision,
monitor definitions, local policy digest and a short expiry. The Agent
persists the revision atomically with its schedules, acknowledges application
and rejects jobs whose monitor and policy revisions differ. A previous valid
revision expires after the configured authorization window, at most five
minutes. Immediate revocation while disconnected remains unavailable. SQLite
and the local request handoff are trusted only within their existing protected
deployment account. Their digest is a consistency and freshness check.

Core and Agent enforce Deny precedence, protected addresses and all-answer
validation through the same evaluator. Core does static matching for
Agent-hosted targets. The Agent queries the absolute name through its local
resolver, pins the dial and checks the connected peer. HTTP redirects remain
disabled in the guarded health transport. HTTP methods and canonical routes
belong to the connection context. Ambiguous routes fail closed against scoped
Deny rules. Centrally managed operations remain credentialless.

Migration 059 preserves rule documents and changes their storage column so a
previous binary cannot silently ignore the extended Deny dimensions. Recover
a matching data backup for any rollback across the migration.
