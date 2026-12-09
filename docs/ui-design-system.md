# Alauda UI design system

Alauda uses a self-hosted, English-language operations console. The React and Vite frontend uses the existing registry APIs, data model, and authorization rules. Its system fonts and Lucide icons ship with the console or come from the operating system.

## Source of truth

| File | Responsibility |
| --- | --- |
| [design-tokens.css](../web/src/design-tokens.css) | Light and dark palettes, typography, spacing, component sizes, radii, elevation, focus, and motion |
| [ui.css](../web/src/components/ui/ui.css) and [console.css](../web/src/components/ui/console.css) | Shared controls, tables, surfaces, feedback, dialog and toast behavior, and shell layout |
| [AppShell.tsx](../web/src/components/AppShell.tsx), [UnifiedContextualHeader.tsx](../web/src/components/UnifiedContextualHeader.tsx), and [App.tsx](../web/src/App.tsx) | Navigation context, global environment scope, refresh, theme, and route state |
| [contextual-actions.tsx](../web/src/components/ui/contextual-actions.tsx) | Shared header action slot and responsive action button |
| [ServicesWorkspace.tsx](../web/src/components/ServicesWorkspace.tsx) and [services.css](../web/src/components/services.css) | Master-detail layout, runtime groups, and contextual dialogs |
| [entity-detail.tsx](../web/src/components/ui/entity-detail.tsx) and [compact-detail.css](../web/src/components/ui/compact-detail.css) | Compact entity headers, summaries, tabs, dialogs, and empty states |
| [status-indicator.tsx](../web/src/components/ui/status-indicator.tsx), [status-indicator.css](../web/src/components/ui/status-indicator.css), and [select-list.tsx](../web/src/components/ui/select-list.tsx) | Status roles, domain mappings, presentation, and the accessible selection pattern |
| [scroll-area.tsx](../web/src/components/ui/scroll-area.tsx) and [scroll-area.css](../web/src/components/ui/scroll-area.css) | Native scroll regions, themed overlay handles, and fallback |
| [date-time.tsx](../web/src/components/ui/date-time.tsx), [time-range-picker.tsx](../web/src/components/ui/time-range-picker.tsx), and [time-range.ts](../web/src/lib/time-range.ts) | Calendar and segmented controls, range selection, URL state, and timezone conversions |
| [ServiceExplorer.tsx](../web/src/components/ServiceExplorer.tsx), [CatalogRow](../web/src/components/ui/catalog-row.tsx), and [service-explorer.css](../web/src/components/service-explorer.css) | Compact catalog, toolbar, filters, batch selection, and keyboard navigation |
| [OperationalWorkspace.tsx](../web/src/components/OperationalWorkspace.tsx) and [Cards.tsx](../web/src/components/Cards.tsx) | Dashboard metrics and summaries, Incidents, Alerts, and Events |
| [EnvironmentsWorkspace.tsx](../web/src/components/EnvironmentsWorkspace.tsx) and [EnvironmentForm.tsx](../web/src/components/EnvironmentForm.tsx) | Environment table and editing |
| [HealthWorkspace.tsx](../web/src/views/HealthWorkspace.tsx), [HealthResultsPage.tsx](../web/src/components/HealthResultsPage.tsx), [ServiceHealthView.tsx](../web/src/components/ServiceHealthView.tsx), and [HealthCheckForm.tsx](../web/src/components/HealthCheckForm.tsx) | Global and service health, check management, and execution results |
| [SecurityWorkspace.tsx](../web/src/components/SecurityWorkspace.tsx) | Users, tokens, application keys, and sessions with the existing permission checks |

## Tokens

Use `--page-bg` for the workspace, `--surface` for panels and overlays, `--surface-muted` for secondary regions such as table headers, and `--surface-hover` for interaction. Use `--accent` and `--selected` for navigation and selection. Brand blue identifies interaction. `--brand-primary` is `#315DDC`, with navy for the application mark and a subtle blue selection surface. The dark theme has its own accent, primary-button fills, and focus contrast. Semantic blue remains independent of the brand.

The `--chart-discovery`, `--chart-relationships`, `--chart-identification`, and `--chart-infrastructure` series carry categorical meaning. Availability history uses operational roles and a separate missing-data token. Topology edges use the infrastructure series, with the brand accent for selection.

Use the `--type-*` tokens for text roles. Use `--font-mono` for addresses, identifiers, protocol values, and code. The spacing scale is 4, 8, 12, 16, 20, 24, 32, 40, and 48 px. Standard controls have a 36 px base height. Panels and floating menus have an 8 px radius. Centered dialogs have a 12 px radius and 440, 560, or 720 px widths, bounded by the viewport.

Meaningful states use the Semantic Status System. A configured or enabled resource uses the informational palette. Health uses the actual aggregate or instance state. Instances without configured checks show **Not configured** in Monitoring and **Unknown** in Status when no health result exists. Availability is a separate metric.

### Contrast

The frontend tests check 39 foreground and background pairs per theme using relative luminance. Text uses a 4.5:1 threshold. Focus indicators, visible control boundaries, and status symbols use 3:1. The light control border reaches 3.34:1 against the secondary surface. The dark control border reaches 3.98:1 against the hover surface. White primary-button labels reach 5.63:1 in light and 5.28:1 in dark.

The interactive border is separate from the stronger layout border. Keyboard focus uses a 2 px ring with a 2 px offset. Shared transitions use 120–180 ms and respect reduced motion.

### Controls and menus

Use the shared field components for labels, hints, errors, and disabled or read-only states. Compact controls are 32 px high and standard controls are 36 px. Fields have a 6 px radius, 13 px text, and 10 px horizontal padding. The secondary button is outlined. Use ghost actions for low-emphasis controls and reserve the danger variant for destructive operations.

Single selects retain native form and keyboard behavior. Browsers with customizable select support render compact themed options in the top layer, with a selected checkmark and bounded vertical scrolling. Other browsers use their native options popup with the same Alauda trigger. The calendar month and year use the shared Select. Use the existing portalled controls for icon-bearing options, multiselects, and action menus.

## Shared patterns

- Use the Unified Contextual Header for route identity and section-wide actions. Use a single primary action per action region. Use `ActionMenu` when a row has several secondary actions.
- Use `Card` or `Workspace` as the panel boundary. Use `Table` for tabular data and its local overflow container. Mark numeric columns with `numeric` for end alignment and tabular figures.
- Use `FormField` for control labels, hints, and field validation. `DialogForm` keeps long forms scrollable between the fixed title and actions. Use `DialogFeedback` for operation failures. The nearest dialog footer provides its persistent region, including for nested editors. Keep field validation on the input, preserve the draft, and provide full diagnostics through the details disclosure when needed.
- Use `ConfirmationDialog` for destructive catalog operations. Identify the resource and put initial focus on Cancel. Security keeps one-time credential disclosure inside the existing creation dialog.
- Use `notify` for transient results. Success and information last five seconds, warnings last eight, and errors persist until dismissed. The countdown pauses while the notification has pointer hover or keyboard focus. Persistent failures belong in an inline `Alert`.
- Use `LoadingState`, `Skeleton`, and `EmptyState` for initial loading and empty views. Existing data remains visible during a catalog refresh.

## Unified Contextual Header

Every console route uses a single 56 px header above the scrolling workspace. The breadcrumb supplies the current heading and names the main landmark. Use real route ancestors and the selected resource name when there is a resource route. Service tabs keep their own navigation inside the detail panel. The Environments collection uses its route label while the global selector shows the selected scope.

Route components register section-wide actions with `ContextualAction` through the shell's shared slot. They retain ownership of handlers, loading state, permissions, and dialogs. The header draws a separator when the slot has an action. Use `Breadcrumb`, `Tooltip`, `Button`, `IconButton`, `Select`, and `ActionMenu` for the shared interaction patterns.

| Route or view | Section action |
| --- | --- |
| Dashboard, Incidents, and Events | Global controls |
| Services list and details | Create service |
| Environments | Create environment |
| Health overview and Checks | Create health check |
| Health Results | Back to Health |
| Alerts | Create policy or Create channel |
| Security | Create user, Create API token, or Create application key in the corresponding view |

Keep entity actions in their panels. Services exposes Edit service in the entity header, Delete service and Copy ID in the service menu, and Add instance in Instances. The Security Sessions refresh stays with its collection.

The header uses 24 px inline padding at 1200 px and wider, 16 px from 768 to 1199 px, and 12 px below 768 px. Header controls are 32 px tall. The environment selector is 200 px on desktop and 160 px on tablet. Below 560 px, the active section action becomes an icon with its accessible label and tooltip. Refresh and theme move to the global controls menu, and the breadcrumb ancestor becomes a compact back link. The workspace has 16 px top padding, 24 px side and bottom padding, and 16 px between panels.

## Shell and Services

The desktop sidebar expands to 216 px or collapses to 64 px. Health catalog and execution queries retain contextual filters where they refine a separate dataset.

### Service Explorer

The catalog starts at 360 px on desktop. Drag its separator or use Left and Right to adjust the width in 8 px increments. Home and End set 280 and 480 px. Below 1200 px, the explorer and detail use separate views. The explorer takes the available width. The 40 px header, search and filter controls, 28 px column headings, and optional 36 px footer stay visible while the list scrolls. Rows with Discovery Insights are 52 px tall, including a muted 11 px discovery line beneath the name.

The search covers the loaded environment catalog by name, description, tags, and metadata. Health and Tag use the filter popover, with removable chips below the search field. An open service remains in the detail panel if a filter excludes it. Changing the query, filters, sort preference, environment, or page resets bulk selection. Leaving Selection mode clears the selection as well. Select all applies to the current filtered page. Catalog readers can copy IDs. Batch deletion requires catalog write access and keeps the existing confirmation. Arrow keys and Home or End move row focus. Enter opens the focused service, Space toggles its checkbox in Selection mode, and Escape closes the floating controls or exits Selection mode.

The explorer shows health with a semantic icon and accessible text. Detail panels keep their text badges. Instance counts come from the existing topology responses. A complete response can establish zero instances. A continuation cursor in deployments makes all scoped counts unknown. A continuation cursor in an instance response makes its service's count unknown. Instance ordering is available when all scoped counts are known. If the topology becomes incomplete, the explorer temporarily falls back to Name A–Z and retains the saved preference. Name and stable service ID break sorting ties.

The explorer reuses the shared catalog for its standard modes and paginates locally at 50 rows. The Discovery activity filter and discovery sorts switch the explorer to server-filtered 50-row pages. They combine with Health, Tag, search, and environment scope. The existing refresh flow updates discovery labels and counts for the visible scope. The bounded 50-row render makes virtualization unnecessary.

Theme, sidebar, width, and ordering use local preferences under `alauda.theme`, `alauda.sidebar`, `alauda.service-list-width`, and `alauda.service-sort`. The query, filters, page, and the list's scroll position remain in place while opening a service, switching its tabs, or refreshing the same scope. When a refreshed catalog no longer contains the open service, the detail closes without opening another service.

## Compact Density

Use Compact Density for entity details. Mark a workspace panel with `alauda-entity-details`. Apply `density="compact"` to a read-only `DialogContent` or `DrawerContent`. The compact tokens in `design-tokens.css` define the shared dimensions.

| Element | Compact dimensions |
| --- | --- |
| Entity title | 18 px, weight 600, 24 px line height |
| Section title | 15 px, weight 600, 20 px line height |
| Subsection title | 13 px, weight 600, 18 px line height |
| Body and table text | 14 px and 13 px, weight 400, 20 px line height |
| Description and metadata | 13 px and 12 px, weight 400, 18 px line height |
| Status badge | 20 px minimum height, 12 px text and icon, weight 500, 16 px line height |
| Panel padding and section spacing | 16 px |
| Related elements and icon–text spacing | 8 px |
| Detail buttons and action icons | 32 px button height, 16 px icons |
| Entity header | 48 px minimum, 16 px horizontal and 12 px vertical padding, 18 px icon, 28 px action targets |
| Tabs | 36 px high, 12 px horizontal padding, 13 px text, 500 inactive and 600 active weight, 2 px active indicator |

`EntityDetailHeader` places the icon directly on the panel surface and shows the entity name, health, and actions. In Services, the category, environment count, instance count, and endpoint count appear once as compact metadata in the shared header. The service description is available from the name tooltip and to assistive technology.

Overview arranges the operational cards based on the actual detail panel width as the explorer is resized. The tab strip scrolls horizontally when its titles exceed the available width.

Availability uses the API's observed availability and monitoring coverage for 24 hours, 7 days, and 30 days. When available, a 24-hour timeline shows observed states and gaps. Without observations the UI displays **No data** in muted, normal-weight text.

| `EmptyState` variant | Use | Presentation |
| --- | --- | --- |
| `page` | A full page or collection with no resources | Centered, 32 px padding and icon, 16 px title, 13 px description, optional primary action |
| `section` | An operational section with no entries, such as Instances or Endpoints | Left aligned, 16 px padding, 20 px icon, 14 px title, 13 px description, optional contextual action |
| `inline` | An informational section with no data, such as Overview monitoring or recent activity | One 13 px message with a 16 px icon, 8 px gap and vertical padding, no decorative container |

The service, instance, endpoint listing, health configuration and result drawers, incident detail, expanded event messages, and Security's one-time disclosure use the compact pattern. Environments and Alerts expose edit forms as their entity-level surfaces. Use standard dialog density for editing and confirmation. Login, Dashboard metrics, and full-page empty views use their own patterns. The Service Explorer uses the empty-state presentation without a variant.

### Discovery Insights

Overview starts with Total discoveries, Known consumers, and Last discovered. Use tabular counters, a tooltip for the full localized timestamp, and text labels for discovery activity. Health keeps its distinct status indicator. The absence of an interval-based discovery history has an explicit unavailable state.

## Semantic Status System

Success marks a positive result, Warning indicates attention, Danger marks failure or critical severity, Information describes progress or pending activity, and Neutral covers unknown, inactive, or unconfigured states. Maintenance uses a muted purple role when a domain provides an explicit maintenance state.

Each palette defines independent text, indicator, background, and border tokens in `design-tokens.css`. The columns list those values in that order. Information uses the `--info-*` prefix. Status indicator stroke width is 1.75 px throughout.

| Role | Light text / indicator / background / border | Dark text / indicator / background / border |
| --- | --- | --- |
| Success | `#166534` / `#15803D` / `#DCFCE7` / `#BBF7D0` | `#86EFAC` / `#4ADE80` / `#052E16` / `#166534` |
| Warning | `#92400E` / `#B45309` / `#FEF3C7` / `#FDE68A` | `#FCD34D` / `#FBBF24` / `#451A03` / `#92400E` |
| Danger | `#991B1B` / `#DC2626` / `#FEE2E2` / `#FECACA` | `#FCA5A5` / `#F87171` / `#450A0A` / `#991B1B` |
| Information | `#1D4ED8` / `#2563EB` / `#DBEAFE` / `#BFDBFE` | `#93C5FD` / `#60A5FA` / `#172554` / `#1E40AF` |
| Neutral | `#475569` / `#64748B` / `#F1F5F9` / `#E2E8F0` | `#CBD5E1` / `#94A3B8` / `#1E293B` / `#475569` |
| Maintenance | `#5B21B6` / `#7C3AED` / `#F3EDFF` / `#DDD0FA` | `#D8C4FF` / `#BDA5FB` / `#31264B` / `#654B86` |

| Domain | State, role, and symbol |
| --- | --- |
| Health | **Healthy** → Success / CircleCheck. **Degraded** → Warning / TriangleAlert. **Unhealthy** → Danger / CircleX. **Unknown**, absent, or unspecified → Neutral / CircleHelp. The API's **Disabled** → Neutral / CircleMinus. |
| Monitoring | Configured → Information / Info. Not configured → Neutral / CircleMinus. Instance rows can display the configured check count. The Health Status column uses the instance health state independently. |
| Configuration | Enabled → Information / Info. Disabled → Neutral / CircleMinus. Used for environments, instances, endpoints, checks, alert policies, and notification channels. |
| Incident lifecycle | Open → Warning / TriangleAlert. Resolved → Information / CircleCheck. Resolved describes the incident lifecycle. Current service health comes from health data. |
| Incident severity | Critical and Error → Danger / CircleX. Warning → Warning / TriangleAlert. Info and Information → Information / Info. Missing severity in the incident table displays a dash. |
| Execution | A successful run → **Succeeded**, Success / CircleCheck. A failed run → **Failed**, Danger / CircleX. Missing results → **No result**, Neutral / CircleHelp. The check catalog and results filters preserve their existing `healthy`, `unhealthy`, and applicable `unknown` values. The check catalog offers the three result values its API accepts. |
| Security | Active → Information / Info. Disabled, Expired, and Revoked → Neutral / CircleMinus. A recorded revocation supplies the Revoked label. |
| Network policy | Security enforced uses a green shield when enforcement is reported. Default Deny, protected rules, and disabled rules use neutral. Active Allow and Deny actions use green and red. A blocked destination uses amber. |
| Agent identity and connectivity | Online and valid use green. An enabled offline probe, expired certificate, or revoked certificate uses red. An inactive probe is Not monitored in neutral. Expiring uses amber and pending enrollment uses blue. |
| Public and internal service status | Operational, Degraded, Unavailable, and Unknown share status roles and labeled history buckets. |
| Feedback and notifications | Success → CircleCheck, Warning → TriangleAlert, Error → CircleX, Information → Info. Alerts use the matching surface and border. Toasts use an indicator on the existing toast surface. |

An unexpected value uses Neutral / CircleHelp and retains its display text. Events use a category label for the event type. Dashboard summaries reuse the health and incident mappings over their existing counts.

- **Icon** uses a 16 px symbol and an accessible label. The Service Explorer row itself communicates the status and instance count to keyboard and screen-reader users. The icon adds a hover tooltip without a separate tab stop. The 36 px row retains its navigation selection color.
- **Inline** pairs a 14 px indicator with a 13 px label at weight 500 and 20 px line height. The default gap is 6 px. Operational tables, execution results, and metadata use this variant.
- **Badge** uses a 20 px minimum height, 8 px horizontal padding, full rounding, and a 12 px icon and label. The label has weight 500 and a 16 px line height. The badge uses the role background and foreground, with a 4 px icon gap. Use it beside entity titles or in summary regions.
- The Service Explorer Health filter uses a single-select combobox with a portalled listbox. **All health** is the scope option and uses ListFilter. Option focus moves independently of the committed value. Arrow keys, Home, and End navigate. Enter and Space commit. Escape or Tab close the list without committing exploratory navigation. The 32 px trigger and options preserve semantic icons, including on hover and selection. The active chip keeps the same symbol and offers a named remove button.

Text needs 4.5:1 contrast. Essential symbols and focus indicators need 3:1. Check the icon and text on surface, hover, and selected colors, as well as the foreground on role backgrounds. Healthy uses a check inside a circle, Unhealthy uses a cross inside a circle, and Degraded uses a triangle. The symbols preserve the distinction in grayscale.

## Validation and scope

Run `npm test` and `npm run build` in `web`, and `go test ./...` at the repository root. The browser validation uses the Go server from this checkout and an isolated SQLite database. Data visible in the screenshots was registered through Alauda and persisted by the server.

The retained evidence in `.artifacts/ui-redesign/` includes before and after screenshots, viewport checks at 1920, 1440, 1280, 1024, 768, and 390 px, console diagnostics, axe results, contrast measurements, and browser workflow results. The automated browser run uses desktop Microsoft Edge with resized viewports. Physical devices, Safari, Firefox, and a manual screen-reader audit are outside that verification. The availability API does not report sample coverage. The console therefore displays **No data** when health is unknown and there is no recorded execution or incident evidence for the summary.

### Unified Contextual Header validation

At 1440 × 900 px, the first operational panel or tab strip moved from y=160 to y=72 on Dashboard, Services, Service detail, Environments, Health overview, Health Checks, Health Results, Incidents, Alerts, Events, and Security. These measurements recover 88 px per route in both themes. The Services catalog and detail started at y=72 together. The environment selector started at x=1128 on every route. The header stayed at y=0 with a height of 56 px as the workspace scrolled.

The production build, 113 frontend tests, and the Go suite passed. Browser coverage included Edge, Firefox, and Playwright WebKit on Windows. The responsive measurements cover 320 through 1920 px, including both sides of the header breakpoint. Before and after screenshots and browser reports are in `.artifacts/unified-header/alauda-unified-header-evidence.zip`. The workflow run checked service creation, edit, and deletion, instance registration, focus restoration, mobile global controls, theme persistence, and context action changes across routes against the isolated SQLite database. Native Safari and a manual screen-reader run remain outside this browser check.

### Service Explorer validation

At 1440 × 900 with the same 100-service browser fixture, the prior layout showed 9 fully visible rows and the new explorer showed 18 in both themes. Row height went from 57 px including the divider to 36 px. The test fixture is injected by the browser test and does not ship with the app. The regression suite exercises 0, 1, 11, 50, 100, 1,000, and 10,000 services with the existing catalog cursors. It also covers duplicate names, incomplete topology, permissions, catalog errors, sorting, bulk selection, and state retention after a catalog event.

The production build, 125 frontend tests, and the Go suite passed. Browser checks compare the same viewport and fixture before and after and cover long names, tooltips, filters, keyboard interaction, both themes, and responsive widths down to 320 px. Screenshots and results are in `.artifacts/service-explorer/alauda-service-explorer-evidence.zip`.

The functional browser checks passed in Edge, Firefox, and Playwright WebKit. Axe found no violations in the checked Edge and WebKit states, including the open filter popover and Selection mode. Headless Firefox completed the light and dark base audits, but its page process exited during the open-popover audit. The separate Firefox functional run passed with the audit disabled. Both Firefox reports are retained with the screenshots.

### Compact Density validation

These measurements use the same browser fixtures and viewport for each pair in Microsoft Edge. Both themes produced the same desktop heights at 1440 × 900. The fixtures run only in Playwright.

| Case | Header before → after | Overview before → after |
| --- | ---: | ---: |
| 1440 × 900, no description, instances, monitoring, or events | 91 → 53 px | 434 → 234 px |
| 1440 × 900, long name and description, three instances, one endpoint, monitoring, and an event | 149 → 75 px | 316 → 234 px |
| 1280 × 900, configured service, 480 px explorer | 169 → 93 px | 316 → 315 px |
| 1280 × 900, configured service, 280 px explorer | 149 → 75 px | 316 → 234 px |
| 390 × 844, configured service | 211 → 111 px | 490 → 351 px |

The 53 px header comprises a 28 px action row, 12 px padding at the top and bottom, and a 1 px bottom border. In the empty desktop case, Monitoring and Recent activity each shrank from 151 to 64 px. Resizing the explorer from 480 px to 280 px in the same 1280 px viewport changed the detail width from 505 px to 705 px and moved Availability and Monitoring from one column to two.

The production build, 128 frontend tests, and `go test ./...` passed. Regression assertions cover count placement across tabs, activity and monitoring empty messages, and percentage suppression for Unknown and Disabled when the summary lacks evidence. The browser fixture adds Healthy and configured monitoring, long names, both themes, mobile tab scrolling by keyboard, and dialog focus restoration. The lowest measured contrast in the checked text, status, and accent pairs was 4.969:1 in light and 5.705:1 in dark.

Edge, Firefox, and Playwright WebKit passed the functional browser checks with zero browser console warnings or errors in those runs. Axe reported zero violations in the scoped light and dark detail views on Edge and WebKit. The headless Firefox page process exited during its axe run. Firefox then passed the functional assertions and captures with axe disabled. Native Safari and manual screen-reader verification remain pending. The captures, fixture runner, measurements, and reports are in `.artifacts/compact-detail/alauda-compact-detail-evidence.zip`.

### Semantic Status System validation

The production build, 138 frontend tests, and `go test ./...` passed. Regression fixtures check all four primary health states, Disabled, an unexpected value, and a service without monitoring. Execution, incident lifecycle, severity, configuration, and credentials are tested as separate domains. The filter tests cover both input methods, focus retention, cancellation, option selection, and chip removal.

| Minimum measured contrast | Light | Dark |
| --- | ---: | ---: |
| Text in badges or on normal, hover, and selected surfaces | 5.493:1 | 6.820:1 |
| Indicators on normal, hover, and selected surfaces | 4.344:1 | 4.680:1 |

The supplied palette met all measured thresholds without token adjustments. At 1440 × 900, the Service Explorer rows measured 36 px, the entity header 53 px, and the Unified Contextual Header 56 px in both versions. The fixtures were injected at test time. Browser checks passed in Edge, Firefox, and Playwright WebKit, including a mobile-width popover and a grayscale capture. Axe reported zero violations in the scoped Explorer, entity detail, and filter UI in Edge and WebKit for both themes. The Firefox run covered functional checks. Native Safari and manual screen-reader verification remain pending. The comparative captures, runner, contrast measurements, and reports are in `.artifacts/semantic-status/alauda-semantic-status-evidence.zip`.
## Consumer Insights

Overview uses a responsive one- to three-column grid for its discovery indicators, short ranked lists, and a consumer identification donut. Consumer classifications, coverage, and discovery activity use neutral or informational colors independently of service health.

Incoming and outgoing relationships share a four-column table with identity, classification, last discovery, and a right-aligned, tabular count. Dates expose first and last observation on hover and focus. Temporal bounds filter the last observation, while relationship counts remain cumulative. Disabled tracking, absent activity, and an empty filtered result have distinct messages. Warnings appear only when stored counts report unattributed discoveries.

## Health Monitoring

The Dashboard uses the service monitoring projection from the authenticated
health snapshot for its donut and category bars, including uncategorized
services. Service monitoring coverage counts registered services with active,
applicable checks. The separate 24-hour availability value uses observed
history and discloses temporal coverage. Consumer reports remain distinct from
Core health evidence. Configuration and historical detail stay in the existing
workspaces.

Health check creation and editing share a 960×680px dialog constrained by the viewport. On screens at least 900px wide, the form takes 60% and the diagnostics panel takes 40%. Each column owns its scroll area and the header and action footer remain visible. Below 900px the panels appear as keyboard-accessible Configuration and Test diagnostics tabs. A completed test updates the diagnostic tab label and leaves the active tab in place. Below 600px the dialog nearly fills the viewport and the fields stack vertically.

Shared dialogs ignore backdrop clicks. With unsaved changes, Escape keeps the editor open and Cancel or Close asks for confirmation. Saving blocks dismissal until the operation finishes. Manual test results leave the form's dirty state unchanged. Switching the tested configuration marks its prior result as stale. Execution stage badges distinguish denial, timeout, failure and skipped operations. Use the network latency field only when the executor measured an actual TCP connection.

The service Health view presents a compact checks table. Discovery, reachability, functional health, and reported observations have separate meanings. Use the shared status indicators for observations, Pending when a check has yet to run, and Unknown after expiration. The availability summary includes coverage so gaps in monitoring remain visible. See [Health Monitoring Engine](HEALTH_MONITORING.md).

## Service category identity

Use the category's icon and palette token in service references, grouped explorer rows, entity headers and topology nodes. Use the category name as visible text whenever it identifies a group or document section. Category colors affect icons only. Selection and health keep their existing roles and tokens. The Categories editor uses the server's icon and color catalogues. See [Service Categories](SERVICE_CATEGORIES.md).

## Workspace scroll

The authenticated shell occupies one viewport with a `100vh` fallback for `100dvh`. The header stays above the workspace and the sidebar navigation scrolls between the brand and footer only if it needs more space. Dashboard, Environments, Health, Health Results, Incidents, Alerts, Events, Categories, and Security use one vertical workspace. In Services, the workspace grid gives the catalog results and the detail tab body separate vertical viewports. The filters, catalog pagination, entity header, and tabs remain outside those scrollports. Compact layouts show the active panel in the same viewport. Tables use horizontal overflow when necessary and keep their height in normal page flow. Dialog and drawer header and footer remain outside the body viewport. The Topology canvas retains its original pan, zoom, and fullscreen behavior.

`ScrollArea` owns an explicit viewport and forwards its ref and scroll events. OverlayScrollbars 2 and the official React integration enhance only these regions. Handles use the scrollbar palette, grow from 6px to 8px on interaction, and can fade after 850ms. Native scrolling remains available in forced-colors mode and when the integration cannot initialize. Browser keyboard and touch scrolling continue to operate on the same viewport.

## Service cockpit

Show service structure in the entity header. Use three operational indicators and two independently sized card columns on wide detail panels. Use a 65/35 split from 1200px and a 60/40 split from 900px. Stack the cards below 900px. Gate these layouts on the service detail panel's width. Overview uses the detail scrollport for all cards. Use Relationships for filterable tables and the Topology tab for the full-height graph. [Service cockpit data and routes](SERVICE_COCKPIT.md)

## Date, time, and range controls

React Aria supplies the calendars, segments, validation hooks, focus handling, and popovers. Alauda wraps those primitives as `DatePicker`, `TimePicker`, `DateTimePicker`, `DateRangePicker`, `TimeRangePicker`, and `TimeZoneSelector`. Use English `en-GB` formatting with abbreviated months and a 24-hour clock. Preserve seconds when the value has them. Calendar popovers render above scrollports and can stay within an existing modal's focus scope.

Health Results retains **All time** as its default. Absolute ranges retain legacy `from` and `to` URL parameters and preserve their instants on refresh and when switching the display zone. The picker also accepts the existing open-ended queries. Relative ranges use `timeRange` and `timeZone` in the console URL. The console sends the existing UTC `from` and `to` parameters to the results API. The relative anchor stays stable while paging and is recomputed on refresh. Applying a new range clears the page token and keeps the other filters. Calendar edits stay local until **Apply range** and obsolete requests are canceled.

Elapsed presets use fixed durations. Today, This week, and This month start at local or UTC midnight according to the selected zone and end at the query time. Weeks start Monday. Yesterday runs from the preceding midnight through the last millisecond before today's midnight, including 23- and 25-hour days. `@internationalized/date` resolves calendar boundaries and checks wall-clock times. A newly entered ambiguous or skipped local time requires a correction or UTC. An absolute timestamp restored from a link keeps its exact instant even during a repeated hour. The local/UTC preference is browser-local. The `local` value in a shared relative URL uses the viewer's local timezone.

The compact Topology filter reuses the relative labels for the three periods the existing endpoint supports. The other operational screens retain their current temporal behavior. Availability summaries still use their existing server windows, and discovery activity sorts, filters, and timestamps retain their existing meanings.

### Validation

The frontend suite covers UTC conversion, daylight-saving transitions, leap days, legacy URLs, Apply and Cancel, paging, and relative refresh. Browser checks used a disposable registry with 211 services and persisted health results. Edge, Firefox, and Playwright WebKit covered independent service scrollports and the Health Results range picker. Edge also covered forced-colors native scrolling and a narrow result drawer. The desktop checks used 1280×720, 1366×768, 1920×1080, and 2560×1440. Equivalent CSS viewport sizes exercised the responsive layout at 125% and 150%; native browser zoom and Safari were outside this run.
