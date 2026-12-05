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
| [ServiceExplorer.tsx](../web/src/components/ServiceExplorer.tsx), [CatalogRow](../web/src/components/ui/catalog-row.tsx), and [service-explorer.css](../web/src/components/service-explorer.css) | Compact catalog, toolbar, filters, batch selection, and keyboard navigation |
| [OperationalWorkspace.tsx](../web/src/components/OperationalWorkspace.tsx) and [Cards.tsx](../web/src/components/Cards.tsx) | Dashboard metrics and summaries, Incidents, Alerts, and Events |
| [EnvironmentsWorkspace.tsx](../web/src/components/EnvironmentsWorkspace.tsx) and [EnvironmentForm.tsx](../web/src/components/EnvironmentForm.tsx) | Environment table and editing |
| [HealthWorkspace.tsx](../web/src/views/HealthWorkspace.tsx), [HealthResultsPage.tsx](../web/src/components/HealthResultsPage.tsx), [ServiceHealthView.tsx](../web/src/components/ServiceHealthView.tsx), and [HealthCheckForm.tsx](../web/src/components/HealthCheckForm.tsx) | Global and service health, check management, and execution results |
| [SecurityWorkspace.tsx](../web/src/components/SecurityWorkspace.tsx) | Users, tokens, application keys, and sessions with the existing permission checks |

## Tokens

Use `--page-bg` for the workspace, `--surface` for panels and overlays, `--surface-muted` for secondary regions such as table headers, and `--surface-hover` for interaction. Use `--accent` and `--selected` for navigation and selection. Primary buttons use the action palette, including a blue background and white label in dark mode.

Use the `--type-*` tokens for text roles. Use `--font-mono` for addresses, identifiers, protocol values, and code. The spacing scale is 4, 8, 12, 16, 20, 24, 32, 40, and 48 px. Standard controls have a 36 px base height. Panels and floating menus have an 8 px radius. Centered dialogs have a 12 px radius and 440, 560, or 720 px widths, bounded by the viewport.

Meaningful states use the Semantic Status System. A configured or enabled resource uses the informational palette. Health uses the actual aggregate or instance state. Instances without configured checks show **Not configured** in Monitoring and **Unknown** in Status when no health result exists. Availability is a separate metric.

### Contrast

The palette was measured with the WCAG relative luminance formula across 37 foreground and background pairs per theme. Text combinations use a 4.5:1 threshold. Focus indicators and visible form-control boundaries use a 3:1 threshold.

| Token | Original | Applied | Reason |
| --- | --- | --- | --- |
| Light muted text | `#64748B` | `#617188` | Contrast on the secondary surface increased from 4.344:1 to 4.536:1 |
| Light control border | `#CBD5E1` reference strong border | `#848E9A` | The interactive border reaches 3.035:1 on the secondary surface |
| Dark control border | `#475569` reference strong border | `#718097` | The interactive border reaches at least 3:1 on the dark surfaces used by controls |

The control border is a dedicated token. The specified strong border remains available for layout separation. Focus indicators use a 2 px ring with a 2 px offset. Motion respects the operating system preference.

## Shared patterns

- Use the Unified Contextual Header for route identity and section-wide actions. Use a single primary action per action region. Use `ActionMenu` when a row has several secondary actions.
- Use `Card` or `Workspace` as the panel boundary. Use `Table` for tabular data and its local overflow container. Mark numeric columns with `numeric` for end alignment and tabular figures.
- Use `FormField` for control labels, hints, and field validation. `DialogForm` keeps long forms scrollable between the fixed title and actions. Keep failed operations open with their values and error feedback.
- Use `ConfirmationDialog` for destructive catalog operations. Identify the resource and put initial focus on Cancel. Security keeps one-time credential disclosure inside the existing creation dialog.
- Use `notify` for transient results. Success and information last five seconds, warnings last eight, and errors persist until dismissed. The countdown pauses while the notification has pointer hover or keyboard focus. Persistent failures belong in an inline `Alert`.
- Use `LoadingState`, `Skeleton`, and `EmptyState` for initial loading and empty views. Existing data remains visible during a catalog refresh.

## Unified Contextual Header

Every console route uses a single 56 px header above the scrolling workspace. The breadcrumb supplies the current heading and names the main landmark. Use real route ancestors and the selected resource name when there is a resource route. Service tabs keep their own navigation inside the detail panel. The Environments collection uses its route label while the global selector shows the selected scope.

Route components register section-wide actions with `ContextualAction` through the shell's shared slot. They retain ownership of handlers, loading state, permissions, and dialogs. The header draws a separator when the slot has an action. Use `Breadcrumb`, `Tooltip`, `Button`, `IconButton`, `Select`, and `ActionMenu` for the shared interaction patterns. The `PageHeader` exports in `ui/layout.tsx` and `OperationsUI.tsx` and their layout rules have been removed.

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

`EntityDetailHeader` places the icon directly on the panel surface and shows the entity name, health, and actions. Render a description only when the entity provides one. In Services, `EntitySummary` shows Environments, Instances, and Endpoints once in Overview. The summary uses three equal columns, a 36 px minimum height, a secondary surface, and tabular figures. Labels and values stack within each column in narrow panels. On the other service tabs the same counts appear only as compact header metadata.

Overview uses a 16 px gap between the summary, the Availability and Monitoring region, and Recent activity. Availability and Monitoring share equally sized columns when the detail panel's content box reaches 640 px. The container query follows the actual panel width as the explorer is resized. The tab strip retains local horizontal scrolling when its titles exceed the available width.

Availability uses the API's 24-hour, 7-day, and 30-day summaries. Overview displays a percentage when the window has incident or downtime evidence, or when an enabled check and a known current health state provide monitoring evidence. The API does not expose sample coverage per window. Without evidence the UI displays **No data** in muted, normal-weight text.

| `EmptyState` variant | Use | Presentation |
| --- | --- | --- |
| `page` | A full page or collection with no resources | Centered, 32 px padding and icon, 16 px title, 13 px description, optional primary action |
| `section` | An operational section with no entries, such as Instances or Endpoints | Left aligned, 16 px padding, 20 px icon, 14 px title, 13 px description, optional contextual action |
| `inline` | An informational section with no data, such as Overview monitoring or recent activity | One 13 px message with a 16 px icon, 8 px gap and vertical padding, no decorative container |

The service, instance, endpoint listing, health configuration and result drawers, incident detail, expanded event messages, and Security's one-time disclosure use the compact pattern. Environments and Alerts expose edit forms as their entity-level surfaces. Use standard dialog density for editing and confirmation. Login, Dashboard metrics, and full-page empty views use their own patterns. The Service Explorer uses the empty-state presentation without a variant.

### Discovery Insights

Place the compact Discovery Insights section immediately after the existing service summary. Use a neutral foreground, tabular counters, and a tooltip for the full localized timestamp. The information grid has one column in narrow panels, two at 420 px, and three at 640 px. Discovery activity uses text labels. Health keeps its distinct status indicator.

## Semantic Status System

The five roles describe presentation. Success marks a positive outcome or healthy condition, Warning indicates attention or degraded operation, Danger marks failure or critical severity, Information describes activity or lifecycle changes, and Neutral covers unknown, inactive, and indeterminate states.

Each palette defines independent text, indicator, background, and border tokens in `design-tokens.css`. The columns list those values in that order. Information uses the `--info-*` prefix. Status indicator stroke width is 1.75 px throughout.

| Role | Light text / indicator / background / border | Dark text / indicator / background / border |
| --- | --- | --- |
| Success | `#166534` / `#15803D` / `#DCFCE7` / `#BBF7D0` | `#86EFAC` / `#4ADE80` / `#052E16` / `#166534` |
| Warning | `#92400E` / `#B45309` / `#FEF3C7` / `#FDE68A` | `#FCD34D` / `#FBBF24` / `#451A03` / `#92400E` |
| Danger | `#991B1B` / `#DC2626` / `#FEE2E2` / `#FECACA` | `#FCA5A5` / `#F87171` / `#450A0A` / `#991B1B` |
| Information | `#1D4ED8` / `#2563EB` / `#DBEAFE` / `#BFDBFE` | `#93C5FD` / `#60A5FA` / `#172554` / `#1E40AF` |
| Neutral | `#475569` / `#64748B` / `#F1F5F9` / `#E2E8F0` | `#CBD5E1` / `#94A3B8` / `#1E293B` / `#475569` |

| Domain | State, role, and symbol |
| --- | --- |
| Health | **Healthy** → Success / CircleCheck. **Degraded** → Warning / TriangleAlert. **Unhealthy** → Danger / CircleX. **Unknown**, absent, or unspecified → Neutral / CircleHelp. The API's **Disabled** → Neutral / CircleMinus. |
| Monitoring | Configured → Information / Info. Not configured → Neutral / CircleMinus. Instance rows can display the configured check count. The Health Status column uses the instance health state independently. |
| Configuration | Enabled → Information / Info. Disabled → Neutral / CircleMinus. Used for environments, instances, endpoints, checks, alert policies, and notification channels. |
| Incident lifecycle | Open → Warning / TriangleAlert. Resolved → Information / CircleCheck. Resolved describes the incident lifecycle. Current service health comes from health data. |
| Incident severity | Critical and Error → Danger / CircleX. Warning → Warning / TriangleAlert. Info and Information → Information / Info. Missing severity in the incident table displays a dash. |
| Execution | A successful run → **Succeeded**, Success / CircleCheck. A failed run → **Failed**, Danger / CircleX. Missing results → **No result**, Neutral / CircleHelp. The check catalog and results filters preserve their existing `healthy`, `unhealthy`, and applicable `unknown` values. The check catalog offers the three result values its API accepts. |
| Security | Active → Information / Info. Disabled, Expired, and Revoked → Neutral / CircleMinus. A recorded revocation supplies the Revoked label. |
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

In Service Overview, the Discovery Insights summary uses a responsive one- to three-column grid for last discovery, total discoveries, and known consumers. Discovery activity sits below the timestamp as muted metadata. Consumer classifications, coverage, and discovery activity use neutral or informational colors independently of service health.

Incoming and outgoing relationships share a three-column table with an identity, last discovery, and a right-aligned, tabular count. Dates expose first and last observation on hover and focus. The incoming view shows a 6px progress bar only when coverage can be calculated, with counts below it. Disabled tracking, absent activity, and an empty filtered result have distinct messages. Warnings appear only when stored counts report unattributed discoveries.

## Health Monitoring

The Configure health check dialog uses the complex dialog width and an 85dvh height limit. The header and footer stay visible while the form body scrolls. Select the provider in General, then configure the registered target and the fields defined by that provider. Form fields use two columns on wide layouts and one column on mobile. The Test check action shows a sanitized result with the execution source and verification level.

The service Health view presents a compact checks table. Discovery, reachability, functional health, and reported observations have separate meanings. Use the shared status indicators for observations, Pending when a check has yet to run, and Unknown after expiration. The availability summary includes coverage so gaps in monitoring remain visible. See [Health Monitoring Engine](HEALTH_MONITORING.md).

## Service category identity

Use the category's icon and palette token in service references, grouped explorer rows, entity headers and topology nodes. Use the category name as visible text whenever it identifies a group or document section. Category colors affect icons only. Selection and health keep their existing roles and tokens. The Categories editor uses the server's icon and color catalogues. See [Service Categories](SERVICE_CATEGORIES.md).
