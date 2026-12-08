# HTTP registry API compatibility

Contract: GET and PUT /api/v1/settings/tls/http-api require an unrestricted human
administrator over native or verified proxy HTTPS (or the existing explicitly
configured HTTP-only administration origin). PUT replaces {revision, allowHttp,
allowedHttpNetworks, confirmed}; enabling access or adding ranges requires
confirmed=true. A stale revision is 409, invalid networks are 400, and unavailable
listener capability is 409. Reads and writes are no-store. This policy is
independent of outbound network authorization and does not change Agent transport.

A dedicated deployment-owned HTTP listener shares existing authenticated registry
handlers. Every request reads the committed application setting; there is no
per-connection authorization cache. Only explicitly enumerated registry discovery,
catalog reads, instance registration/deregistration and bound health reporting
operations are eligible. Administrative and monitoring configuration writes,
Connect RPC, browser sessions, Agents, secrets and certificates are excluded.
Existing authentication, resource/environment authorization and registry writer
restrictions apply after HTTP admission. The main explicitly HTTP-only listener
retains its previous behavior.

Only RFC1918 IPv4 and RFC4193 IPv6 source ranges may be configured. Universal,
public, loopback, link-local and ambiguous addresses are rejected. IPv4-mapped
addresses are normalized. A trusted proxy must overwrite forwarding headers;
validated chains are walked from the socket towards the first untrusted peer.
Missing or ambiguous source evidence fails closed. Forwarding headers from
untrusted sockets confer no authority. HTTPS ingress on the primary listener
retains its independent verification.

Source IP restrictions provide neither encryption nor cryptographic client
identity. HTTPS with provisioned client trust remains recommended.

## Configuration, persistence and migration

The actual keys follow the existing server configuration:

```yaml
server:
  address: 0.0.0.0
  port: 9700
  tlsMode: auto
  tlsHosts: [alauda.internal]
  tlsDirectory: /data/tls
  publicBaseURL: https://alauda.internal:9700
  httpPort: 9701
  api:
    allowHttp: false
    allowedHttpNetworks: []
```

- `REGISTRY_HTTP_PORT` overrides the infrastructure listener port; 0 disables it.
  Existing standalone installations default to 0, so an upgrade does not open a
  new socket. The Docker image, example YAML and development launcher provision
  9701 as a denied-by-default capability. Binding failure or a port collision
  leaves the primary transport running and reports HTTP capability unavailable.
- `REGISTRY_API_ALLOW_HTTP` and `REGISTRY_API_ALLOWED_HTTP_NETWORKS` (comma-separated)
  override YAML **bootstrap values only**. They do not enforce or overwrite the
  stored policy on subsequent startups.
- The first successful startup inserts `http_api_transport` into the existing
  `application_settings` table with revision 1. ON CONFLICT leaves existing
  settings intact, including intentionally empty networks. No new tables or
  destructive SQL migration is required. SQLite and PostgreSQL share this path.
- Saves use the existing transaction, compare-and-swap revision and audit
  infrastructure. Policy and audit commit together. No separate in-memory apply
  step can diverge from persistence. Every admitted HTTP request reads the
  committed record with a two-second query deadline. Unavailable or invalid
  persistence denies compatibility traffic; it never restores bootstrap access.
- Policy updates require no restart; listener ports and socket/proxy boundaries
  require an operator deployment change and restart.
- HTTP-only installations keep the primary listener's existing behavior. Choosing
  HTTP-only remains an explicit transport configuration, separate from this
  registry-only compatibility policy. Its administrative origin protections
  remain intact.
- Existing TLS/certificate activation, confirmation, rollback and persistence
  remain the authority for the primary transport. Enabling compatibility never
  changes certificate sources, HTTPS endpoints, or Agent enrollment.

The validation action `POST /api/v1/settings/tls/http-api/validate` canonicalizes the
complete proposed network list without saving it. The UI uses this action for
inline add/edit validation; invalid entries block Save. It accepts the policy
change shape (only the network list is needed for validation) and returns
`{allowedHttpNetworks: [...]}`. Successful PUT responses describe the committed
policy, local listener capability, primary transport, bootstrap values and source.
An application key cannot administer this policy, even with an admin scope.
Enabling or expanding active access requires explicit confirmation. Empty active
lists deny every request. Disabling keeps the stored ranges for later reuse.

## Eligible operations

| Method | Existing route |
|---|---|
| GET | /api/v1/services |
| GET | /api/v1/services/{service} |
| GET | /api/v1/services/{service}/instances |
| GET | /api/v1/services/{service}/instances/{instance} |
| GET | /api/v1/services/{service}/instances/{instance}/endpoints |
| GET | /api/v1/environments |
| GET | /api/v1/environments/{environment} |
| GET | /api/v1/environments/{environment}/services |
| GET | /api/v1/environments/{environment}/services/{service} |
| GET | /api/v1/discovery/{service} |
| GET | /api/v1/discovery/{service}/resolve |
| GET | /api/v1/health/status |
| POST | /api/v1/services/{service}/instances |
| DELETE | /api/v1/services/{service}/instances/{instance} |
| POST | /api/v1/health/reports |

Names use the existing bounded registry key format. Encoded/ambiguous paths,
other methods, trailing path operations, Connect RPC, configuration creation
(including services/environments), active monitoring administration and manual
check execution are denied on the compatibility listener. These operations
remain available over the existing secure transport to authorized callers.
HTTP admission strips browser cookies; SDK bearer authentication and all existing
scope/environment/registry-writer/reporter-binding checks remain mandatory.

## Reverse proxy and source attribution

The compatibility listener reuses `server.trustedProxies` from deployment
configuration and the existing TLS ingress proxy CIDR parser. That boundary is
read-only in the compatibility editor. When no proxy boundary covers the socket
peer, only that actual peer is used; forwarded headers are ignored. For a trusted
peer, require one `X-Forwarded-Proto: http` header and one bounded
`X-Forwarded-For` chain. Reject ambiguous competing Forwarded/X-Real-IP headers.
Walk the chain from the socket backwards, stopping at the first untrusted IP;
never authorize the proxy itself when no independent client source is present.
The proxy must overwrite client-supplied forwarding metadata and be isolated by
the operator. Requests claiming HTTPS on this secondary listener are denied;
the primary external-TLS listener retains its existing HTTPS origin, proxy and
client-IP verification and continues to serve legitimate HTTPS traffic.

Do not authorize a NAT gateway or Docker bridge as a substitute for unknown
original sources. A network device that masks clients can collapse source
identity; Core cannot reconstruct information that infrastructure discards.

## Deployment examples

Keep the database volume **and existing TLS storage** persistent. Existing
container recreation does not dynamically publish new host ports. `EXPOSE 9701`
is image metadata, not a host port mapping. The main Compose file keeps its
existing host mappings; optional bootstrap environment entries do not replace
persisted settings.

For a standalone container, the operator can explicitly add a private host bind
when creating the deployment (substitute an actual private interface):

```sh
docker run --name alauda \
  -p 192.168.10.20:9700:9700 \
  -p 192.168.10.20:9701:9701 \
  -v alauda-data:/data \
  -e REGISTRY_TLS_MODE=auto \
  -e REGISTRY_TLS_HOSTS=alauda.internal \
  -e REGISTRY_PUBLIC_BASE_URL=https://alauda.internal:9700 \
  -e REGISTRY_HTTP_PORT=9701 \
  YOUR_EXISTING_ALAUDA_IMAGE
```

This is a deployment example, not an instruction to recreate an existing
production container without preserving its complete command, mounts, networking,
certificates and configuration. Use the existing deployment procedure. Then open
TLS & Certificates over trusted HTTPS, configure the exact private client
networks, confirm the risk and Save & Apply.

For Compose, add the corresponding private mapping to an operator-owned override:

```yaml
services:
  registry:
    ports:
      - "192.168.10.20:9701:9701"
```

For Kubernetes or reverse proxies, expose the separate registry-only port only to
approved private infrastructure and preserve original source evidence. Listener
availability in the UI confirms only the local bound socket. Docker host
publication, DNS, external reachability and firewall rules cannot be discovered
reliably from Core and must be verified separately.

Local development: `scripts/run-app.ps1 -HttpPort 9701` or
`scripts/dev.sh --http-port 9701` selects the capability; 0 disables it.
These remain development utilities, not production deployment procedures.

## SDK compatibility

The inspected .NET SDK in `D:/Git/lynx/packages/Alauda` accepts absolute HTTP and
HTTPS BaseAddress values, preserves the chosen scheme, disables automatic
redirects and uses normal certificate/hostname validation. Optional private CA
trust is explicitly HTTPS-only and does not bypass verification. No SDK change
is necessary. Administrative SDK operations excluded from the table above must
continue using HTTPS. The SDK's unencrypted credential warning does not provide
confidentiality.

## Audit and revocation

Complete successful replacements audit before/after non-secret source policy,
actor and revision in the same transaction. Application failures record a
sanitized failure event when audit persistence is available. Denials record
only effective source, reason category and observed revision where available,
at most once per minute per Core to bound unauthenticated audit volume. Early
route/source denials have no policy revision (0) because no policy was read.
No headers, credentials or payloads are recorded.

A request already admitted before a restrictive commit may finish. Every later
admission reads the new record, even on a pooled socket and across Core instances
sharing the database. This deliberately adds one bounded settings read per
eligible compatibility request rather than a permissive cache propagation window.
HTTPS and Agent traffic are unaffected by compatibility revocation.

## Residual risk

HTTP exposes bearer credentials and registry payloads to parties able to observe
or alter traffic on the approved network. Source addresses are not cryptographic
identity. A compromised authorized host or trusted proxy can abuse its permitted
reachability; all normal authentication/resource checks still apply. Prefer HTTPS
with system or explicitly provisioned CA trust. No external reachability or
production configuration is implied by local integration tests.
