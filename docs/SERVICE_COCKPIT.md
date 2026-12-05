# Service cockpit

Services keeps the explorer and the detail workspace independently scrollable. The service header contains its category, health, environment count, instance count, and endpoint count. Overview, Instances, Relationships, Topology, Health, Incidents, and Events have stable routes. An outgoing relationships link uses `/services/{id}/relationships?direction=outgoing`.

## Overview

| View | Source and meaning |
| --- | --- |
| Total discoveries and last discovered | Persisted cumulative successful resolutions in the selected environment scope. The registry does not retain discovery counts by time interval, so the historical sparkline has an unavailable state. |
| Top consumers and discovered services | The first five server-ranked rows from `/consumers` and `/dependencies`. The count covers each relationship's recorded lifetime in scope. Ties use the latest observation and canonical identity. The overview also shows the full relationship count. |
| Consumer identification | Identified discoveries divided by identified, unidentified, and unattributed discoveries. Historical unclassified activity is excluded and shown separately. With no eligible activity, the donut displays No data. |
| Availability | The existing service availability response provides 24-hour, 7-day, and 30-day observed availability and coverage. The cockpit adds a 24-hour timeline with up to 48 half-hour buckets derived from persisted check observations and their valid observation intervals. The colors express the amount of healthy, degraded, unhealthy, and unobserved time within each bucket. The colored proportions within a bucket do not reconstruct event ordering. Overlapping failed observations take precedence over degraded observations, and both take precedence over sufficient evidence of success. |
| Monitoring | Effective service health uses the existing aggregate. The other statuses are the latest stored result per configured check, with disabled checks shown separately. The duration chart shows up to 32 successful measured durations over 24 hours for the check that ran most recently. Its label identifies that check. The chart appears only with multiple samples. |
| Recent activity | The five most recent events requested from the events API for the current service and environment. |

The 24-hour timeline uses the same treatment of unknown observations and informational checks as monitoring coverage. If the 10,000-sample read limit prevents reconstructing that window, the timeline is unavailable. Network round-trip latency is a separate field in Health Results. The duration chart measures elapsed health check execution.

## Relationships and topology

The relationship endpoints accept optional UTC RFC3339 `observedFrom` and `observedTo` bounds. These filter the latest observation of a relationship in the visible scope. Discovery counts for matching relationships remain cumulative. The response adds the registered and external counts for matching relationships, their cumulative discovery sum, and the category for visible registered-service identities. Existing `discoveryInsights` still describes the complete scoped service. Relative time ranges are reevaluated when the workspace refreshes. Absolute ranges keep the selected timestamps.

The `GET /api/v1/health/service-overview?serviceId=…&environmentId=…` summary requires `health.read` and applies the same environment visibility rules as the existing monitoring queries. No database migration or additional client integration is required.

The Topology tab uses the existing React Flow graph and directional animations. Fullscreen expands the mounted graph so the camera, filters, and selection remain available. Leaving the tab unmounts the canvas. The same local animation preference and system reduced-motion rules apply.
