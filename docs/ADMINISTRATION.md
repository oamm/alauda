# Network administration and data retention

## Outbound policy

Open **Administration / Network**. Network policies contains the rule table and Evaluate policy action. Blocked destinations shows denied attempts. Policy evaluator under Diagnostics explains the current revision. Users, sessions, credentials, application keys and audit records are under Security.

A fresh installation uses Default deny. Configure one scoped destination and port in Network policies, evaluate the saved check, then run the existing connection test. Changing an application rule takes effect on subsequent checks. The read-only deployment and migration diagnostic appears when an older installation or operator boundary requires attention. See [network authorization and migration](NETWORK_AUTHORIZATION.md).

Blocked destinations groups recorded policy denials by normalized host, port, protocol, service, environment, execution source and reason. The details dialog lists individual occurrences and retains their original policy revisions and rule IDs. **Review** opens a separate evaluation of the current policy. Automated checks, saved runs and incident verification contribute when they record a result. Migration `039_network_policy_default.sql` adds the fallback to the existing policy revision row and leaves historical results and rules intact.

## Retention and maintenance

General shows application and build information, storage, listener protocol and log level. **View diagnostics** shows effective internal process values and sources. See [legacy override migration](CONFIGURATION_INVENTORY.md).

| Dataset | Initial retention | Strategy |
| --- | --- | --- |
| Health executions | 30 days on new installations | Aggregate and purge |
| Hourly health aggregates | 90 days | Verify daily coverage and purge |
| Daily health aggregates | 365 days | Purge after hourly coverage is released |
| Application health observations | 30 days after expiry | Purge expired observations |
| Operational events | 90 days | Purge eligible operational resource types |
| Resolved incidents | 365 days | Purge resolved incidents with no alert-attempt reference |
| Security audit | Indefinite | Protected |

A configured `health.resultRetentionHours` seeds the health execution policy once. An existing store with health history and the old implicit default seeds 24 hours. The database becomes authoritative after initialization. The discovery activity and consumer relationship tables store current state. Settings excludes those tables, fresh reported observations, registry entities, open incidents, active alert data and availability history from generic cleanup.

### Change health execution retention to 15 days

1. Go to **Settings / Data retention** and select **Edit policy** for **Health executions**.
2. Enter 15 days and the reason. Use **Preview impact** and inspect the cutoff, eligible records, protected records and pending aggregation. Results over 10,000 sampled records use lower-bound counts. Storage metadata depends on the database engine.
3. Save and confirm the retention reduction. Saving changes the policy and writes an audit entry.
4. Enable automatic cleanup for the dataset and configure the global scheduler in **Settings / Storage & maintenance**. The default schedule is 02:00 UTC daily with at most 5,000 records per batch and 120 seconds per dataset execution.
5. Follow **Cleanup history** for the applied version, cutoff, counts and outcome. For a manual run, preview an enabled policy and confirm the selected dataset. The API requires a preview receipt bound to the actor, policy revision and preview time. Receipts expire after 15 minutes.

Cleanup claims persisted work in a background loop. The schedule row serializes cleanup batches and effective policy changes in SQLite and PostgreSQL. Each batch verifies that the queued policy and scheduler versions are still active. The transaction commits aggregate updates, deletes and progress together. A stopped process releases the transaction lock. Core can resume the job if its duration budget and policy still permit it.

Raw Health Check batches contribute UTC hourly and daily counts for passed, failed, blocked, unknown and cancelled executions. They accumulate validated network latency as a sum and sample count. Policy denials remain blocked observations. The latest result of an active check and results referenced as incident evidence stay in the raw table. Hourly cleanup verifies the corresponding daily aggregate, and daily cleanup protects buckets with remaining hourly data. Rollups support counts and weighted latency. Existing interval-based availability calculations still use raw observation intervals and incident history.

Storage measurements are cached for five minutes per Core. PostgreSQL uses relation statistics and allocated relation sizes. SQLite uses page counts for the database total, bounded row counts and table sizes when its build supports `dbstat`. Deleting rows can free pages for reuse. It may leave database file sizes unchanged.

## Implementation

The React workspaces are `NetworkSecurity.tsx` and `SettingsWorkspace.tsx`. Both use the shared Alauda dialog, drawer, tab and table components. Health Check diagnostics link to the rule editor and evaluator and keep the current check draft open.

Core mounts the administration handlers in `internal/api/administration.go`. The evaluator lives with the Health executors in `internal/health/network_policy.go`. Persistence and the cleanup coordinator live under `internal/storage` and share the existing authorization middleware and audit repository.

## REST contracts

All paths use the `/api/v1` prefix. Global administrative resources require an unscoped credential with the matching capability. The Administrator role grants all capabilities. Environment-restricted credentials cannot act on the global administration surfaces. Lists use `pageSize` (25 by default, maximum 100) and `pageToken`, with `items` and `nextPageToken` in the response when paginated. Requests use JSON and return structured problem details on errors. A stale version produces HTTP 409.

| Method and path | Capability | Contract |
| --- | --- | --- |
| GET `/security/network-policies` | `security.policies.read` | Filter by search, environmentId, source, action, status and origin. `summary=true` includes 24-hour blocked attempts when available. |
| POST `/security/network-policies` | `security.policies.create` | Create a normalized custom rule, HTTP 201. |
| GET `/security/network-policies/{id}` | `security.policies.read` | Read rule details, including immutable rules. |
| PUT, DELETE `/security/network-policies/{id}` | `security.policies.update`, `security.policies.delete` | Require the current version; justification is optional. |
| GET `/security/network-policies/configuration` | `security.policies.read` | Effective fallback, deployment boundary metadata, protected status and policy version. |
| PUT `/security/network-policies/configuration` | `admin` | Accepts `defaultAction` (`Deny` or `Allow`), `policyVersion` and `confirmed`. Confirmation is required for the transition to `Allow`. |
| POST `/security/network-policies/preview` | `security.policies.evaluate` | Validate a draft and return overlap, scope and deployment warnings. |
| POST `/security/network-policies/evaluate` | `security.policies.evaluate` | Evaluate host, port, protocol, environmentId, serviceId and executionSource. Returns the decision and trace without establishing connectivity. |
| GET `/security/blocked-destinations` | `security.policies.read` | Filter by search, environmentId, source, reason and hours, up to 168 hours. |
| GET `/security/blocked-destinations/attempts` | `security.policies.read` | Paginated occurrences for an exact group identified by host, port, protocol, serviceId, environmentId, source and reason. |
| GET `/security/audit`, `/security/audit/{id}` | `security.audit.read` | List or read audit entries. Use from, to, actor, action, resourceType and status filters. |
| GET `/settings` | `settings.read` | Read supported, non-sensitive deployment settings. |
| GET `/settings/retention`, `/settings/retention/{dataset}` | `retention.read` | Read persisted policies and dataset-defined strategy. |
| PUT `/settings/retention/{dataset}` | `retention.update` | Apply a versioned policy. Changing activation additionally requires `retention.activate`. |
| POST `/settings/retention/preview` | `retention.preview` | Estimate proposed retention with a bounded sample. |
| GET `/settings/maintenance/status`, `/storage`, `/schedule`, `/history`, `/history/{id}` | `maintenance.read` | Read state, measurements, schedule or execution history. Paths share the `/settings/maintenance` prefix. |
| PUT `/settings/maintenance/schedule` | `maintenance.configure` | Update scheduler with current version and reason. Activating requires explicit confirmation. |
| POST `/settings/maintenance/cleanup` | `maintenance.execute` and `retention.execute` | Queue one or more enabled datasets after a preview and confirmation, HTTP 202. |

Rule fields are `name`, `description`, `justification`, `action` (Allow or Deny), `destinationType` (IP, CIDR or Hostname), `destination`, `ports` (comma-separated ports and ranges), `protocol`, `environmentId`, `serviceId`, `executionSource`, `enabled` and optional `expiresAtUtc`. The explicit wildcard `*` is allowed for all environments, services, ports, protocols or sources. Hostnames must be exact. A destination-wide CIDR such as `0.0.0.0/0` is rejected for new Allow rules. Detail responses identify origin, version and author timestamps. Justification may be omitted or empty on create, update and delete. The delete body needs only `version`. Actor, operation, UTC timestamp, rule and changes are still audited transactionally.

Retention changes use `retentionHours` (0 for indefinite), `cleanupEnabled`, `version`, `reason` and `confirmed`. Preview uses these fields and `datasetKey`. Manual cleanup submits `datasets`, an array of `datasetKey`, `version` and `previewReceipt`, plus `scheduleVersion`, `reason` and `confirmed`.

## Upgrade and recovery

Back up the database and deployment configuration before updating. Migrations 031 and 032 create policy, version, scheduler, execution and aggregate tables and add indexes for chronology, denials, incident evidence and maintenance history. Existing historical rows are preserved during migration. Index creation can take time on a large store. Allow a migration window based on the size of the existing tables.

Review effective network authorization and paused retention after deployment. If a cleanup fails, read its outcome and stop or adjust the global scheduler if needed. The failed batch rolls back while previously committed batches remain recorded. Restoring purged history requires a backup. For a rollback requiring the previous application schema and cleanup behavior, restore the pre-upgrade database and matching deployment configuration.

The repository includes local Postman checks under [postman/collections/alauda-administration](../postman/collections/alauda-administration). Run them against a fresh isolated installation with `baseUrl` and `adminToken` supplied through your local environment configuration.

For authenticated operational checks, see [External secret providers](EXTERNAL_SECRET_PROVIDERS.md) for deployment profiles, approval, supported operations and diagnostics.
