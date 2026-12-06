# Service cockpit

The Service Explorer at /services keeps the catalog and executive summary independently scrollable on desktop. Selecting a row leaves the URL on the Explorer. Open service details opens a separate workspace without the catalog. The existing service root resolves to Overview, the legacy availability route resolves to Health, and all seven detail routes support direct entry. The global environment selector scopes both views. Detail links carry the environment ID when a scope is selected. The catalog preserves its filters, selection, category groups, page, and scroll position when returning from Details. An outgoing relationships link uses `/services/{id}/relationships?direction=outgoing`.

## Overview

| View | Source and meaning |
| --- | --- |
| Total discoveries and last discovered | Persisted cumulative successful resolutions in the selected environment scope. The registry does not retain discovery counts by time interval. |
| Top consumers and discovered services | The first five server-ranked rows from `/consumers` and `/dependencies`. The count covers each relationship's recorded lifetime in scope. Ties use the latest observation and canonical identity. The overview also shows the full relationship count. |
| Consumer identification | Identified discoveries divided by identified, unidentified, and unattributed discoveries. Historical unclassified activity is excluded and shown separately. With no eligible activity, the donut displays No data. |
| Availability | The existing service availability response provides 24-hour, 7-day, and 30-day observed availability and coverage. The headline shows observed availability only when at least 50% of that window has valid monitoring evidence. Below that threshold, the UI shows N/A and still reports coverage and any observed intervals. This presentation rule leaves the stored evidence and API calculation intact. The full Overview adds a 24-hour timeline with up to 48 half-hour buckets derived from persisted check observations and their valid observation intervals. The colors express the amount of healthy, degraded, unhealthy, and unobserved time within each bucket. The colored proportions within a bucket do not reconstruct event ordering. Overlapping failed observations take precedence over degraded observations, and both take precedence over sufficient evidence of success. |
| Monitoring | Effective service health uses the existing aggregate. The other statuses are the latest stored result per configured check, with disabled checks shown separately. The duration chart shows up to 32 successful measured durations over 24 hours for the check that ran most recently. Its label identifies that check. The chart appears only with multiple samples. |
| Recent activity | The full Overview requests up to five events and five incidents for the selected service and environment. The dedicated Incidents and Events sections keep the existing authorized actions and filters over the first 100 records in scope. |

The 24-hour timeline uses the same treatment of unknown observations and informational checks as monitoring coverage. If the 10,000-sample read limit prevents reconstructing that window, the timeline is unavailable. Network round-trip latency is a separate field in Health Results. The duration chart measures elapsed health check execution.

## Relationships and topology

The relationship endpoints accept optional UTC RFC3339 `observedFrom` and `observedTo` bounds. These filter the latest observation of a relationship in the visible scope. Discovery counts for matching relationships remain cumulative. The response adds the registered and external counts for matching relationships, their cumulative discovery sum, and the category for visible registered-service identities. Existing `discoveryInsights` still describes the complete scoped service. Relative time ranges are reevaluated when the workspace refreshes. Absolute ranges keep the selected timestamps.

The `GET /api/v1/health/service-overview?serviceId=…&environmentId=…` summary requires `health.read` and applies the same environment visibility rules as the existing monitoring queries. No database migration or additional client integration is required.

The Topology section uses the existing React Flow graph and directional animations. Fullscreen expands the mounted graph so the camera, filters, and selection remain available. Leaving the section unmounts the canvas. A minimap appears for larger graphs where the viewport has room. The same local animation preference and system reduced-motion rules apply.
