# Service Status

Service Status is under **Operations**. Overview uses the shared environment selector and opens existing service details and Health Results. Refresh reads recorded evidence. Configuration owns internal composition, public access, environment approval, and component approval. Public preview shows the saved public page through the same publication projection, including while anonymous access is disabled. A draft preview stays local to the administrator's request and has no publication effect.

## Configuration and publication

1. Add monitored services to a display group or use the internal inclusion control. Select the exact checks that represent each service and environment. Group composition and ordering change presentation only.
2. Approve each public environment and assign distinct public labels when publishing multiple environments. Environment approval leaves services private until each component is approved.
3. Select public visibility for the component and stage approval for every selected check at its current revision. Review the public group name, component name and environment alias. Save the configuration to commit the settings and approvals together.
4. Use Public preview to verify the saved projection. When ready, enable public access and save. The URL uses Core's configured public origin when available. Otherwise the UI displays the current origin. Verify that the intended audience can reach it before sharing.

An approved component may be excluded from internal presentation independently. Disabled public access returns 404 from both **/status** and **/api/v1/public/service-status**. The authenticated preview uses the same publication rules without the anonymous access switch. Unpublishing an environment in Configuration clears its component publication in the same save. Reapproving an environment cannot automatically republish those components. Check changes that invalidate an approval require review. Newly added checks and services are never included in a publication automatically.

Once a layout is saved, an empty layout stays empty. A new installation can show monitored services internally before its first composition is configured. This initial presentation never supplies anonymous components. Settings, check approvals and related audit records remain in their existing SQLite or PostgreSQL stores.

## Current status and freshness

The same storage projection interprets explicit operational Health Check evidence for both views. Current status uses the latest completed result for each required check at the snapshot timestamp, independent of the selected history range. An observation remains fresh through its configured check interval, timeout and effective Core scheduling interval, subject to any earlier evidence expiration. A paused or disabled check and an unavailable assigned Agent yield Unknown. Agent readiness uses the existing heartbeat expiry, enabled/ready state and certificate lifetime when applicable.

Missing, stale, policy-blocked and operationally inconclusive evidence yields Unknown. Pending, running and canceled executions are excluded from completed results. An eligible conclusive failure can establish Unavailable. Partial impairment can establish Degraded. A component combines required checks in this order of precedence: Unavailable, Degraded, Unknown, Operational. This prevents a missing required check from presenting an otherwise successful component as operational. The page banner uses the same precedence across visible components. An empty view has its own message. A partial, capped snapshot cannot establish that every component is operational. Older per-check banner flags no longer suppress a visible outage.

For a currently approved check, both Service Status views use its revision-bound approval timestamp as an evidence floor. This prevents pre-approval history from entering the public calculation and keeps the approved component's evidence identical in both views. Retained earlier records remain accessible through authorized Health Results.

## Historical intervals and metrics

| Range | Interval | Segments |
| --- | --- | ---: |
| Last hour | 5 minutes | 12 |
| Last 6 hours | 15 minutes | 24 |
| Last 24 hours | 1 hour | 24 |
| Last 7 days | 6 hours | 28 |
| Last 30 days | 1 UTC day | 30 |
| Last 90 days | 1 UTC day | 90 |

Intervals align to UTC wall-clock boundaries. The window includes the current partial interval and the specified number of preceding intervals. Completed intervals include their start and exclude the next boundary. The current interval ends at the snapshot timestamp and includes any result recorded exactly then. UTC labels are consistent across both pages and do not repeat at daylight-saving transitions.

Within an interval, mixed operational and unavailable evidence or explicit degradation produces Degraded. Only unavailable conclusive evidence produces Unavailable, even if other results are unknown. An interval with successful and unknown observations is Unknown unless conclusive impairment is present. An empty interval is No data. The visualization preserves gaps left by retention, missing samples or pre-approval history. It does not reconstruct older check schedules or use rollups that lost operational outcome details.

**Check success rate** is successful conclusive results divided by all conclusive results. **Conclusive results** is the fraction of recorded completed results with a conclusive outcome. For example, 22 successful and five unknown results yield a 100% check success rate and 81.5% conclusive results. Missing denominators display an em dash. Both metrics can include manual observations. Neither measures elapsed-time availability or scheduled coverage because historical monitoring opportunities and retries cannot be reconstructed reliably from retained records. Stored result IDs are unique and each configured check contributes once to its component.

## API and CLI

| Route | Access |
| --- | --- |
| GET /api/v1/health/service-status | Authenticated health read with environment grants. Supports range, environmentId, categoryId and search |
| GET /api/v1/public/service-status | Anonymous when enabled. Accepts only the optional range parameter |
| GET or PUT /api/v1/settings/service-status | Administrative configuration with revision checks |
| GET /api/v1/settings/service-status/preview | Administrative preview of saved public projection, with optional range |
| POST /api/v1/settings/service-status/preview | Administrative hypothetical preview of submitted composition |
| GET or PUT /api/v1/settings/service-status/checks/{id} | Existing authenticated check approval contract |

Range values are 1h, 6h, 24h, 7d, 30d and 90d. Legacy authenticated day and layout parameters remain supported for existing clients. New clients use range and the saved composition. The days array in the response now carries timestamped intervals, including sub-day intervals. Clients should use startUtc and endUtc as their boundary identifiers.

    alauda health status --range 6h --output json
    alauda health status configuration --output json
    alauda health status preview --range 24h --output json

The read paths do not execute health checks. The anonymous snapshot uses explicit allowlisted fields, no-store, a request rate budget, concurrency and time limits, and a bounded selection of 250 checks. The public DTO excludes private IDs, targets, secrets, and raw diagnostic evidence. Public component approval can expose explicitly authored names and aggregate counts. Always review the publication text. Recipients may retain previously received content.

## Upgrade

Migration 047 selects Last 24 hours for an untouched installation default. Explicitly saved 7-, 30- and 90-day preferences, environment aliases, approval revisions, public access, titles, descriptions and group order are preserved. Legacy layout import still runs once during migrations. It limits ambiguous legacy data to the existing publication restrictions and surfaces a review note for conflicts. Runtime reads never persist a layout. The old Settings page and Health Check editor controls moved to Service Status. Existing Settings links open the new Configuration view.

Expose only the public status HTML, status API, and required static assets through an external proxy. Continue to protect registry and administrative routes, and preserve the existing TLS, ingress, and cache controls.
