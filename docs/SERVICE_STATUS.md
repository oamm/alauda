# Service Status

Service Status projects existing health checks and retained execution results. The authenticated view uses the environment selected in the application shell, existing category records, and the caller's health-read and environment grants. Its history links open the existing authorized Health Results view.

## Publish a check

1. Save the health check configuration. In its existing editor, open **Status visibility**.
2. Select **Internal** or **Public**. Public visibility requires a display name written for the public audience. Review the optional description and public category label as published text.
3. Decide whether the check affects the overall banner. Select **Save status visibility**. This action is separate from the execution configuration.
4. In **Settings / Public status page**, set the title, history range, and optional grouping. Save your changes, then use **Preview saved page** to verify the presentation. Enable public access and save again before sharing the link. Disabling access preserves the other saved settings.

New and restored checks start **Hidden**. Public access starts disabled. Public grouping uses the explicitly approved label on each check. Internal category and environment names never populate the public view. An edit to the underlying check revision suspends public eligibility until an administrator approves it again. Approved history begins after that approval. Deletion, unpublishing, and changes that invalidate target eligibility take effect on subsequent requests.

## Evidence and calculation

- The chart covers 7, 30, or 90 UTC calendar days including the current partial day. Each bar represents one UTC day.
- A recorded operational failure makes a day **Unavailable**. Otherwise recorded degradation makes it **Degraded**. Explicit healthy observations without inconclusive observations make it **Operational**. Gaps, inconclusive observations, and previous results without operational evidence are **Unknown**.
- **Check success rate** is the percentage of conclusive observations that were Healthy or Degraded. The denominator contains Healthy, Degraded, and Unhealthy observations. Legacy connectivity successes, blocked executions, and other unknowns are excluded. The rate is omitted when the denominator is empty. It is an observation rate, not time-based uptime.
- Coverage counts days with at least one conclusive operational observation. A covered day may still have gaps. The projection uses retained raw evidence within any active raw-execution retention window. Existing rollups combine check outcomes without preserving operational classification, so the projection leaves those older dates unknown when only rollups remain.
- Current status uses the newest approved execution. Its observation must be within one configured check interval and any explicit evidence expiration. A disabled or paused check, stale observation, or unknown latest result produces **Unknown**. Policy denials and execution infrastructure failures cannot establish downtime.
- The banner evaluates only displayed checks marked **Affects overall status**. Confirmed unavailability takes precedence over degradation, followed by uncertainty. An empty set, an incomplete bounded snapshot, or unknown critical evidence cannot produce an all-operational banner.

## API and deployment

| Route | Access |
| --- | --- |
| GET /api/v1/health/service-status | Authenticated health read, scoped in SQL. Optional days, environmentId, categoryId and search |
| GET /api/v1/public/service-status | Anonymous when enabled. Uses saved configuration and accepts no query parameters |
| GET or PUT /api/v1/settings/service-status | Administrative user or delegated administrative user token. Updates require the current revision |
| GET /api/v1/settings/service-status/preview | Administrative preview, including while anonymous access is disabled |
| GET or PUT /api/v1/settings/service-status/checks/{id} | Administrative visibility and publication approval with revision checks |

Migration 036 adds publication fields to health checks and a general application settings record. Updates share transactions with administrative audit entries. Both databases use the existing per-check history indexes. The server bounds each snapshot to 250 matching checks and reports truncation. The client progressively renders rows and refreshes at one-minute intervals on visible pages. A transient failure retains the previous successful snapshot for at most two minutes. An explicit 404 clears the snapshot immediately.

Settings shows the public route using the current browser origin. For external sharing, verify that your intended audience can reach the address. A loopback address only opens on the same device.

For external exposure, configure the reverse proxy to allow only **/status**, **/api/v1/public/service-status**, and the static asset paths required by the application shell. Keep administrative and registry routes private according to deployment policy. Preserve TLS and Cache-Control: no-store. Add appropriate ingress traffic limits for larger public audiences. The anonymous handler uses a bounded request budget and never schedules or executes a check.

The public response allowlist covers approved text, aggregate evidence, coverage, and snapshot timestamps. Public settings and component text are deliberately authored for publication. Review that text for sensitive details before saving. Information copied by a recipient while the view was enabled cannot be withdrawn.
