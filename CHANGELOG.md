# Alauda changelog

## [0.5.0](docs/releases/v0.5.0.md) — 2026-12-05

### Added

- Service Cockpit puts discovery totals, top consumers, discovered services, availability, monitoring, and recent activity in a compact Overview.
- Dedicated Relationships and Topology tabs support direct links. Relationships adds server-side search, sorting, pagination, and last-observed filters. Topology keeps the current graph in fullscreen and adds pausable direction animations.
- Health check tests show execution stages, the effective target, policy decisions, network reachability, and protocol results in a fixed diagnostics panel.

### Changed

- Standardize workspace scroll areas, date and time controls, and relative and absolute time ranges in Health Results.
- Keep modal actions visible and protect unsaved changes from accidental dismissal.
- Report observed availability separately from monitoring coverage. A blocked or unexecuted check leaves reachability unverified.

## [0.4.1](docs/releases/v0.4.1.md) — 2026-12-04

### Fixed

- Normalize IPv4-mapped resolver results before matching expected DNS A records on Linux. AAAA record matching retains IPv6 literals.

## [0.4.0](docs/releases/v0.4.0.md) — 2026-12-04

### Added

- Explore observed discovery relationships in an interactive service topology with direction, depth, recency, and external consumer filters.
- Configure protocol-specific health checks, test them before saving, and apply policies at service, environment, or instance scope. Inspect direct and application-reported observations separately.
- Group and filter the Service Explorer by category. Manage custom categories and classify services individually or in bulk.
- Seed 12 protected system categories, classify existing services conservatively, and provide an administrative classification command with a dry-run default.

### Changed

- Apply destination policies, TLS validation, and sanitized diagnostics to health checks. Review `health.allowedNetworks` before upgrading deployments that monitor private targets.
- Use category icons for service identity while preserving the independent health indicators in the console and topology.

## [0.3.0](docs/releases/v0.3.0.md) — 2026-12-04

### Added

- Record successful discovery counts and last discovery timestamps for each service and environment. Filter and sort services by discovery activity.
- Accept optional consumer identity headers on discovery requests. Record first and last observations, relationship counts, and identification coverage without requiring consumer registration.
- Expose paginated incoming and outgoing discovery relationships through environment-scoped administrative endpoints.

### Changed

- Introduce a unified contextual header, a compact Service Explorer, denser entity details, and consistent status indicators across the console.
- Add Discovery Insights and Consumer Insights to Service Overview in both themes.
- Batch discovery and attribution updates with atomic counters, retry receipts, and configurable limits on SQLite and PostgreSQL.

## [0.2.0](docs/releases/v0.2.0.md)

- Added protocol-aware endpoint kinds, the ability to reuse deleted service names, and support for SQLite or PostgreSQL deployments.

## 0.1.0

- Initial tagged release.
