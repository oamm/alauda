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

The same storage projection interprets explicit operational Health Check evidence for both views. Current status uses the latest conclusive availability observation for each required check at the snapshot timestamp, independently of the selected history range. An observation remains fresh through its configured interval, timeout and existing scheduling tolerance, subject to any earlier evidence expiration. A newer inconclusive attempt still appears as the last completed check in Overview. A paused or disabled check and an unavailable assigned Agent yield Unknown. Agent readiness uses the existing heartbeat expiry, enabled/ready state and certificate lifetime when applicable.

Missing or stale availability evidence yields Unknown. Pending, running and canceled executions are excluded from completed results. An eligible conclusive failure can establish Unavailable. Partial impairment can establish Degraded. A component combines required checks with Unavailable first, then Degraded, Unknown and Operational. Informational checks contribute execution counters, while warning checks can establish degradation. The page banner uses the same precedence across visible components. An empty view has its own message. A capped snapshot cannot establish that every component is operational.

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

Intervals align to UTC wall-clock boundaries and use an inclusive start and exclusive end. The most recent interval ends at the snapshot timestamp when partial. At an exact interval boundary, the last completed interval remains visible and no zero-width future segment is shown. UTC labels are consistent across both pages and do not repeat at daylight-saving transitions.

The former classifier tested for any Unknown observation before testing for Operational. One inconclusive attempt could therefore turn a populated day gray while its check success rate remained 100%. Daily buckets encountered more inconclusive attempts than hourly buckets and showed the symptom more often. The old current-status query also used the last completed attempt even when a recent conclusive observation was still fresh.

Classification uses the following policy.

- A confirmed interruption yields Unavailable when the interval has only unavailable conclusive evidence. Explicit degradation or mixed healthy and unhealthy evidence yields Degraded. Neither state implies the entire interval was affected.
- Operational requires positive availability evidence at least as numerous as inconclusive observations. When cadence-backed coverage can be calculated, fresh conclusive evidence must support at least half of the displayed interval. The two majority rules prevent a small cluster of successes from standing for a predominantly unverified interval. Required monitor failure or missing evidence is evaluated per monitor before composing the component.
- Unknown means the available evidence is insufficient. No data means there are no retained observations or fresh carry-in evidence for the interval. Overview shows the reason and the evidence counts on each segment. For example, 1,098 conclusive successes and four inconclusive attempts support Operational when the available timing evidence is sufficient. A window with 212 conclusive successes and 788 inconclusive attempts has 100% check success and 21.2% conclusive results. Its positive evidence alone leaves availability Unknown.

**Check success** divides conclusive Passed executions by conclusive Passed plus Failed executions. **Conclusive results** divides those same conclusive executions by all recorded completed executions. A conclusive execution has an explicit Passed or Failed outcome and operational evidence. Blocked, Not executed, Unknown, legacy outcomes without an explicit execution result and reachability-only success remain in the counts and outside the conclusive numerator. Manual checks can contribute according to the same rules. Unique result IDs prevent duplicate rows from repeating in the counts.

New results record the monitor interval at observation time. A temporal segment extends from that observation until the earlier of the next completed observation or the recorded interval, capped at a 24-hour supported cadence. Intervals clip and sum these non-overlapping segments across UTC bucket boundaries. **Monitoring coverage** reports fresh conclusive seconds divided by displayed seconds where the retained cadence data supports it. **Historical availability** divides Operational seconds by all displayed seconds only when the entire interval has conclusive coverage. Degraded and Unavailable time remain in the denominator. Unknown, unobserved and pre-activation time cannot count as downtime. Schedule history that predates the cadence stamp, incomplete history and overlapping multi-monitor durations can leave these metrics unavailable. The cleanup rollups retain execution totals without the operational verdict and timing needed for reconstruction. Service Status uses bounded raw evidence within retention and publication windows. There is no destructive history rewrite or configuration-derived backfill.

Overview can open Health Results with the exact interval, environment and representative monitors. The read uses current authorization, measurement and publication boundaries. Evidence retention, late results and bounded carry-in can affect differences between a snapshot and a subsequent drill-down. Results returns outcome counts across all matching records and uses the same filters for its page. Public Status and Public preview expose availability and simplified explanations. The administrative counters, monitor IDs and targets stay in the authenticated projection.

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
