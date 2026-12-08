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
- GET /settings/service-status/catalog returns authorized check metadata and public approval state. POST /settings/service-status/preview accepts settings plus public and never publishes the draft. Public responses use the same allowlisted projection as /public/service-status.
- /health/service-status accepts layout=configured or layout=all; omitted layout falls back to all monitored checks when the composition is empty. Public output never falls back.
Collections are bounded: 256 references/group; 100 presentation groups, 250 components and 250 selected checks/layout. Collection bodies are limited to 512 KiB; unrelated administrative requests retain their existing smaller budgets. Operations and responses never include complete retrieved values.

## Security and revocation
Alias-only edits preserve definition identity. Provider revisions, reference location/enabled changes, destination, environment, protocol, operation, source, and check configuration changes invalidate or revalidate the binding. Group/provider disabling blocks subsequent reads. Active operations recheck the registered target, binding, definitions and effective network snapshot before retrieval and before credential use; already transmitted protocol bytes cannot be recalled.
Independent verification reads only mapped provider environments, never a browser-selected fallback. A fixed mask is always returned on success. The optional suffix is limited to four safe ASCII characters for values at least twelve characters long; short, structured, URL, PEM and non-ASCII values remain fully masked. No previews or values are persisted. Verification metadata is intentionally session-only; the page does not fabricate a verified-reference count.
Public components require approved environments and every selected check's current public approval. Revoking any selected approval hides the whole public component; it cannot leak through its aggregate or history. Public responses are no-store, and check publication changes advance the shared settings revision. Disabled/unknown/missing evidence never produces a synthetic operational result. Composition removal never deletes monitoring data.

Publication approval requested from the composition editor is staged as checkApprovals with explicit check/status revisions. Previewing, applying a component to the draft, or discarding a draft never changes stored check visibility. Save commits those approvals, composition, environments and audit events in the same transaction. Pending approvals appear as Unknown with no pre-publication history in draft public previews; full values or internal diagnostics are never projected.

Selected-check aggregation preserves the existing affects-overall-status flags as well as historical evidence. A component contributes to the overall status when at least one selected check already contributes; composition editing does not rewrite those check settings.
