# Runtime HTTP API compatibility — delivery report

Implemented locally; no production deployment, host-port publication, release,
tag, or production configuration changes were performed.

## Implementation and runtime behavior

The original server selected HTTP or HTTPS on one primary socket. TLS changes
already used the existing certificate/activation manager; registry consumers had
no independent source-restricted HTTP option. The .NET SDK accepts HTTP URLs and
does not require a server-side scheme workaround.

Core now supports a deployment-provisioned secondary HTTP listener sharing the
same authenticated registry handlers. A small inbound admission helper performs
explicit method/route and private-source matching; it is independent of the
outbound network evaluator. Every eligible request reads the committed policy
with a bounded query timeout. Pooled sockets have no cached HTTP authorization.

- HTTPS and certificate activation remain unchanged.
- HTTP compatibility defaults to disabled, with an empty source list.
- Enabling without source networks still denies every HTTP request.
- Only the documented registry catalog/discovery, instance registration/removal
  and bound health-report operations are eligible. All existing scope,
  environment, writer and reporter restrictions still apply.
- Browser cookies, management UI, administration, security, secrets,
  certificates, Agent endpoints, active monitoring configuration and Connect RPC
  are excluded.
- IPv4/IPv6 hosts and CIDRs normalize canonically, including mapped IPv4.
  Validation permits only complete RFC1918/RFC4193 ranges and rejects duplicates,
  malformed, universal, public, loopback and link-local ranges.
- Trusted proxy boundaries reuse the existing ingress CIDR parser. The dedicated
  listener uses deployment proxy settings, requires trustworthy original HTTP
  source evidence, and walks chains from the socket to the nearest untrusted
  client. Untrusted forwarding headers confer no authority.
- Successful complete replacements and their before/after audit commit together
  under compare-and-swap revision control. Invalid/failed updates leave the old
  policy intact. There is no independent runtime application cache to diverge.
- Shared-database Core instances read the same committed setting on each request.
  Database failure fails closed. Already-admitted operations may finish; later
  admissions use the restrictive commit, including on the same TCP connection.
- Denial audit sampling is bounded to one record per minute per Core, with no
  credentials, headers or payloads. Failed application events are sanitized.

## Configuration and migration

See [exact supported configuration and operations](HTTP_API_COMPATIBILITY.md).

| Setting | Ownership / precedence |
|---|---|
| server.httpPort / REGISTRY_HTTP_PORT | Infrastructure; restart to change listener capability |
| server.address and server.port | Existing infrastructure-owned primary bind |
| server.trustedProxies | Operator-owned source boundary for the compatibility listener |
| server.api.allowHttp / REGISTRY_API_ALLOW_HTTP | Bootstrap only; persisted application policy wins |
| server.api.allowedHttpNetworks / REGISTRY_API_ALLOWED_HTTP_NETWORKS | Bootstrap only; persisted application policy wins |
| Existing TLS activation/certificate settings | Existing authority and persistence, unchanged |

The idempotent initialization adds one document under
application_settings.http_api_transport at revision 1. No new tables, entities,
or SQL schema migration is needed. Existing intentionally empty persisted lists
are not reseeded. Updates survive closing/reopening SQLite and subsequent
bootstrap initialization; the same persistence/CAS/audit contract passed against
PostgreSQL 16.

Existing standalone configurations leave the extra listener unbound (port 0)
until the operator explicitly provisions it. The Docker image, example YAML and
development launcher provision port 9701 as a denied capability. Docker EXPOSE
metadata does not publish it; existing Compose host mappings remain unchanged.
A bind failure or collision reports HTTP unavailable and preserves the primary
listener. A conflicting compatibility port cannot take over the primary socket.

Existing HTTP-only primary deployments retain their supported behavior, including
their explicitly configured administrative-origin protections. This compatibility
feature does not change the primary transport default or infer an externally
reachable endpoint. HTTPS remains recommended. Adding a host port/firewall rule
is an explicit operator infrastructure action, separate from runtime policy.

## API and UI

Added to the existing protected TLS settings API:

- GET /api/v1/settings/tls/http-api — committed policy, revision, bootstrap values,
  local capability, primary transport and configuration source.
- PUT /api/v1/settings/tls/http-api — complete atomic policy replacement;
  confirmation required when enabling or expanding active cleartext access.
- POST /api/v1/settings/tls/http-api/validate — server-side normalization without
  mutation.

These require an unrestricted human administrator and the existing secure or
explicit HTTP-only administrative transport. Application keys cannot manage the
policy. Responses use no-store. Stale revisions return 409. Invalid settings
return actionable 400 feedback; unavailable infrastructure returns 409 on enable.

The existing TLS & Certificates page now contains the toggle/warning, compact
add/edit/remove source rows, inactive preserved entries, saved effective summary,
actual local listener information, explicit expansion confirmation and
Save & Apply. Failed saves preserve the draft and focus/scroll the feedback into
view. The summary describes saved policy, not proposed changes or unverified
external reachability. Shared Card, Switch, FormField, Input, Button, Checkbox,
Alert and StatusIndicator components and existing light/dark semantic tokens are
reused. No new UI dependencies or navigation were added.

## Modified files

This task's changes (other pre-existing working-tree changes were preserved):

- Admission: internal/httpaccess/policy.go and policy_test.go.
- Configuration: internal/config/config.go, http_api.go and http_api_test.go.
- Persistence: internal/storage/http_api.go and http_api_test.go.
- Listeners: internal/server/server.go and http_api_test.go.
- Administration/contract: internal/api/http_api.go, http_api_test.go, router.go,
  openapi.go and the existing server_tls_test.go registration call.
- Shared proxy parsing: internal/servertls/ingress.go and
  transport_validation.go.
- UI: web/src/components/HTTPAPISettings.tsx, HTTPAPISettings.test.tsx,
  http-api-settings.css, ServerTLSSettings.tsx and ServerTLSSettings.test.tsx.
- Deployment/development: Dockerfile, config.example.yaml, docker-compose.yml,
  scripts/run-app.ps1 and scripts/dev.sh.
- Documentation: HTTP_API_COMPATIBILITY.md, this report, SERVER_TLS.md and
  SECURITY_ARCHITECTURE.md, THREAT_MODEL.md, SECURITY_DECISIONS.md,
  SECURITY_OPERATIONS.md.
- Saved API check: postman/collections/alauda-administration/HTTP API policy.request.yaml.
- Generated embedded Web bundle refreshed using the existing build/copy path.

No SDK source files were changed.

## Validation evidence

| Command / check | Actual result |
|---|---|
| go test -p 1 -json -count=1 ./... | Passed: 938 test/subtest pass records, 19 tested packages, zero failures |
| go test -race -p 1 -json -count=1 ./... | Passed: 938 test/subtest pass records, 19 tested packages, zero failures |
| Isolated PostgreSQL 16 for both complete Go runs | Enabled; storage/API contracts ran against PostgreSQL as well as SQLite |
| npm test | 339 tests across 35 files passed |
| npm run build | Passed; existing large-chunk advisory remains |
| npm run lint | Passed |
| postman collection lint postman/collections/alauda-administration | 30 requests scanned, no errors or warnings |
| PowerShell AST and bash -n for changed development scripts | Passed |
| git diff --check | Passed |
| Local rendered real-Core UI | Five viewport/theme cases passed, zero page errors |

Go regression coverage includes normalization/CIDR boundaries, mapped addresses,
empty/disabled policy, source spoofing, trusted/untrusted chains, exact operation
isolation, normal authorization after admission, invalid-save rollback,
transactional audit, stale/concurrent writes, file-backed restart persistence,
bootstrap precedence, port collision and bind failure, simultaneous verified
HTTPS and HTTP, IPv4/IPv6 source evidence through a controlled proxy, and
concurrent reads/updates. A single actual TCP socket to Core is held open across
enable, disable and network removal to verify per-request revocation.

The two existing optional tests TestLiveMonitoringTransports and
TestPostgresTransportAgainstLocalServers were skipped because their separate live
multi-protocol/TLS fixture environments were not configured. The new transport
and PostgreSQL persistence tests were not skipped.

The browser run used an isolated database, generated credentials and local Core;
native TLS was verified against its generated fixture CA before pinning that
fixture's public key for Chrome. No production browser session or external
provider was used. It exercised Save & Apply, reload persistence, invalid public
network feedback, a real concurrent stale-revision rejection with preserved draft,
and visible operation-error focus behavior.

Evidence:
- [Full Go events](../.artifacts/http-policy-postgres.jsonl)
- [Full race events](../.artifacts/http-policy-race-postgres.jsonl)
- [Web tests](../.artifacts/http-web-final.log)
- [Rendered validation](../.artifacts/http-policy-screenshots/validation.json)

## Responsive and theme results

| Viewport | Theme | Horizontal overflow | Nested content scrollers |
|---|---|---|---|
| 1920×1080 | Light | None | 0 |
| 1440×900 | Dark | None | 0 |
| 1366×768 | Light | None | 0 |
| 1024×768 | Dark | None | 0 |
| 390×844 | Light | None | 0 |

Screenshots:
- [Desktop light](../.artifacts/http-policy-screenshots/1920-light.png)
- [Desktop dark](../.artifacts/http-policy-screenshots/1440-dark.png)
- [1366px](../.artifacts/http-policy-screenshots/1366-light.png)
- [1024px](../.artifacts/http-policy-screenshots/1024-dark.png)
- [Mobile](../.artifacts/http-policy-screenshots/390-light.png)
- [Persistent save error](../.artifacts/http-policy-screenshots/save-error-visible.png)

## SDK findings and remaining limitations

Inspected D:/Git/lynx/packages/Alauda. BaseAddress accepts HTTP and HTTPS without
rewriting schemes; redirects are disabled; normal TLS identity verification and
explicit private-CA trust remain available. Administrative/monitoring SDK methods
outside the HTTP operation allowlist still require HTTPS.

Executed:
`dotnet test D:/Git/lynx/packages/Alauda.Tests/Alauda.Tests.csproj --no-restore`.
Result: 120 passed, one failed, none skipped. The existing
ProgrammaticOptInUsesFactoryAndRedactsCredentials test fails its
HasCleartextWarning assertion after its token assertion succeeds. The same test
fails alone with --no-build --no-restore --filter
FullyQualifiedName~ProgrammaticOptInUsesFactoryAndRedactsCredentials.
No SDK source was changed; the remaining failure concerns warning logging, not
scheme acceptance. Evidence: [SDK log](../.artifacts/http-sdk-tests.log) and
[isolated reproduction](../.artifacts/http-sdk-isolated.log). An actual .NET SDK
process calling the running Core fixture was not exercised.

No Postman CLI request run or cloud publication was performed; actual HTTP
behavior is covered by the tracked Go integration tests. The saved request was
linted.

Production reachability, Docker host-port publication, external firewalls,
real proxy configuration, NAT source preservation and native remote IPv6
reachability were not changed or verified. Core reports only locally detectable
listener capability. Operators must explicitly provision a distinct HTTP port
where it is absent and separately verify client reachability.

The deliberate behavior change is permission to use selected registry operations
over HTTP from explicitly authorized private sources. This does not provide
encryption or cryptographic source identity. Prefer HTTPS with trusted
certificates. Existing authentication, authorization, environment boundaries,
outbound network policy semantics, Agent security, certificate verification,
protected destinations, SSRF/rebinding defenses and credential handling remain
unchanged.
