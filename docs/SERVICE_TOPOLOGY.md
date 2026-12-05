# Service Topology

Open **View topology** in the Discovery relationships section of a service's Overview. The graph starts with the selected service and the page's environment scope. Consumers appear on the left and targets on the right. Arrows follow the direction of discovery. Cycles and reciprocal observations can connect nodes on the same side. Inspect a node or arrow for details, or use search to find a node and center it. Focus changes and manual expansion affect the modal. Open service details navigates to the canonical registered service.

Topology represents successful observations processed by Alauda. It cannot establish verified identity, actual application traffic, or runtime dependencies. The last-observed filter compares the latest timestamp to the chosen period. Edge counts remain cumulative. Older observations contribute to the count of any edge that passes the filter.

## Administrative API

`GET /api/v1/services/{serviceKey}/topology` requires `registry.read`. It uses the same public service key as the consumer and dependency routes.

| Parameter | Values |
| --- | --- |
| `environment` | Optional existing environment key. Omit for authorized environments. |
| `direction` | `both` (default), `incoming`, or `outgoing` |
| `depth` | Defaults to `serviceTopology.defaultDepth` (1). Maximum 3 and subject to configuration. |
| `lastObservedWithin` | Omit for all time, or use `24h`, `7d`, or `30d`. |
| `includeExternal` | `true` (default) or `false`. |
| `maxNodes` | Defaults to 100, with a configured maximum of at most 250. |
| `expand` | Optional comma-separated list of up to 50 already reachable registered service IDs. Expansion stays within the configured maximum depth. |

Responses contain `rootNodeId`, `nodes`, `edges`, and `metadata`. The metadata reports effective scope, counts, limits, truncation, and consumer tracking status. Edges include the observation environment, UTC timestamps, a decimal-string cumulative count, and `SELF_REPORTED` trust. An empty result retains the root node. A truncated result can omit known relationships. Invalid requests return 400. Missing roots and roots outside the visible scope return 404. Authentication and authorization failures use the existing problem response.

Each registered node is keyed by service ID. Explicit external namespaces partition external identities, while unnamed namespaces are partitioned by observation environment. The graph can roll up multiple observations for the same canonical pair within one environment. It retains separate edges for separate environments. Scoped requests suppress names known to belong to registered services when a canonical association cannot be made within scope. Unidentified observations have no graph edges. External nodes are terminal because the administrative API cannot safely refocus them as registered services.

## Implementation

The server uses bounded breadth-first frontiers over Consumer Insights and bulk-loads instance counts and health for admitted registered nodes. It uses existing relationship indexes and keeps the current telemetry and database schemas. See [configuration](CONFIGURATION.md#service-topology).

The console lazy-loads [React Flow](https://reactflow.dev/) for rendering, interaction, and viewport controls. Alauda assigns signed layers from the traversal and orders neighbors deterministically within each layer. The diagram can be inspected with the keyboard through the node controls and each node's relationship list. No graph service or polling is required.
