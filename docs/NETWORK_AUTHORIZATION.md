# Network authorization and migration

Alauda uses one revisioned network policy snapshot for Core checks, provider
authentication, development secret resolution, static diagnostics and Agent
preflight. Settings remain on **Administration → Security → Network policies**.

## Precedence

1. Mandatory protected destinations and purpose/executor requirements.
2. Operator network ceilings and `health.allowedPorts`, when configured.
3. Applicable explicit Deny rules.
4. Destination eligibility: an enabled managed CIDR, or an exact matching public
   hostname Allow with public hostname eligibility explicitly enabled.
5. Applicable Allow rules, then permitted Default allow or Default deny.
6. Runtime validation of every DNS answer, pinned connection, connected peer and
   applicable TLS identity. Redirects and ambient proxies remain disabled for
   provider traffic. Each new provider request resolves/revalidates again.

Network membership is eligibility, not permission. In runtime mode there are no
inherited grants from managed CIDRs. Default allow applies only to eligible Core
health destinations; it never replaces Agent or Secret provider authorization.
Standalone DNS keeps `health.allowedDnsNames` and uses the system resolver only.

Public hostname eligibility requires the exact original hostname, explicit Allow,
matching purpose/protocol/port/environment/source, enabled state and unexpired
rule. Wildcard protocol/source grants cannot activate it. It does not authorize
CNAME targets independently, literal IP requests, private addresses, CGNAT,
loopback, link-local, metadata or protected ranges. Public classification is
conservative for IANA special-purpose ranges; explicit network eligibility can
be used for otherwise permitted special-purpose destinations. See the
[IPv4](https://www.iana.org/assignments/iana-ipv4-special-registry) and
[IPv6](https://www.iana.org/assignments/iana-ipv6-special-registry) registries.
Loopback still requires an operator-owned explicit loopback prefix as well as
the applicable eligibility and rule; a runtime entry alone cannot unlock it.

## Supported deployment configuration

New empty databases without legacy network configuration default to runtime
management, no managed networks, Default deny and public hostname eligibility
disabled. The explicit equivalent is:

```yaml
networkSecurity:
  managementMode: runtime-managed
  deploymentCeiling:
    enabled: false
    allowedNetworks: []
```

An optional mandatory operator ceiling is independent from runtime entries:

```yaml
networkSecurity:
  managementMode: runtime-managed
  deploymentCeiling:
    enabled: true
    allowedNetworks: [192.168.0.0/24, "fd00:1234::/48"]
```

`enabled: true` with an empty list denies all service destinations. An absent
ceiling is distinct from an empty ceiling. A malformed, null or unavailable
explicit configuration fails closed. Removing a previously recorded ceiling
requires an explicit `enabled: false`; omission is not permission to drop it.
An explicitly configured `REGISTRY_CONFIG` file must exist and be readable.

Supported environment overrides (present values override YAML):

| Variable | Values |
| --- | --- |
| `REGISTRY_NETWORK_MANAGEMENT_MODE` | `deployment-managed`, `runtime-managed` |
| `REGISTRY_NETWORK_CEILING_ENABLED` | `true`, `false` |
| `REGISTRY_NETWORK_CEILING_NETWORKS` | Comma-separated native IPv4/IPv6 CIDRs; empty means an empty list |

Ceiling network overrides require an explicit enabled declaration. Disabled
ceilings cannot contain ranges. YAML and environment settings are deployment
inputs; changing them requires restarting Core replicas. Runtime allowed networks
and the public-hostname switch apply immediately without restarting Core.
Existing `health.allowedPorts`, transport floors and Agent-local settings retain
their independent meaning. Health DNS grants do not authorize provider egress.

The same variables work for standalone containers, services and development
scripts. Compose leaves unset overrides absent, preserving YAML precedence.
For example, a **new isolated** standalone installation can select the explicit
mode using `-e REGISTRY_NETWORK_MANAGEMENT_MODE=runtime-managed` and
`-e REGISTRY_NETWORK_CEILING_ENABLED=false`, with its existing persistent volume,
transport configuration and published ports. This is not an instruction to
replace an existing production container or remove its restrictions.

## Existing installations and the Infisical scenario

Upgrade all Core replicas together and back up the database and deployment
configuration first. Migration 043 adds one document column to the existing
policy revision table on SQLite and PostgreSQL; it does not delete policies,
monitoring evidence, credentials or Agent configuration. Existing databases and
legacy `health.allowedNetworks` remain deployment-managed by default.

For the current production scenario, **perform these steps explicitly as the
deployment operator**; the implementation does not change production:

1. Keep `health.allowedNetworks: [192.168.0.109/32]` in the current Core YAML.
2. Add the following block in that same file:

   ```yaml
   networkSecurity:
     managementMode: runtime-managed
     deploymentCeiling:
       enabled: false
       allowedNetworks: []
   ```

3. Restart all Core replicas with the same configuration. For the existing
   standalone container, the file is mounted at `/etc/alauda/agent-policy.yaml`
   from `/root/alauda-upgrades/v0.9.0/agent-policy.yaml`; a controlled container
   restart loads it without changing ports, volumes or certificates.
4. The one-time import preserves `192.168.0.109/32` as an enabled managed entry.
   If the old configuration provided inherited Core grants, corresponding
   ordinary Core Allow rules are materialized to preserve that authorization.
   Boundary-only deployments do not acquire inherited grants. Deployment-declared provider profiles retain their existing exact-origin authority and still need an applicable granular grant inside eligible networks; they cannot activate public hostname eligibility without an exact matching hostname rule. Existing custom
   rules, identifiers, default policy and audits remain intact.
5. In **Manage networks**, enable **Allow explicitly authorized public hostnames**
   and explicitly confirm the eligibility expansion. Keep Default deny.
6. Preserve the existing Global `us.infisical.com:443` Secret provider HTTPS
   Allow rule, Core execution and explicit provider environment mappings. Test
   the provider connection with an approved least-privilege test identity.
7. Verify DNS, policy, TCP, TLS and authentication stages separately. Disabling
   the hostname setting must restore the eligibility restriction; an applicable
   Deny must win. No observed DNS address should be hardcoded as a permanent
   Infisical destination.

If the new ceiling block is omitted while the legacy list remains, Alauda
retains that list as a mandatory external ceiling. Public hostname eligibility
cannot bypass it. Keep a ceiling only if it independently permits the provider's
approved destinations. The example above intentionally and explicitly removes
the legacy external ceiling; mandatory protections remain enforced.

The import marker is durable. After transition, legacy CIDRs are bootstrap
values only and later restarts do not recreate removed/disabled runtime entries.
An intentionally empty persisted list stays empty. Keep the explicit management
mode and ceiling declaration on every replica. Older binaries/configurations
must not be mixed with runtime management; downgrade requires a coordinated
deployment-managed rollback and a compatible backup.

## API, consistency and recovery

`GET /api/v1/security/network-policies/configuration` adds management mode,
`networkAuthorization`, `canManageNetworks`, warnings and read-only deployment
restrictions. Existing default-policy requests remain compatible.

`PUT /api/v1/security/network-policies/allowed-networks` requires a global human
administrator, the current `policyVersion`, the complete `networks` array,
`allowPublicHostnames` and `confirmed`. Use `networks: []` for an intentionally
empty list. Entries contain `id` (empty for new entries), `network`, optional
`description` and `enabled`; Core assigns creation/modification metadata. IPs are
normalized to /32 or /128 and CIDRs to canonical network addresses. Duplicate
canonical entries are rejected. Broad or overlapping ranges produce warnings;
overlaps are not silently merged or discarded. The bounded document supports
256 entries. Expansions require confirmation. Stale writes return 409.

The update, policy revision and before/after audit commit together. Snapshot
reads use one database statement. There is no mutable authorization cache or
fallback after database failures. A deployment fingerprint mismatch fails new
authorization. All instances must share the deployment configuration. A partial
rollout may make authorization unavailable rather than choose a permissive
configuration.

New admissions and provider requests recheck the current snapshot. Operations
already admitted may complete within their existing timeout or lease; updates
do not recall bytes already sent. Existing provider transports disable keepalive
and do not forward credentials across redirects. Agent preflight and leases
retain their revision checks, while installed local ceilings, environments and
capabilities remain operator-owned and cannot be broadened by this API.

Production provider registration and authentication testing remain separate from
individual secret resolution. This network consolidation does not enable the
development-only production secret-consumption gate or create an Infisical
permission, credential or secret-management feature.


## Verify an explicit production transition

Installing a runtime-capable version alone intentionally preserves legacy mode.
Before diagnosing a hostname rule, read the effective management mode, public
hostname setting, external ceiling and revision from the existing configuration
endpoint using a global administrator credential. A deployment-managed
`DeploymentNetworkDenied` is an actual legacy boundary rejection.

The one-time declaration above must include the explicit disabled ceiling when
retaining legacy bootstrap CIDRs. Restart Core once to load that declaration,
then save public hostname authorization with the complete imported network list,
the current revision and expansion confirmation. Subsequent runtime saves do
not require a restart. Verify the imported network identifiers and enabled
state, original hostname rule identifier, Default deny, and the next revision.
Restart again when validating persistence; bootstrap must not overwrite the
saved configuration or recreate removed entries.

Validate transport separately from provider credentials. A credential-free GET
through the protected provider client can establish DNS, policy, TCP and TLS
success, but cannot establish Infisical authentication, project permissions or
remote environment access. Preserve historical blocked records when comparing
new attempts with pre-migration failures.
