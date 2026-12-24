# Outbound network authorization

Open **Administration / Network / Network policies** to authorize a destination. Select **Evaluate policy** to check a proposed connection against the current revision. **Blocked destinations** shows historical denials. **Policy evaluator** is also directly accessible under Diagnostics. Previous Security network URLs redirect to these pages. Security retains access management and audit history.

## Configure a destination

A fresh installation starts in `policy-only` mode with Default deny. Create one rule for the exact hostname, IP or CIDR, protocol, port or range, environment and execution source. Service scope, connection purpose, expiration and optional justification are in Advanced configuration. All matching dimensions must apply to the same rule. Editing, enabling, disabling or deleting a rule changes subsequent admissions. No container settings are required.

For the reported Redis destination, choose **Hostname**, `creative-sunfish-19514.upstash.io`, **Redis**, port **6379**, **Staging**, **Core**, **Health check**, **Allow**, and enable the rule. Select the intended service scope. Leave expiration and justification empty if appropriate. Evaluate the saved check and run its existing test to obtain DNS, socket, TLS and protocol evidence. A Redis check with TLS still uses the Redis policy protocol.

## Enforcement

1. Core checks the execution context, protected destinations, explicit operator ceilings and any installed executor limits that apply at this stage.
2. An enabled, unexpired Deny takes precedence, including IP and CIDR denials applied to a hostname's answers. Rule ports, protocol, environment, service and source must match. Agent Allows require an explicit Agent source.
3. A matching Allow admits the destination to runtime validation. Core normalizes names and IPs, checks every answer, revalidates the current snapshot, dials an approved numeric address and verifies the connected peer. TLS verifies the intended identity. A new exact health-check hostname Allow covers public answers or ordinary private answers. When a response contains both, private answers require their own matching address grant. Migrated public-only rules keep their previous scope. Mandatory protections continue to apply.

An assigned Agent TCP/TLS check can resolve a hostname with an operator-installed address pin. Core authorizes the hostname and the exact pin, including applicable address Deny rules. The Agent resolves the name with its system resolver and enforces the installed address pin, independent deployment limits and the same peer-verification rules. See [Agent operations](AGENT.md).
4. Unmatched connections are denied. Policy only evaluates rules without DNS. Validate destination uses the Core resolver and checks all eligible addresses without connecting to the service. A policy match, validated addresses, TCP reachability and protocol success are distinct observations.

The authoritative rule documents and revision are read together from SQLite or PostgreSQL. Failed reads and mismatched deployment fingerprints block new admissions. Existing bounded operations can finish. Agent dispatch also checks environment membership, central revision, installed definition, local ceiling and lease. The independent offline executor accepts only installed definitions and revisions. Standalone DNS questions use the authorized exact question and system resolver. They grant no socket permission.

## Existing installations

Back up the database and record effective settings. Use the previous release to resolve legacy conflicts, and upgrade all Core replicas together. Remove any retired `networkSecurity.managementMode` value or `REGISTRY_NETWORK_MANAGEMENT_MODE` override. Retain the previously enforced operator limits during this upgrade.

| Previous mechanism | Upgrade behavior |
| --- | --- |
| `health.allowedNetworks` and `health.allowedNetworksAsBoundary` | Startup checks the former deployment fingerprint. Inherited Core grants become persisted CIDR rules within the retained boundary. Boundary-only ranges create no grants. |
| Managed Networks and public hostname eligibility | Migration intersects address Allows with enabled legacy ranges. A single representable CIDR updates the existing rule. Compatible old hostname grants keep their public-address scope in the rule. Legacy eligibility is cleared in the same transaction. |
| Legacy Default allow | On the previous release, add scoped replacements for intended fallback permissions and select Default deny. |
| `networkSecurity.deploymentCeiling` and `health.allowedPorts` | Existing operator limits remain in force. After approval, explicitly set `deploymentCeiling.enabled: false` or `health.allowedPorts: []` to retire the respective boundary. |

Startup rejects mismatched deployment settings, an unrepresentable hostname and address conjunction, a disjoint CIDR intersection, or an enabled Allow previously blocked by an empty legacy deployment. Resolve the named conflict on the previous release before retrying. Failed startup migration rolls back. Repeated startup preserves rule changes and deletions.

If the development launcher reports that a named rule was blocked by an empty legacy deployment, the saved database still uses the previous deployment-managed policy. Back up the database. Start the previous Core build with its original deployment settings, then disable the named Allow in Network policies. Supply a justification if that build requires one. Stop that build before retrying the launcher. Review the intended access and create or enable a scoped rule after the upgrade. A separate development instance can use a new SQLite file supplied through `-StoragePath`.

`REGISTRY_NETWORK_CEILING_ENABLED` and `REGISTRY_NETWORK_CEILING_NETWORKS` still configure independent operator limits. Firewalls, container networking, Kubernetes policy and installed executor limits remain independent. Fresh installations have no outbound network or port entries to configure.

## Admission, revocation and historical evidence

Core reads the current revision after waiting for a concurrency slot and immediately before each physical dial. It checks expiry after the read, validates every original DNS answer, and verifies the connected peer before passing the socket to the protocol adapter. HTTP redirects are disabled. SQL Server and MongoDB perform the fixed TCP connection operation. RabbitMQ TCP reachability uses `tcp` policy scope. The AMQP handshake uses `rabbitmq` policy scope with or without TLS. Migration 046 converts former gRPC transport checks to TCP, preserving their effective TCP policy scope. Exact standalone DNS questions use the installed resolver restrictions and confer no socket access.

Agent dispatch validates the persisted revision in its lease transaction. An expiring central Allow caps the dispatched deadline. A disconnected agent cannot acquire a new job. An already issued lease can finish within its deadline, subject to installed executor restrictions. Core does not close established connections or recall issued leases on a policy edit.

A recorded policy denial has a Blocked check outcome and Unknown operational health. It contributes no observed availability interval. An existing incident stays open until recovery is verified. Historical incident duration and observed availability measure different things. Blocked destinations uses the recorded environment where available. Agent-local observations remain in the bounded Agent journal.

The first legacy import checks that the supplied deployment inputs reproduce the previously published fingerprint. Restore the prior CIDRs, port list, DNS restrictions, inherited-grant setting and applicable ceiling if the import reports a mismatch. Make intentional operator-boundary changes separately from the import.

## Administration contracts

The Web UI and CLI use the existing authenticated `/api/v1/security/network-policies` endpoints. The API URL and RBAC capabilities retain compatibility independently of browser navigation. Rule updates and deletions require the current rule version. Audit entries record the actor, operation, timestamp and change even when justification is empty. Legacy eligibility and fallback writes were removed. The configuration endpoint reports the current revision and retained operator limits. See [CLI operations](CLI.md#runtime-network-policy-administration).

## Verified external Redis incident evidence (2026-12-08)

Read-only inspection of the running deployment configuration and a PostgreSQL
`BEGIN READ ONLY` / `ROLLBACK` inspection of the selected policy, retained check
metadata, audit and result fields established:

- Current revision 11 is runtime-managed, Default deny, public hostname eligibility
  enabled, and only `192.168.0.109/32` is managed. The process configuration declares
  the independent external ceiling disabled.
- The enabled, unexpired `redis` Allow for the reported exact Upstash hostname and
  port 6379 matches the retained service ID, all environments and Redis protocol,
  but stores source `*`. Its create audit is 2026-12-08T10:19:51.803161369Z. That
  wildcard is not the explicit Core source required for public hostname eligibility.
- Retained `redis-readiness` is genuinely Redis with `tls=true`, port 6379, no
  override and no Agent assignment. It was not normalized to HTTPS. Redis results
  show DeploymentNetworkDenied at revisions 2-8, then ManagedNetworkDenied at
  revisions 9-10. Those Redis attempts predate the current hostname rule's creation;
  its current settings must not be retroactively attributed to earlier revisions.
- A separate retained `https-readiness` is HTTPS against the same port/service.
  It accounts for the HTTPS runtime attempts, including six ManagedNetworkDenied
  records at revision 11 (latest 2026-12-08T10:21:41.835346294Z). HTTPS does not match
  the Redis rule, independently of the wildcard eligibility restriction.
- Both retained check definitions are now soft-deleted. No live check was restored
  or executed, no credentials were retrieved, and no production policy was changed.

Thus the visible protocol discrepancy does not explain the historical Redis
failures. The layers and revisions changed, and the current wildcard grant cannot
establish public eligibility even for a correctly configured Redis check. The
shared fixture proves an explicit Core Redis grant with public eligibility can
pass pinned, verified TLS without managed provider IP entries; the legacy wildcard
and HTTPS mismatch remain denied. An administrator must deliberately review the
source on upgrade; silently rewriting the stored wildcard would broaden authority.
These measurements do not establish current provider availability or credential
validity. The original production result history is retained unchanged.

### Deployment verification (2026-12-08 18:31 UTC)

At the administrator's request, the validated Core image
`sha256:420f774db3a7aecee51aa8a3e3d1a385049d2e8692c9919f244c5b186348b400`
replaced the running `alauda` container. Readiness and Docker health passed.
Environment, bind mounts, port bindings, network mode, extra hosts and restart
policy were preserved. Both the CA and leaf TLS identity were verified unchanged.
Encrypted database, data-volume and container-configuration backups are retained
under `/root/alauda-upgrades/security-consolidation-20261208T183119Z`; the database
archive was decrypted and its PostgreSQL table of contents validated without a
production restore. The previous container remains stopped as
`alauda-rollback-20261208t183119z`.

Post-deployment read-only inspection confirmed policy revision 11, Default deny,
the original managed network and hostname switch, and Redis rule version 1 with
execution source `*`. No policy was changed. The shipped container CLI without a
credential returned `authentication_required`; with the available command-session
credential it returned `permission_denied: insufficient scope`. No bootstrap
credential file remains in the container. Rule administration therefore awaits
an existing unrestricted human administrator credential; local Docker access was
not used to bypass server authorization.

The retained Redis and HTTPS checks are still soft-deleted, and neither has an
existing health-secret binding. No external check was restored or executed during
this deployment. Live DNS, TCP, TLS, Redis authentication and operational health
must be measured after authorized rule correction and check configuration; the
isolated regression results must not be substituted for those live measurements.
