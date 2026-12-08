# Secret groups, authenticated checks and status composition

Implemented in the existing Core/Web codebase. No production deployment, release, tag or credentials change was performed.

## Confirmed causes and resulting behavior

The old reference model combined secret location with a single service/environment, role, operation and destination approval. Authentication controls filtered those exact approved references and the operational objective; the existing production adapter gate also prevented application-managed references from executing. New provider-owned groups define reusable locations without consumer scope. Explicit administrator-approved bindings now supply the registered consumer context. Legacy references keep their original gate and restrictions.

Status queries previously selected only checks whose visibility was internal/public; new checks defaulted hidden. The settings screen could configure appearance/access but had no composition editor. The new shared layout explicitly selects service/environment identities and representative check IDs. Authenticated All monitored services provides a separate fallback. Anonymous output never falls back to registry contents.

## Models and boundaries

- Secret group: stable ID, one provider, name/description, enabled state, revision and creation/modification metadata. References retain stable IDs, aliases, paths, keys and enabled state; aliases are unique within each group.
- Credential binding: existing check ID, credential/optional username reference IDs and revisions, plus a server-derived group and exact service/environment/destination/port/protocol/operation/source context. Configuration and definition stamps prevent retargeting; alias-only edits preserve identity.
- Resolution uses the registered check environment and the provider's explicit mapping. Missing mappings fail closed. Provider credentials retain existing encrypted custody; retrieved values remain transient.
- Group retrieval tests use the existing protected provider client, independently of a consumer. Global human administrators receive only a fixed mask, with optional constrained four-character suffixes. No preview is persisted or audited.
- Status groups/components are ordered arrays in the existing revisioned public-service-status settings document. They reference existing service/environment/check IDs and do not modify registry categories or monitoring records.
- Public output requires environment approval, component public visibility and current per-check publication approval. Its separate allowlisted DTO has no internal IDs, addresses, ports, provider data, bindings or technical diagnostics.
- Publication approvals from the editor are staged. Save applies check approvals, layout, environments and audit events atomically. Draft preview/discard cannot change the public page. Pending approvals show Unknown without invented observations or pre-publication history.

Supported authenticated operations remain Redis AUTH/PING, PostgreSQL SELECT 1, and HTTPS GET with Bearer, Basic or X-API-Key. Username remains optional for Redis. No new authentication protocol, arbitrary interpolation or agent secret delivery was added.

## Persistence, API and migration

Migration [044_secret_groups.sql](../internal/storage/migrations/044_secret_groups.sql) adds groups and reference membership for SQLite and PostgreSQL. Each legacy reference receives its own group; IDs, environment-specific location, destination and approval remain unchanged. Migration journaling and startup document initialization are idempotent. Intentionally empty compositions remain empty.

Existing settings persistence now stores composition, approved environments and labels. Legacy category labels hidden by the old appearance setting are not published during migration. Ambiguous legacy presentations retain a conservative subset and expose migration guidance; multiple public environments require approved labels. Review legacy groups rather than automatically merging or broadening their use.

New APIs cover group collection CRUD, saved/draft retrieval testing, composition catalog and authenticated draft preview. Existing credential binding and status settings APIs are extended. Complete collections use bounded 512 KiB requests and optimistic revisions; unrelated administrative limits remain unchanged. OpenAPI and saved Postman requests are updated.

See [the migration guide](SECRET_GROUPS_STATUS_COMPOSITION.md) for exact routes, limits, transition instructions and rollback. Upgrade all Core replicas and Web together. Rollback needs matching backed-up data/builds or disabled public publication; an older binary cannot enforce the new composition contract.

## Modified components

| Area | Files |
|---|---|
| Definitions, verification and masking | internal/secrets/model.go, binding.go, infisical.go, masking.go |
| Credential execution | internal/health/credential_runtime.go, providers.go |
| Persistence | internal/storage/secret_groups.go, secret_providers.go, status_composition.go, service_status.go, service_status_settings.go, database.go, migration 044 |
| API and authorization | internal/api/secret_groups.go, secret_choices.go, secret_providers.go, health_monitoring.go, service_status.go, administration.go, router.go, openapi.go; internal/auth/administration.go |
| Secret groups and health editor | web/src/components/SecretGroups.tsx, HealthCredentials.tsx, HealthCheckForm.tsx, SecretProviders.tsx, SettingsWorkspace.tsx, AdministrationLayout.tsx and relevant CSS |
| Composition and status views | web/src/components/StatusComposition.tsx, StatusPublication.tsx, ServiceStatus.tsx and relevant CSS |
| Regression coverage | New storage group/composition tests, API draft tests, masking and binding tests; expanded HTTP execution tests; SecretGroups/StatusComposition/HealthCredentials/ServiceStatus UI tests |
| Documentation/contracts | Security architecture, decisions, threats, operations, external-provider guide, OpenAPI and three saved Postman requests |

Existing Dialog/Feedback/Footer, Switch, Select, FormField, Input, ActionMenu, tables, metrics, protected Infisical client, executor, aggregation SQL, audit and revision mechanisms are reused. Presentation uses existing surface, border, accent, semantic status and typography tokens. No UI dependency was added. The previous Secret references UI route redirects to Secret groups; legacy HTTP routes remain compatible.

## Validation evidence

| Check | Result |
|---|---|
| Full Go suite with isolated PostgreSQL 16: go test -p 1 -json -count=1 ./... | Passed: 880 test/subtest pass records; no failures |
| go test -race ./... | Passed against default fixtures; PostgreSQL contracts exercised separately |
| Subsequent affected API/storage/health/secrets tests against PostgreSQL | Passed: 587 test/subtest pass records |
| Subsequent affected package race tests | Passed |
| npm test | Passed: 336 tests in 34 files |
| npm run build; npm run lint | Passed; existing bundle-size advisory remains |
| Postman collection lint | 29 requests, zero errors/warnings; local structural validation |
| Real HTTP API + protected HTTPS provider fixture + TLS Redis protocol fixture | Retrieval, binding, manual AUTH/PING, revocation, no-disclosure assertions and scheduled execution passed |
| Browser end-to-end | Native drag/drop, accessible moves, persisted ordering, atomic draft publication, masked retrieval, authenticated check testing and anonymous sanitization passed |
| Responsive/theme checks | 15 dialog checks across 1920×1080, 1440×900, 1366×768, 1024×768 and 390×844; no page overflow, overlapping footer or nested content scrollers; no page errors |

Two optional environment-dependent tests were skipped: TestLiveMonitoringTransports and TestPostgresTransportAgainstLocalServers (their separate live TLS listener fixtures were not configured). Controlled protected TLS and protocol fixtures did run. Earlier parallel Windows runs encountered temporary SQLite-directory cleanup failures; the complete serialized gate passed without modifying production policy or weakening tests.

Detailed local evidence is in .artifacts/secretstatus-postgres.jsonl, secretstatus-latest-postgres.jsonl, secretstatus-atomic-race.log, secretstatus-frozen-race.log, secretstatus-frozen-web.log, secretstatus-frozen-build.log and secret-status-screenshots/validation.json.

## Screenshots

All images are from the isolated test deployment, not production.

1. [Secret groups](../.artifacts/secret-status-screenshots/01-secret-groups.png)
2. [Create secret group](../.artifacts/secret-status-screenshots/02-create-secret-group.png)
3. [Masked retrieval verification](../.artifacts/secret-status-screenshots/03-secret-retrieval.png)
4. [Authenticated health check](../.artifacts/secret-status-screenshots/04-authenticated-health-check.png)
5. [Status composition designer](../.artifacts/secret-status-screenshots/05-status-composition.png)
6. [Internal Service Status](../.artifacts/secret-status-screenshots/06-internal-service-status.png)
7. [Public status](../.artifacts/secret-status-screenshots/07-public-status.png)

Dark-theme group/editor/composition/public screenshots are in the same directory.

## Intentional changes and remaining limits

Reusable application-managed group bindings intentionally enable protected authenticated Core checks without the legacy development-resolution flag. This does not activate unrestricted legacy profiles. Group/reference creation is independent from consumption authority; network permission alone cannot authorize credential use.

Network policy semantics, runtime-managed network eligibility, optional external ceilings, Deny precedence, protected destinations, DNS rebinding checks, pinned peer validation, TLS verification and agent-local restrictions remain enforced. No credentials are distributed to agents.

Verification state is session-only; the overview shows enabled groups instead of fabricating a verified-reference count. Legacy references are not automatically merged into reusable credential sets. Deployment-profile resolution retains its existing gate. Native TLS and working custody are required for application-managed group execution.

No real Infisical authentication, actual Redis installation or production verification was attempted. The end-to-end provider and Redis protocol peers were controlled TLS fixtures; PostgreSQL persistence used a real isolated server. Public history contains only real fixture observations, with missing data shown as Unknown. Already received public content cannot be recalled from external clients, and already transmitted protocol bytes cannot be revoked.

Pre-existing working-tree changes in docs/NETWORK_AUTHORIZATION.md and internal/health/network_policy.go/runtime_network_test.go were preserved and are outside this task's changes. The Core binary was built successfully with the rebuilt Web assets embedded.
