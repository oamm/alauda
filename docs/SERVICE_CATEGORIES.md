# Service Categories

A service has one global category. A category describes the service's primary identity. Existing tags, environment membership, health, discovery activity, and alert severity retain their original meaning. Registered nodes in topology use the category icon and retain their separate health indicator.

## Storage and upgrade

Migration `030_service_categories.sql` creates `service_categories`, seeds 12 immutable system definitions with stable `category-<key>` IDs, and adds a required foreign key and index to `services.category_id`. A folded name index enforces case-insensitive uniqueness. The registry generates or validates the category key at creation. A database trigger protects system categories against updates and deletes, and foreign keys prevent cascading service deletion.

PostgreSQL adds a nullable column before backfilling, then makes it required. SQLite adds the column with the default and required reference inside the migration transaction, temporarily suspends foreign-key enforcement on its migration connection, and checks every reference before commit. Neither path recreates the services table.

Start the updated registry or run the packaged registry binary with its normal storage configuration.

```sh
registry --config config.yaml migrate up
```

The migration reports totals and category counts in the registry log. It preserves service IDs, tags, runtime resources, history, and discovery relationships.

## Initial and administrative classification

The classifier applies these rules in order.

1. A supported system key in the existing `metadata.categoryKey` field.
2. An exact known name, such as `PostgreSQL`, `Redis`, `Kafka`, `Grafana`, `MinIO`, `Keycloak` or `Traefik`.
3. The specific `ExternalServices.` prefix.
4. The conventional suffix `.Grpc`, `.Api`, `.Worker`, `.Job`, or `.Scheduler`.
5. Uncategorized.

Matching is case-insensitive. For example, `DatabaseManagement.Api` and `IdentityIntegration.Api` are APIs. Neither a fragment of a name nor a port is enough to classify a service. The migration reads the explicit classification field and names and makes no discovery calls.

New services default to Uncategorized when the caller omits `categoryId`. Editing a service keeps its category when the caller omits the field. The category is independent of later name edits. Run the offline command on a migrated database.

```sh
registry --config config.yaml categories classify
registry --config config.yaml categories classify --apply
```

The first command previews changes and returns JSON. The second classifies still-Uncategorized services and writes an audit record in the same transaction. The command leaves existing assignments intact. It does not run on normal startup after migration.

## Administrative API

| Method and path | Capability |
| --- | --- |
| `GET /api/v1/service-categories` | `categories.read` |
| `GET /api/v1/service-categories/{categoryId}` | `categories.read` |
| `POST /api/v1/service-categories` | `categories.create` |
| `PATCH /api/v1/service-categories/{categoryId}` | `categories.update` |
| `DELETE /api/v1/service-categories/{categoryId}` | `categories.delete` |
| `POST /api/v1/services/{serviceKey}/category` | `services.assign-category` |
| `POST /api/v1/service-categories/assign` | `services.bulk-assign-category` |

Existing service create and Connect update operations accept optional `categoryId`. An explicit assignment also requires `services.assign-category`. Create with no category and update with no category remain compatible with existing clients. Administrative writes require unrestricted environment access because assignments affect services across all their environments. Ordinary read roles can list categories. Operators can assign categories. Administrators and credentials explicitly granted the relevant `categories.*` capability can manage custom categories.

Category reads return `serviceCount` within the caller's authorized scope. List responses also provide accepted icon and palette keys. General service and environment-scoped service lists accept comma-separated `categoryIds` together with search, tags, health and discovery filters. `groupBy=category` orders by category and visible service name, keeping Uncategorized last. `categoryOrder` accepts `asc` or `desc`. Grouped requests and requests with `categoryCounts=true` include counts for all matches before page limits.

The `categoryGroups` field contains the ordered identity and count of every matching group. The explorer can open a group on its first page without loading all service rows. The application still uses its existing operational catalogue loading for views that need service, deployment, and instance data.

A bulk request supplies unique `serviceIds` or a `filter` object and `expectedCount`. The filter uses the same semantics as the registry list. A count mismatch returns `409 concurrent_modification`. Bulk operations accept at most 10,000 matches and commit all assignments together. A custom category with active services requires `destinationCategoryId` for deletion. Move and deletion are one transaction. Retained inactive references move as well. If a category has only retained inactive references, Uncategorized is the default destination. Pass `expectedUpdatedAt` on category edits and deletions to detect concurrent changes.

Creation, updates, deletion, and assignments record actor, time, resource and changes in the existing audit log. Structured audit records omit free-form category descriptions and raw request bodies. Read clients and discovery responses require no changes.

## Console and SDK

The Services explorer defaults to **By category** with category counts computed by the server. **All services** retains global service sorting. Sorting services explicitly switches to that mode. Group order and expansion are local preferences. Search opens matching groups temporarily. Selection for bulk actions remains separate from the selected service detail.

Administrators can manage categories in **Administration / Categories**. The icon and palette selectors use a server allowlist. Browser colors express category identity separately from state and severity.

The optional `CategoryId` and `Category` properties in the existing .NET service models support typed administrative reads and category-aware creation. Older clients can omit the field. The SDK's discovery operations and payloads are unchanged.
