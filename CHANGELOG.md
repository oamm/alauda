# Alauda changelog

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
