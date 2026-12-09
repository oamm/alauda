# Secret groups and status composition contract

Secret definitions belong to a provider. New group references have stable IDs and
aliases, paths and keys, without consumer scope. Existing references migrate one
per group and retain their original environment, destination and approval.
Bindings remain the authority for exact consumer/service/environment/operation/
destination/source/TLS use; changing security relevant inputs invalidates stamps.
Global human security administrators manage groups and perform independent
retrieval tests. Suffix disclosure is opt-in, server masked and never persisted.

Settings APIs add secret-groups CRUD (complete group, optimistic revision) and
POST /secret-groups/{id}/test with environmentId, optional referenceIds and
showSuffix. Existing binding APIs retain their fields and add groupId and a
server-derived destination for reusable references. Existing references routes
remain compatible for legacy consumers. No full value is serialized.

Status composition extends the existing public-service-status settings document.
Ordered groups contain ordered components (stable service/environment identity,
explicit check IDs, display name, internal/public visibility). Explicit published
environment IDs and approved public labels gate anonymous output in addition to
existing check publication approval. New components default internal. Atomic
settings revision protects the full layout. Existing aggregation and sanitized
anonymous DTOs are reused; internal all-monitored is authenticated and never a
public fallback. Draft previews are admin-only and do not publish state.

## Upgrade and compatibility
Back up the database and credential custody key through the existing deployment procedure. Upgrade every Core replica and Web together before enabling the new composition. Migration 044 is additive and runs within the existing SQLite/PostgreSQL migration journal. It creates one group per legacy reference, retaining IDs, paths, keys, environment/consumer restrictions and approvals. There is no automatic credential merging or new credential grant. Invalid legacy display names receive the local alias value; original names and consumption approvals remain intact.
The existing application_settings public-service-status document receives ordered groups and publishedEnvironments during startup (also guarded on reads). Null groups denotes an unmigrated document; an explicitly empty array never reimports checks. Existing per-check visibility, names and approved category labels seed the layout. For conflicting presentations of the same service/environment, only the first approved public subset is retained; other checks remain monitored and available in the internal all-monitored view. Review these components before publishing. Multiple public environments require explicit public labels; ambiguous imported environments fail closed until reviewed.
After upgrade, review migrated groups. Legacy definitions keep their original consumer boundary and do not become reusable merely by being grouped. To reuse a definition across environments, create an explicit new reusable reference, select its group in the health check and authorize the exact binding with a global human administrator. Do not manually edit reference or binding JSON.
Native TLS and working existing credential custody enable reusable authenticated Core checks. The prior development-resolution option still controls the legacy adapter; it is not required for new reusable groups. Existing supported operations remain Redis AUTH/PING, PostgreSQL SELECT 1, and HTTPS GET with Bearer, Basic or X-API-Key. Agents do not receive secret values.
Rollback requires a matching pre-upgrade database/build backup. An older binary cannot enforce the new composition restrictions; disable anonymous publication before any downgrade rather than relying on it to understand new settings. Do not delete volumes or regenerate custody keys.

## APIs and limits
- GET/POST /api/v1/settings/secret-groups; PUT/DELETE /{id}. Writes replace the complete definition collection at its optimistic revision. Stable reference IDs survive alias changes.
- POST /api/v1/settings/secret-groups/{id}/test tests saved definitions. POST /secret-groups/test accepts the same verification input plus group for unsaved definitions. Verification never saves the draft. Both support environmentId, referenceIds and showSuffix.
- Existing /secret-bindings/choices and /secret-bindings/{checkId} project eligible group references and bind the target derived by Core. Reusable binding mutations and draft consumption require a global human administrator; monitoring edit/use permissions alone do not grant arbitrary group consumption.
- Existing /settings/service-status GET/PUT atomically store ordered groups, components and publishedEnvironments at revision. Optional transient checkApprovals bind explicit publication intent to check/status revisions; they are applied in that same transaction and never persisted as standing authority. Each component supplies id, serviceId, environmentId, displayName, checkIds and internal/public visibility.
- GET /settings/service-status/catalog returns authorized check metadata, public approval state, and the status and check revisions used by a publication request. POST /settings/service-status/preview accepts settings plus public and never publishes the draft. Public responses use the same allowlisted projection as /public/service-status.
- /health/service-status accepts layout=configured or layout=all; omitted layout falls back to all monitored checks when the composition is empty. Public output never falls back.
Collections are bounded: 256 references/group; 100 presentation groups, 250 components and 250 selected checks/layout. Collection bodies are limited to 512 KiB; unrelated administrative requests retain their existing smaller budgets. Operations and responses never include complete retrieved values.

## Security and revocation
Alias-only edits preserve definition identity. Provider revisions, reference location/enabled changes, destination, environment, protocol, operation, source, and check configuration changes invalidate or revalidate the binding. Group/provider disabling blocks subsequent reads. Active operations recheck the registered target, binding, definitions and effective network snapshot before retrieval and before credential use; already transmitted protocol bytes cannot be recalled.
Independent verification reads only mapped provider environments, never a browser-selected fallback. A fixed mask is always returned on success. The optional suffix is limited to four safe ASCII characters for values at least twelve characters long; short, structured, URL, PEM and non-ASCII values remain fully masked. No previews or values are persisted. Verification metadata is intentionally session-only; the page does not fabricate a verified-reference count.
Public components require approved environments and every selected check's current public approval. Revoking any selected approval hides the whole public component; it cannot leak through its aggregate or history. Public responses are no-store, and check publication changes advance the shared settings revision. Disabled/unknown/missing evidence never produces a synthetic operational result. Composition removal never deletes monitoring data.

Selecting Public and applying the component stages checkApprovals for the selected checks using their catalog revisions. Applying or previewing the draft leaves stored check visibility intact. Save commits the approvals, composition, environments and audit events in the same transaction. Pending approvals appear as Unknown with no pre-publication history in draft public previews; full values or internal diagnostics are never projected.

Selected-check aggregation preserves the existing affects-overall-status flags as well as historical evidence. A component contributes to the overall status when at least one selected check already contributes; composition editing does not rewrite those check settings.

## Consolidation investigation (2026-12-08)

Redis selection failed when the form initialized both legacy `tls=true` and
`tlsMode=verify-full` from the provider catalog. `ValidateConfiguration` rejects
that ambiguous pair at `tlsMode`. The form now sends only the current TLS field.
Choices return its specific structured validation evidence. Reusable choices use
mapped/enabled references with the existing human-administrator restriction;
listing transport metadata is separate from binding/execution authorization.
The same group and arbitrary aliases are reusable across Redis, HTTPS and
PostgreSQL. Unsupported protocols gain no authentication capability.

The modal retains its configuration/diagnostics columns. Authentication mode and
group stay aligned, legacy approvals have a separate mode, and the group summary
shows provider, mapping and reference count without asserting verification.
Changes preserve eligible group/reference identity and clear an incompatible
username. Optional `groupCount` and `enabledReferenceCount` fields on the existing
choices response distinguish unconfigured/disabled references from ineligible
mappings; these counts are returned only to unrestricted human administrators.
Loading failures remain separate and appear above the fixed footer.

Discovery already used registry joins and LEFT JOIN health projection. There was
no health-check prerequisite to remove. Unknown or disabled monitoring remains
eligible for `usable`/`all`; explicit `healthy` requires fresh Healthy evidence.
No discovery route, request field, environment alias, database schema, or default
health policy changed. Environment lookup uses the exact registered key, not its
display name or UUID. Outbound check policy is not used to resolve metadata.

`TestDiscoveryDotNetSDK` runs a supplied SDK project against a real loopback Core
API and disposable SQLite database. Set `ALAUDA_TEST_SDK_PROJECT` to the project's
absolute `.csproj` path and run `go test -v ./internal/api -run TestDiscoveryDotNetSDK
-count=1`. It resolves Redis in `staging` and another unmonitored TCP endpoint,
checks optional consumer attribution and preserves healthy-only/environment
isolation. Both current Lynx source (`e5bec0c16f2aa4f186e848727228ac991779ea89`)
and pre-transport-refactor source (`f79f7150515b13c9e9f3a2aafcfbd28ff62a9dad`)
passed. Historical `DiscoveryOperations.ResolveAsync` uses the same route and
query parameters. Its separate legacy `GetServiceAsync` used a removed route;
that is not the operation in the reported stack and was not reinstated.

The reported production HTTP 400 is **not attributed**. The exact deployed SDK
package/server versions, request and response were not supplied. Local requests
reproduce 400 at `publicContractAPI.discovery` for a missing environment or an
unsupported `health` value. `Staging` against the key `stg` returns 404, not 400.
Neither missing monitoring nor the transport refactor explains the incident in
the tested revisions. Do not require a consumer upgrade on that evidence.
Read responses now receive the existing UUID correlation header; the SDK retains
an allowlist of safe discovery details and validation messages, and still drops
untrusted response text. No deterministic 400 retry was added.

Verification: all Go packages passed; API/health/storage/auth/httpaccess race
suites passed. Redis integration fixtures passed group selection, arbitrary
aliases, password-only and ACL AUTH/PING/PONG, draft and persisted runs, revocation
and no-secret diagnostics. The monitor fixture also completed authenticated
PING/PONG through the shared executor. Discovery passed unmonitored, never-run,
missing-credential, disabled-monitoring and explicit health policy cases.
Frontend: 344 tests passed, production build passed. All 122 SDK tests passed in a subprocess with inherited `ALAUDA_*` settings
removed. An earlier run's cleartext-warning assertion failure was traced to
legacy environment overrides replacing the fixture address. Only the test
subprocess environment was isolated; the user's environment and SDK override
contract were preserved. No TLS or HTTP policy was relaxed. A concurrent Go run hit two Windows temporary-directory
cleanup failures in server tests; the complete suite passed on rerun.

Release preparation reran 356 UI tests and 122 SDK tests. Current SDK source
(`8b3058e4`) and the historical checkout passed the real API fixture. The
PostgreSQL lifecycle matrix and production-image CLI upgrade smoke passed for
SQLite/PostgreSQL over HTTP and verified HTTPS. A real controlled provider/Redis
browser fixture passed authenticated manual and scheduled execution and 21
responsive/theme dialog checks. It found and corrected an authenticated-editor
initialization-order crash, now covered for Redis, HTTPS and PostgreSQL.

Remaining evidence: the actual deployed failing SDK and API request. The SDK
fixture uses loopback HTTP; the existing SDK transport tests
exercise TLS and redirect rejection. A local historical revision is not proof of
the production binary's identity. Postman's installed CLI lacks `status`, so
organization-wide Context Graph/consumer lookup was not established; local Git
history and the accessible Lynx discovery adapter supplied compatibility context.
