# Network security and data retention

## Outbound policy

Core uses the same evaluator for scheduled checks, saved checks run manually, incident verification and the Health Check editor test. Policy applies to outbound Health connections. DNS record checks use Core’s configured resolver. The registry’s database, authentication, alert delivery and control plane connections have their own configuration. Alauda has no remote Health Check executor in this implementation. Application-key reporters continue to report observations.

The evaluator applies these rules in order.

1. Protected system destination and address checks.
2. Deployment restrictions from `health.allowedNetworks` and `health.allowedPorts`.
3. Matching enabled, unexpired Deny rules.
4. Matching enabled, unexpired Allow rules, including explicit deployment CIDRs.
5. Default deny.

Rules require one complete match across destination, port, provider, environment, service and source. The backend derives the provider from the operation executing the check. Custom rules take effect on Core without restart. Every execution reads a coherent database snapshot and reads again after waiting for a connection slot. Core fails closed if it cannot read that snapshot or its local deployment fingerprint differs from the active deployment fingerprint.

A hostname evaluation can return `Indeterminate`. A real check resolves DNS once, evaluates every address and connects to an authorized numeric address. Hostname rules alone authorize public addresses. Private addresses require an applicable IP/CIDR authorization or deployment CIDR. Core preserves hostname-based TLS verification. HTTP redirect following remains disabled. Loopback requires an explicit deployment CIDR.

### Transition from `health.allowedNetworks`

Alauda reads this setting from the mounted YAML selected by `REGISTRY_CONFIG` or `--config`. A nonempty list is an upper bound for all addresses and provides the same explicit CIDR authorizations as before, subject to protected address checks and new explicit denials. Security displays the normalized CIDRs as immutable **Deployment** rules. Core deduplicates equivalent CIDRs, synchronizes the configuration revision and records deployment changes in Audit log. Existing port restrictions remain mandatory. Set `health.allowedNetworksAsBoundary: true` to keep the CIDR ceiling while requiring a separate managed Allow rule. This is an explicit deployment transition. Create managed rules for existing required destinations before switching. The example configuration contains no pre-authorized destinations.

An empty legacy list previously allowed public outbound destinations implicitly. The managed policy uses default deny. Before updating an installation that relies on the public fallback, inventory public checks and plan explicit, scoped authorizations. An empty deployment ceiling blocks managed connections. Add the authorized CIDRs to the deployment before enabling managed rules. Standalone DNS checks require an exact name in `health.allowedDnsNames`. Coordinate deployment configuration changes across all Core instances during rollout.

### Authorize PostgreSQL at 192.168.0.109

1. Open the PostgreSQL check in the **development** environment for **Postgres**, then select **Test check**. Inspect the outbound policy reason and origin.
2. If the origin is **Deployment**, prepare scoped replacements for the required legacy authorizations. In the mounted configuration, enable `allowedNetworksAsBoundary`, include `192.168.0.109/32` in the deployment boundary and include port `5432` if the deployment restricts ports. Coordinate the reload across Core instances. The CIDR then sets the maximum scope while the managed rule grants the connection.
3. For **NoMatchingAllowRule** on the managed policy, select **Create authorization rule**. The form opens with the target prefilled. Confirm IP `192.168.0.109`, port `5432`, **PostgreSQL**, **development**, **Postgres**, **Core** and **Allow**. Enter a justification and save.
4. Read the refreshed effective decision. A protected restriction, a deployment ceiling or an explicit Deny can still prevent the connection.
5. Run **Test check** again. The evaluator reports authorization. The Health Check reports actual network reachability and the PostgreSQL protocol response.

Blocked destinations groups persisted PolicyDenied health results by check, instance, destination, scope, reason, matching rule and policy version. The form’s test preview uses its existing read-only execution flow. Automated checks, saved runs and incident verification contribute to the historical projection when they record a result.

## Retention and maintenance

General displays the storage provider, health worker count and scheduling interval, per-destination concurrency and Discovery insights configuration. These values come from the deployment and require a Core restart to change.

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
| PUT, DELETE `/security/network-policies/{id}` | `security.policies.update`, `security.policies.delete` | Require the current version and justification. |
| POST `/security/network-policies/preview` | `security.policies.evaluate` | Validate a draft and return overlap, scope and deployment warnings. |
| POST `/security/network-policies/evaluate` | `security.policies.evaluate` | Evaluate host, port, protocol, environmentId, serviceId and executionSource. No network test. |
| GET `/security/blocked-destinations` | `security.policies.read` | Filter by search, environmentId, source, reason and hours, up to 168 hours. |
| GET `/security/audit`, `/security/audit/{id}` | `security.audit.read` | List or read audit entries. Use from, to, actor, action, resourceType and status filters. |
| GET `/settings` | `settings.read` | Read supported, non-sensitive deployment settings. |
| GET `/settings/retention`, `/settings/retention/{dataset}` | `retention.read` | Read persisted policies and dataset-defined strategy. |
| PUT `/settings/retention/{dataset}` | `retention.update` | Apply a versioned policy. Changing activation additionally requires `retention.activate`. |
| POST `/settings/retention/preview` | `retention.preview` | Estimate proposed retention with a bounded sample. |
| GET `/settings/maintenance/status`, `/storage`, `/schedule`, `/history`, `/history/{id}` | `maintenance.read` | Read state, measurements, schedule or execution history. Paths share the `/settings/maintenance` prefix. |
| PUT `/settings/maintenance/schedule` | `maintenance.configure` | Update scheduler with current version and reason. Activating requires explicit confirmation. |
| POST `/settings/maintenance/cleanup` | `maintenance.execute` and `retention.execute` | Queue one or more enabled datasets after a preview and confirmation, HTTP 202. |

Rule fields are `name`, `description`, `justification`, `action` (Allow or Deny), `destinationType` (IP, CIDR or Hostname), `destination`, `ports` (comma-separated ports and ranges), `protocol`, `environmentId`, `serviceId`, `executionSource`, `enabled` and optional `expiresAtUtc`. The explicit wildcard `*` is allowed for all environments, services, ports, protocols or sources. Hostnames must be exact. A destination-wide CIDR such as `0.0.0.0/0` is rejected for new Allow rules. Detail responses identify origin, version and author timestamps. The delete body needs only `version` and `justification`.

Retention changes use `retentionHours` (0 for indefinite), `cleanupEnabled`, `version`, `reason` and `confirmed`. Preview uses these fields and `datasetKey`. Manual cleanup submits `datasets`, an array of `datasetKey`, `version` and `previewReceipt`, plus `scheduleVersion`, `reason` and `confirmed`.

## Upgrade and recovery

Back up the database and deployment configuration before updating. Migrations 031 and 032 create policy, version, scheduler, execution and aggregate tables and add indexes for chronology, denials, incident evidence and maintenance history. Existing historical rows are preserved during migration. Index creation can take time on a large store. Allow a migration window based on the size of the existing tables.

Review effective network authorization and paused retention after deployment. If a cleanup fails, read its outcome and stop or adjust the global scheduler if needed. The failed batch rolls back while previously committed batches remain recorded. Restoring purged history requires a backup. For a rollback requiring the previous application schema and cleanup behavior, restore the pre-upgrade database and matching deployment configuration.

The repository includes local Postman checks under [postman/collections/alauda-administration](../postman/collections/alauda-administration). Run them against a fresh isolated installation with `baseUrl` and `adminToken` supplied through your local environment configuration.

For authenticated operational checks, see [External secret providers](EXTERNAL_SECRET_PROVIDERS.md) for deployment profiles, approval, supported operations and diagnostics.
