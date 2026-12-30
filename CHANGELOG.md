# Alauda changelog

## [0.18.21](docs/releases/v0.18.21.md) (2026-12-29)

- Keep the Services catalog available when the endpoint API returns numeric or unspecified endpoint kinds.
- Display recognized endpoint kinds by name and preserve the numeric value for unfamiliar kinds.

## [0.18.20](docs/releases/v0.18.20.md) (2026-12-24)

- Register and discover RabbitMQ endpoints as AMQP or AMQPS through the Web Console, API, and CLI.
- Suggest port 5671 for the RabbitMQ handshake when TLS is enabled and port 5672 for plaintext AMQP.
- Return scheme-specific discovery values with the configured host and port.
- Update the frontend test and build dependencies `parse5` and `semver` to patched versions.

## [0.18.19](docs/releases/v0.18.19.md) (2026-12-20)

- Reuse PostgreSQL connections across request bursts to reduce discovery latency.
- Reduce repeated credential metadata writes, share event readers across equivalent authorized streams, and defer console loading until a screen needs it.
- Dispatch health checks closer to their configured intervals and reduce idle Agent and maintenance database work.
- Add protected performance counters and migration 062 for durable event stream positions.

## [0.18.18](docs/releases/v0.18.18.md) (2026-12-20)

- Limit discovery health lookups to the requested service and environment.
- Use the existing ordered health-result index to read recent monitoring evidence efficiently while preserving environment, measurement, and freshness checks.

## [0.18.17](docs/releases/v0.18.17.md) (2026-12-20)

- Place Environments and membership information in the left column of the shared Add and Edit instance form.
- Open endpoint editing in a separate dialog and apply pending endpoint changes with the instance save.
- Compact the registered instance details header, environment and monitoring summary, and endpoint table.
- Initialize existing primary assignments through migration 061 only for enabled singleton registrations in each service and environment. Preserve all existing assignments.

## [0.18.16](docs/releases/v0.18.16.md) (2026-12-20)

- Use a wider responsive dialog and a full-width table with inline endpoint editing for instance creation and administration.
- Save primary instance settings across all selected environments in one transaction. Preserve mixed assignments on unrelated edits.
- Rename instances in place while preserving endpoint and monitor associations.

## [0.18.15](docs/releases/v0.18.15.md) (2026-12-20)

- Assign a primary instance per service and environment through the existing instance editor or registration API.
- Resolve an exact named instance or use the assigned primary, then select its preferred eligible endpoint.
- Reject unavailable primary instances without silently switching to another instance. Keep eligible alternatives visible in discovery lists.
- Preserve registrations, endpoints, and environment memberships through migration 060. Existing instances start without a primary assignment.

## [0.18.14](docs/releases/v0.18.14.md) (2026-12-20)

- Show registered endpoint names in instance details, monitor configuration, and endpoint selectors.
- Rename endpoints in place with inline validation for duplicate names within an instance.
- Preserve endpoint identity, enabled and primary settings, inherited monitor bindings, and execution history during a rename.

## [0.18.13](docs/releases/v0.18.13.md) (2026-12-10)

- Build Core and Agent with Go 1.26.12 to address the current standard-library security advisories.
- Reuse Network Policies across destinations, protocols, environments, and Agent execution sources.
- Synchronize applicable policies through the existing Agent schedule and SQLite state while preserving deployment ceilings.
- Add authorization guidance to Health Checks and policy revision evidence to Agent administration.
- Rehearse migration 059 while preserving rule documents, identities, assignments, and execution requests.

## [0.18.12](docs/releases/v0.18.12.md) (2026-12-10)

- Show which saved monitor revisions an Agent has acknowledged after applying them to SQLite.
- Request asynchronous execution of synchronized Agent monitors and inspect progress, cancellation, and runtime evidence in Execution Queue.
- Preserve Agent identity, monitor assignments, authorization grants, and execution evidence through migration 058.
- Explain when an exact deployment policy permits TCP and excludes HTTP on the same destination.

## [0.18.11](docs/releases/v0.18.11.md) (2026-12-10)

- Opt in to explicitly listed RFC6598 shared IPv4 sources on the registry-only HTTP listener. Existing policies default to private-only mode.
- Inspect and update trusted HTTP source networks through the administration screen, API, and CLI. The validation endpoint normalizes CIDRs and returns their classifications.
- Verify that transport policy survives PostgreSQL upgrades and that the shipped CLI enforces opt-in, confirmation, and source classification.

## [0.18.10](docs/releases/v0.18.10.md) (2026-12-10)

- Keep eligible Agents selectable across HTTP, HTTPS, TCP, and TLS Health Checks, including Agents with existing assignments.
- Synchronize assigned monitors over outbound HTTPS and run scheduled checks locally within expiring authorization grants.
- Preserve pending results across Agent restarts in SQLite and deduplicate retries while retaining original measurement times.
- Show configuration and result delivery status in Agent details and the CLI. Migrations 056 and 057 preserve persisted identities and monitor assignments.

## [0.18.9](docs/releases/v0.18.9.md) (2026-12-10)

- Select and change Core or an eligible Agent when creating or editing Health Checks. Save valid assignments while Agents are offline.
- Run credentialless HTTP and HTTPS status checks through Agents. Test drafts through the installed local definition without changing the saved monitor, schedule, or history.
- Distinguish requested executors, measured runtime evidence, and failures that prevented execution. Use operator-approved DNS expansions for pinned relative Agent hostnames.
- Apply migrations 054 and 055 with PostgreSQL upgrade preservation checks for Health Check targets, credential bindings, and Agent identities and assignments.

## [0.18.8](docs/releases/v0.18.8.md) (2026-12-10)

- Preserve DNS and address-validation evidence for assigned Agent hostname checks. Report the actual TCP or TLS result when a pinned hostname resolves successfully.

## [0.18.7](docs/releases/v0.18.7.md) (2026-12-10)

- Explain Agent readiness and authentication failures. Keep persisted credentials available for explicit recovery and refresh the pod hostname on authenticated heartbeats.
- Run saved TCP and TLS diagnostics through the assigned Agent. Support executor-local DNS for hostnames with an operator-installed address pin.
- Keep dialog close buttons clickable when a picker overlaps the header.
- Apply migration 053 and verify Agent identity and environment grant preservation during PostgreSQL upgrades from 0.18.6.

## [0.18.6](docs/releases/v0.18.6.md) (2026-12-09)

- Restore saved and draft secret verification with fresh provider reads and masked results. Add per-alias verification for Secret Groups.
- Support explicit multi-environment scopes and stable mapping IDs for reusable secrets and groups.
- Restore inline Health Check credentials and distinguish registered secrets from group aliases. Reuse searchable selectors in the credential and group editors.
- Add API and CLI support for verifying drafts and saved configurations. Migration 052 preserves existing scopes, encrypted values, and bindings.
- Rehearse migration 052 in the standalone PostgreSQL updater and verify preservation of existing scopes, mappings, and credentials.

The `v0.18.5` tag was created on 2026-12-09. Its publication checks failed, so the fixes ship in `v0.18.6`.

## [0.18.4](docs/releases/v0.18.4.md) (2026-12-09)

- Anchor the Service Status history popover to the selected interval, including at viewport edges and in fullscreen.

## [0.18.3](docs/releases/v0.18.3.md) (2026-12-09)

- Prevent PostgreSQL JIT compilation from consuming the Service Status request deadline. The history query disables JIT only for its own read-only transaction.

## [0.18.2](docs/releases/v0.18.2.md) (2026-12-09)

- Fix Service Status timeouts on PostgreSQL by resolving current monitoring evidence once per monitor and bounding history reads by the snapshot time. Availability rules and stored history are unchanged.

## [0.18.1](docs/releases/v0.18.1.md) (2026-12-09)

- Reuse authorized external secrets through a bounded Core memory cache. Configure absolute TTL globally or per secret, invalidate cached values, and test providers directly from Secrets or the CLI.
- Register a service instance in several environments while keeping one instance ID, endpoint configuration, and monitoring history. Checks retain their own execution environment and access rules.
- Summarize Health Results across all filtered pages and show the canonical execution outcomes in the table.
- Classify Service Status history from retained evidence. Distinguish inconclusive checks, missing data, confirmed failures, and stale observations. Inspect the evidence for an interval from the administrative timeline.
- Publish simplified availability history and keep operational diagnostics in the authenticated view.

Migrations 050 and 051 initialize the cache policy, backfill existing instance memberships, and preserve the original execution environment of registered health checks.

## [0.18.0](docs/releases/v0.18.0.md) (2026-12-09)

- Make Monitors the default Health view. Inspect registered and standalone checks in a shared detail view with hourly history and scoped execution results.
- Separate registered instance coverage from monitor health. Show network policy and credential-resolution failures separately from target health.
- Register encrypted local secrets and reusable external references. Compose secret groups from registered secrets and map health check authentication fields to individual secrets or group aliases.
- Refine the Dashboard with reconciled service health counts, monitoring coverage, observed availability, categories, incidents, and recent activity.
- Consolidate duplicate creation actions and align shared forms, menus, and empty states.

Migration 049 preserves existing secret references, groups, provider configurations, and health check bindings. Review the upgrade instructions before replacing Core.

## [0.17.0](docs/releases/v0.17.0.md) (2026-12-09)

- Add the service technology catalog and fixed Core operations for NATS, SMTP, Kafka, RabbitMQ, ClickHouse, Elasticsearch, OpenSearch, and MinIO.
- Add controlled DNS destination validation to the Network Policy Evaluator. Separate static policy matches, resolved-address authorization, and connectivity evidence.
- Stage explicit public status component and representative-check approvals together through the existing configuration save.
- Fix wheel scrolling in modal dropdowns and consolidate grouped, searchable, and multiple-selection controls.
- Add a standalone production updater with encrypted backups, isolated PostgreSQL restore rehearsal, and verified HTTPS readiness checks.

## [0.16.3](docs/releases/v0.16.3.md) (2026-12-08)

- Fix the Markdown formatting in the CLI and storage guides that blocked publication of 0.16.2.
- Publish the monitoring changes and migration fix staged in 0.16.1 and 0.16.2.

## [0.16.2](docs/releases/v0.16.2.md) (2026-12-08)

- Serialize the Service Status default-range migration so concurrent Core startups apply migration 047 exactly once on PostgreSQL and SQLite.
- Stage the Health Check, Network evaluation, and Service Status changes from 0.16.1. The formatting gate stopped publication of 0.16.2. Both tags are retained.

## [0.16.1](docs/releases/v0.16.1.md) (2026-12-08)

- Run Health Checks against standalone endpoints or registered instances through the same scheduler, Network policy, credential resolver, and executor. Reassociation preserves check history and requires fresh credential bindings.
- Respect the configured monitored-service transport regardless of credential source. Keep deployment TLS requirements, verified management channels, and explicit warnings for plaintext or unverified TLS.
- Evaluate unsaved Network policies without DNS or connections. Report definitive denials and address-dependent outcomes, and export the evaluated snapshot as a text report.
- Unify internal and public Service Status calculation. Add sub-hourly history, separate Unknown from No data, and support explicit publication of standalone checks.
- Apply migrations 047 and 048 to preserve existing status range preferences, Registry associations, encrypted credentials, and monitoring history.

Review the upgrade instructions before replacing Core. Existing Registry resources with attached checks require reassociation or explicit check removal before deletion.

## [0.16.0](docs/releases/v0.16.0.md) (2026-12-08)

- Use protocol-specific health operations with explicit TLS modes and bounded HTTP status, text, and JSON assertions.
- Manage encrypted direct credentials and Secret Provider bindings through the existing Core credential runtime. Use the same check configuration and diagnostics in the Web Console and CLI.
- Consolidate outbound authorization around centralized Allow and Deny rules while preserving protected destinations, deployment boundaries, and installed executor limits.
- Migrate saved health checks and their valid credential bindings. Preserve historical evidence and pause checks that require an explicit transport or authentication decision.
- Report startup failures in the Windows launcher with the Core exit code and actionable Network migration guidance.

Review the upgrade notes before replacing a running Core. Remove the retired Network mode selector and resolve incompatible legacy rules on the previous release. The Agent wire protocol remains at version 1.

## [0.15.0](docs/releases/v0.15.0.md) (2026-12-08)

- Consolidate outbound scope derivation, rule predicates, transport-floor diagnostics and complete DNS-address validation through the existing health executor; preserve independent identity, credential, deployment and executor boundaries.
- Derive saved Health Check evaluation context on the server. Keep Redis over TLS as Redis and report protocol, port and scope mismatches with candidate-rule diagnostics.
- Separate static matching, pending runtime authorization and untested connectivity; share stable reasons, policy revisions and recommended resolutions across API, CLI and Web diagnostics.
- Add authenticated, read-only `alauda security network-policies configuration`, `list` and `evaluate` commands that delegate to the existing API.
- Refine the two-column evaluator and editor with independent result scrolling, compact controls, stale-result handling and an optional accessible UTC DateTime Picker.
- Add shared authorization vectors, differential matching tests, Core/local executor conformance, Linux Agent coverage, architecture delegation checks and production-image distribution validation.

No new database migration or authorization subsystem. Existing hostname rules are not silently broadened: review legacy wildcard execution sources explicitly. Exact hostname eligibility still requires mandatory runtime validation. Local deployment builds are identified as local; public publication and Agent packages use the existing protected release workflow. Live Redis credential validity is not established by the isolated regressions.

## [0.14.0](docs/releases/v0.14.0.md) (2026-12-08)

- Consolidate protocol-independent Secret Group choices and explicit Redis credential mappings; preserve the shared authenticated AUTH/PING/PONG executor.
- Correct ambiguous Redis TLS form defaults, actionable validation feedback and neutral unmonitored status presentation.
- Preserve discovery without Health Checks, exact environment keys and explicit healthy-only filtering; add current and historical SDK integration coverage and correlation diagnostics.
- Complete reviewed environment deletion and atomic deployment reassignment with preserved identifiers, retained history, dependency diagnostics and explicit confirmation.
- Add production-image CLI smoke validation for SQLite/PostgreSQL, HTTP/verified HTTPS, Network Policies, lifecycle, upgrades and persistence; run it before image publication.

No new schema migration. Upgrade all Core replicas together before using reassignment. Back up the database, Core data and custody/certificate material. The old identifier-only environment deletion RPC now returns failed_precondition; use the reviewed UI or CLI workflow. Discovery contracts and Agent protocol 1 remain unchanged. See the release notes for validation scope and the unresolved production HTTP 400 evidence.

## [0.13.0](docs/releases/v0.13.0.md) (2026-12-08)

- Add runtime-configurable, private-source HTTP registry API compatibility alongside HTTPS, with atomic persistence, immediate per-request revocation, explicit route isolation and auditable administration.
- Introduce reusable Secret groups and masked retrieval verification, with explicit destination-bound credential mappings for supported authenticated Core health checks.
- Add status-page composition, representative check selection, custom presentation groups, ordering and explicit internal/public publication controls.
- Correct runtime-managed network authorization so legacy bootstrap CIDRs do not act as an unintended second deployment ceiling.
- Refine related administration layouts, persistent errors, responsive behavior and light/dark presentation.

Back up the database, Core data and certificate/custody material before upgrading. Migration 044 preserves existing reference identities and consumption restrictions. Existing HTTPS ports and Agent configuration remain unchanged. HTTP compatibility is disabled by default; operators must explicitly provision its separate listener and authorize private clients.

## [0.12.0](docs/releases/v0.12.0.md) (2026-12-07)

- Add opt-in runtime management of eligible networks and explicitly authorized public hostnames, preserving legacy deployment restrictions until an operator transitions.
- Consolidate Agent deletion, enrollment connection metadata and explicit multi-environment assignments.
- Refine network policy dialogs, persistent modal feedback and Secret provider authorization diagnostics.
- Separate product versions from technical build metadata and add a compact sidebar build-information popover.
- Serialize release publication and consolidate validation, artifact verification and stable-tag promotion.

Back up the database, persistent Core data, certificates and deployment configuration before upgrading. Migrations 042 and 043 preserve existing Agent identities and network policy restrictions. Runtime network migration remains an explicit operator action.

## [0.11.1](docs/releases/v0.11.1.md) (2026-12-07)

- Rebuild the v0.11.0 application under the v0.11.1 version tag. Application behavior and database schema are unchanged.

## [0.11.0](docs/releases/v0.11.0.md) (2026-12-07)

- Refine network policy administration and expose effective deployment boundaries.
- Add structured transport activation diagnostics and runtime listener transitions.
- Consolidate Infisical providers around explicit environment mappings and keep internal Core settings read-only.

## [0.10.0](docs/releases/v0.10.0.md) (2026-12-07)

- Add external TLS termination with an explicit public HTTPS origin and trusted proxy addresses. HTTP listener modes preserve existing certificate material.
- Keep managed certificate activation and rollback on Core with a 180-second confirmation window, fresh-handshake verification, and recovery after an unconfirmed restart.
- Add copy-ready Agent join commands, secure stdin and interactive alternatives, and enrollment progress based on authenticated heartbeats.
- Add permanent Agent deletion with credential revocation, lease cancellation, preserved history, and explicit reassignment for affected checks.
- Separate Agent lifecycle filters from connectivity and readiness. The display-name migration preserves the enrollment name used by existing Agents during renewal.

Back up the registry and managed TLS state before upgrading. Apply migration 040 on Core and upgrade all replicas before using Agent deletion. Agent protocol 1 is unchanged.

## [0.9.0](docs/releases/v0.9.0.md) (2026-12-06)

### Added

- Managed Core HTTPS with a persistent private server CA, DNS and IP SANs, automatic leaf renewal, and verified container readiness.
- **Settings → TLS & Certificates** shows the active Core and browser transports, certificate health, and renewal details. Authorized administrators can export the public CA and renew the managed leaf.

### Improved

- Consolidate light and dark theme tokens, compact form controls, status indicators, and chart colors across the Web Console.
- Support HTTP, managed TLS, and operator-provided certificates in the development launchers. Verify readiness before opening the browser and report when another process owns the port.

### Upgrade notes

- Existing listeners retain their previous HTTP or manual TLS behavior. Opt in to managed TLS and persist `/data` before recreating a standalone container, including when Core uses PostgreSQL.
- Distribute the public server CA through an authenticated channel before browsers, API clients, or Agents connect. Agent client certificate issuance uses its own CA and custody key.
- Managed TLS adds no database migration. Upgrades from earlier releases still apply the intervening registry migrations. Back up and test restoration before upgrading.

## [0.8.3](docs/releases/v0.8.3.md) (2026-12-06)

- Trigger the release and container publishing workflow only on version tag pushes, eliminating the duplicate run when the release commit reaches `main`.

## [0.8.2](docs/releases/v0.8.2.md) (2026-12-06)

- Publish `install.sh` and its Sigstore bundle as public release assets.
- Download Agent packages over HTTPS and verify them with Cosign without requiring GitHub CLI or a GitHub login.
- Test installation from the public downloads in the protected release workflow.

## [0.8.1](docs/releases/v0.8.1.md) (2026-12-06)

- Build and validate Linux AMD64 and ARM64 Agent bundles from the product release tag. Publish the versioned Agent, companion executor, installation scripts and attested checksums with the Core release.
- Add a manual Agent upgrade path that preserves local policy and enrollment and restores compatible service files on startup failure.
- Publish Agent assets from the protected product tag workflow alongside the versioned Core image.

The protected v0.8.0 tag was retained after its release job stopped at the annotated-tag check. No GitHub release or versioned image was published for it.

## [0.7.0](docs/releases/v0.7.0.md) (2026-12-06)

### Highlights

- Separate service exploration from operational details and add internal and optional public Service Status views.
- Add certificate enrollment and renewal for distributed agents while preserving existing individual credentials.

### Added

- Agent identity settings, managed and external client certificates, temporary enrollment tokens, and per-request revocation enforcement.
- A deployment-authorized Infisical direct credential workflow with encrypted custody, Universal Auth and Token Auth.
- Independent Core and Web build metadata in General settings.

### Improved

- Share grouped navigation across Settings and Security and give public status configuration its own page.
- Improve agent inventory, relationships, topology, and availability presentation.

### Security

- Verify Core trust before sending agent invitations. Bind client certificate fingerprints and current authorization to agent sessions.
- Apply explicit PostgreSQL storage and monitoring transport modes independently of Infisical and agent HTTPS.
- Keep public status disabled by default with server-side publication approval and an allowlisted response.

### Fixed

- Represent insufficient monitoring coverage separately from failed evidence. Use the browser origin for the public status link.
- Restore frontend linting and report running build identity without optional infrastructure.

### Changed

- Service details and administration use direct, refreshable URLs. Existing service links and registry contracts are preserved.

### Deployment and configuration

- SQLite remains the single-instance default. PostgreSQL deployments explicitly select the provider, connection and TLS mode.
- Standalone containers use persistent storage at /data. The development launcher can opt into Agents with a trusted TLS certificate and key.

### Upgrade notes

- Back up and verify recovery before startup applies migrations 036 and 037. Review the intervening tagged releases when upgrading from v0.2.0.
- Certificate-capable agents require the updated Agent build and managed CA custody requires a separately provisioned key.

### Known limitations

- Distributed checks are limited to credentialless TCP and TLS. External renewal and managed CA retirement follow the documented operator procedures.
- Public history reports check success and data coverage. Published historical evidence begins at approval.

## [0.6.1](docs/releases/v0.6.1.md) (2026-12-05)

### Fixed

- Apply Alpine security updates when building the Core image, including patched BusyBox and OpenSSL packages.
- Cover Linux agent lease validation, sanitized executor evidence, and control-channel failures. Verify file URI persistence and read-only SQLite connections.

## [0.6.0](docs/releases/v0.6.0.md) (2026-12-05)

### Added

- Network policy administration, policy evaluation, security audit history, and bounded retention jobs.
- Health evidence that distinguishes reachability, protocol availability, operational health, and check outcome.
- Scoped application-reported health and an independent executor for fixed TCP and TLS checks.
- Optional Agent v0.1 for credentialless distributed TCP and TLS monitoring, with individual enrollment and revocation.
- Development-only secret provider integration with destination-bound credential references.

### Changed

- SQLite is the default for the server, local development, and base Compose. PostgreSQL deployments select the provider and configure the destination explicitly.
- Registry writer grants, environment authorization, and outbound network ceilings are enforced at their respective boundaries.
- Production PostgreSQL connections require certificate and hostname verification. Security audit retention remains protected.

### Upgrade

- Back up and rehearse the upgrade before applying migrations 031 through 035.
- Review PostgreSQL TLS, writer grants, and deployment network ceilings before starting the new Core. The migration runner applies changes to the selected database.

## [0.5.0](docs/releases/v0.5.0.md) — 2026-12-05

### Added

- Service Cockpit puts discovery totals, top consumers, discovered services, availability, monitoring, and recent activity in a compact Overview.
- Dedicated Relationships and Topology tabs support direct links. Relationships adds server-side search, sorting, pagination, and last-observed filters. Topology keeps the current graph in fullscreen and adds pausable direction animations.
- Health check tests show execution stages, the effective target, policy decisions, network reachability, and protocol results in a fixed diagnostics panel.

### Changed

- Standardize workspace scroll areas, date and time controls, and relative and absolute time ranges in Health Results.
- Keep modal actions visible and protect unsaved changes from accidental dismissal.
- Report observed availability separately from monitoring coverage. A blocked or unexecuted check leaves reachability unverified.

## [0.4.1](docs/releases/v0.4.1.md) — 2026-12-04

### Fixed

- Normalize IPv4-mapped resolver results before matching expected DNS A records on Linux. AAAA record matching retains IPv6 literals.

## [0.4.0](docs/releases/v0.4.0.md) — 2026-12-04

### Added

- Explore observed discovery relationships in an interactive service topology with direction, depth, recency, and external consumer filters.
- Configure protocol-specific health checks, test them before saving, and apply policies at service, environment, or instance scope. Inspect direct and application-reported observations separately.
- Group and filter the Service Explorer by category. Manage custom categories and classify services individually or in bulk.
- Seed 12 protected system categories, classify existing services conservatively, and provide an administrative classification command with a dry-run default.

### Changed

- Apply destination policies, TLS validation, and sanitized diagnostics to health checks. Review `health.allowedNetworks` before upgrading deployments that monitor private targets.
- Use category icons for service identity while preserving the independent health indicators in the console and topology.

## [0.3.0](docs/releases/v0.3.0.md) — 2026-12-04

### Added

- Record successful discovery counts and last discovery timestamps for each service and environment. Filter and sort services by discovery activity.
- Accept optional consumer identity headers on discovery requests. Record first and last observations, relationship counts, and identification coverage without requiring consumer registration.
- Expose paginated incoming and outgoing discovery relationships through environment-scoped administrative endpoints.

### Changed

- Introduce a unified contextual header, a compact Service Explorer, denser entity details, and consistent status indicators across the console.
- Add Discovery Insights and Consumer Insights to Service Overview in both themes.
- Batch discovery and attribution updates with atomic counters, retry receipts, and configurable limits on SQLite and PostgreSQL.

## [0.2.0](docs/releases/v0.2.0.md)

- Added protocol-aware endpoint kinds, the ability to reuse deleted service names, and support for SQLite or PostgreSQL deployments.

## 0.1.0

- Initial tagged release.
