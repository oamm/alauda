# Alauda Agent

The Linux agent initiates HTTPS connections to one enrolled Core. Core authorizes a saved check, leases one job and records the individual observation. The agent passes a revision-bound request to the installed Go `alauda-executor` subprocess. Its root-owned policy fixes the destination and operation. Both Core and the subprocess use the existing health policy engine. The agent has no Registry database access.

Protocol 1 supports one scheduled check per agent and one execution at a time. TCP measures network reachability, TLS verifies peer certificates, and credentialless HTTP and HTTPS measure an expected status using GET or HEAD. HTTPS uses full certificate verification. The operator can authorize a private literal IP or a hostname with an address pin. Distributed assignments reject protected addresses and loopback. Custom requests, body assertions, redirects and secret resolution remain outside the Agent contract.

## Kubernetes workloads

Use a single replica of a Deployment with the `Recreate` strategy. Build the workload image from the verified Linux release archive for the node architecture. Install the Agent and its matching executor at `/usr/local/lib/alauda-agent/` with root ownership and permissions that prevent the workload account from modifying them. Run `/usr/local/lib/alauda-agent/alauda-agent run` as a dedicated non-root user with a read-only root filesystem and no Kubernetes service account token.

Mount durable storage at `/var/lib/alauda-agent`. Provision the `identity` and `state` subdirectories with mode `0700` and ownership matching the workload UID. Keep the local policy and Core trust anchors read-only. When using a ConfigMap, mount each file at its expected path with `subPath` so the policy and CA readers open regular files. Roll out the workload to apply a changed ConfigMap. A local PersistentVolume binds the workload to the node that holds the identity. Stop an existing host service before allowing the workload to use the same volume. The Agent also takes an exclusive process lock on the state volume.

Limit pod egress to Core HTTPS and separately approved dependencies. Use a provisioned CA and matching server identity for Core. Kubernetes readiness can check the non-root process and `alauda-agent policy validate`. Use Core's last authenticated heartbeat and `alauda-agent status --output json` for application readiness. Avoid liveness probes that restart the pod when Core is temporarily unreachable.

Enroll through an interactive hidden prompt or pass a single-use invitation on standard input to `kubectl exec -i`. An equivalent protected input can be mounted temporarily from a Kubernetes Secret. Keep tokens out of container arguments, environment variables, manifests and logs. Remove the bootstrap input after enrollment. Pod restart and replacement reuse the mounted identity.

[Agent certificate enrollment and custody](AGENT_IDENTITY.md) covers managed and external client certificates. Existing individual-credential agents continue to use the flow below.
## Deploy Core

Apply the additive migration `035_monitoring_agents.sql` through normal Core startup. All Core replicas must run the upgraded code before assigning any check. Older schedulers do not understand an agent assignment. Before rolling a replica back, stop the schedulers and explicitly review or remove assignments.

Enable this fragment only in an authorized deployment. Use an externally provisioned certificate, private key and trusted CA. Core serves HTTPS on its configured listener when the certificate and key are supplied. Configure probes, UI and SDK endpoints accordingly. Agent requests require TLS at Core. A forwarding header cannot attest to TLS. Configure passthrough or verified TLS on the upstream connection if using an ingress.

```yaml
server:
  tlsCert: /run/alauda/tls/fullchain.pem
  tlsKey: /run/alauda/tls/key.pem
agents:
  enabled: true
  coreUrl: https://alauda.example.com
```

The deployment default disables distribution. Synchronize clocks. Verify ingress trust and firewall rules from the dedicated agent host. Allow only its Core and the intended dependency ports. The systemd unit limits capabilities, writable paths, tasks, file descriptors and memory. Agent and its child share the same OS identity. Root or compromise of that account can compromise the machine identity and falsify its observations. The unit does not implement an egress firewall.

For a source checkout, the [local PowerShell launcher](DEVELOPMENT.md#enable-agents-for-local-development) supports opt-in managed server TLS and Agent enrollment. It also accepts an existing server certificate and key.

## Install an official release

Use Linux AMD64 or ARM64 with systemd 240 or newer, Bash, Python 3, curl, GNU coreutils, util-linux, standard account management tools, and the system CA store. Install Cosign 3.1.6 or newer through a trusted package or the [Sigstore verification instructions](https://docs.sigstore.dev/cosign/system_config/installation/). Core and Agent installations are independent.

Starting with v0.8.2, product releases provide a [public install.sh download](https://github.com/oamm/alauda/releases/latest/download/install.sh) and a Sigstore bundle. Choose a stable release and verify the script before running it.

```sh
tag=v0.8.2
base="https://github.com/oamm/alauda/releases/download/$tag"
curl -fSLO "$base/install.sh"
curl -fSLO "$base/provenance.sigstore.json"
cosign verify-blob-attestation --bundle provenance.sigstore.json --type slsaprovenance1 \
  --certificate-identity "https://github.com/oamm/alauda/.github/workflows/docker-publish.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com install.sh
```

After verification succeeds, install and check the service.

```sh
sudo bash install.sh --version "$tag"
sudo alauda-agent version
sudo alauda-agent status
```

Omit `--version` to select the latest stable product release. The installer downloads the public checksum manifest and its Sigstore bundle, verifies the publisher and exact product tag with Cosign, then downloads and hashes the Agent archive. It uses public HTTPS downloads without a GitHub login. For staged downloads, pass `--version "$tag" --assets-dir /path/to/downloads` with the archive, `checksums.txt`, and `provenance.sigstore.json`. Cosign may retrieve updated public trust material from the Sigstore service. Older releases without a Sigstore bundle use their original versioned installer and provenance instructions.

The installer extracts only the declared regular files and installs the companion credentialless executor with the Agent. The unit runs without root and the initial policy denies execution. The binaries and wrapper are root-owned under `/usr/local/lib/alauda-agent/` and `/usr/local/bin/alauda-agent`. The policy lives at `/etc/alauda-agent/security-policy.json` and the unit at `/etc/systemd/system/alauda-agent.service`. The service account owns private identity and state directories under `/var/lib/alauda-agent/`. systemd manages `/run/alauda-agent/` and sends logs to journald. Use `--config /path/to/policy.json` for an initial execution policy or `--no-start` to enable the unit without starting it immediately.

### Enroll a managed certificate

Create a managed Agent invitation in Core. Core assigns the Agent name, environments and permissions. Enter the one-time token at the CLI prompt, or add `--token-stdin` and redirect a protected input file. When Core uses private server trust, provision its CA file where the Agent account can read it.

```sh
sudo alauda-agent enroll --core https://alauda.example.com
# Add --server-ca /path/to/trusted-core-ca.pem for private Core server trust.
sudo systemctl start alauda-agent
sudo systemctl status alauda-agent
sudo journalctl -u alauda-agent
```

On a fresh installation, `install.sh --server https://alauda.example.com` invokes the same managed enrollment after service validation. It accepts `--ca-file` and `--token-stdin`. For external certificates, follow the [certificate enrollment instructions](AGENT_IDENTITY.md). If enrollment fails after installation, retry the appropriate CLI command explicitly. Verify the authenticated heartbeat in Core before assigning a check.

### Upgrade or remove the Agent

Download and verify the scripts for the target release using the same procedure. No enrollment token is needed for an upgrade.

```sh
sudo bash upgrade-agent.sh --version "$tag"
sudo alauda-agent version
sudo systemctl restart alauda-agent
# To remove the installed Agent:
sudo bash uninstall-agent.sh
# To also erase local configuration and identity, with interactive confirmation:
sudo bash uninstall-agent.sh --purge
```

Install, upgrade and uninstall are serialized. Reinstalling the same version preserves policy and identity and leaves an active service running. The upgrade checks the installed and target versions, protocol and local identity format. It refuses downgrades and cross-major upgrades. It retains the previous binaries and unit during replacement and restores compatible service files if verification or startup fails. Service verification checks local startup. Confirm a new heartbeat separately when Core is reachable.

Uninstall stops and disables the unit and removes the executables. It retains the service account to preserve ownership and retains local configuration and state until an explicit `--purge`. For a deliberate noninteractive purge use `--purge --yes`. Unmount filesystems under the Agent directories before purging. Revoke the Agent in Core for permanent decommissioning.

## Enroll, authorize and observe

1. In **Agents → Add agent**, enter the name, select each authorized environment, and choose an available authentication method. Managed certificates require an initialized agent CA. External certificates require a configured external client CA and the public client certificate. Agent token invitations use the bearer protocol. Core enforces the invitation lifetime.
2. In **Connect your agent**, use the verified release installer and copy the join command. Core supplies the deployment's `agents.coreUrl`. The agent validates the HTTPS certificate against its operating-system trust store or the public CA file provisioned on the target host. For managed server TLS, the suggested file is `/etc/alauda-agent/core-ca.crt`. Uncheck the file option if the host already trusts the issuer. Client certificate authentication requires direct TLS or TLS passthrough. Core accepts the configured HTTPS base path as well as the standard machine route. An authenticating proxy must preserve end-to-end client key proof for certificate modes. The screen tracks token consumption and the first authenticated heartbeat separately.
3. Select an eligible Agent when creating or editing a standalone or instance Health Check. The selected Agent must be enrolled and authorized for the environment. HTTP and HTTPS require an Agent version that advertises HTTP support. Saving assigns the check even while the Agent is offline or its local definition is being prepared. Use the check, environment and service UUIDs from the registry when installing its scheduled definition. Use an empty service ID for a standalone check.
4. In Security, create an explicit Allow rule for **Agent**, the exact destination, port, protocol, environment and service. Configure any deployment CIDR ceiling and allowed port separately. Existing Core and wildcard Allow rules retain their previous reach. Wildcard Deny rules also restrict agents. An assignment itself grants no destination access.
5. Install the policy below locally as root. Replace every placeholder. Generate a separate executor UUID locally, for example with `uuidgen`. Keep the parent directory and file root-owned and non-writable by the service. Replace the policy atomically. The executor UUID selects a local definition. Core authenticates the remote agent with a separate credential.
6. Run `sudo alauda-agent policy validate`, `sudo alauda-agent policy show` and `sudo alauda-agent doctor`. At the next heartbeat the agent reports its policy and configuration digests. In the saved check editor select the compatible agent under **Execution source** and choose **Apply execution source**. **Test check** waits for that test's own job ID. Scheduled runs use the saved interval with a five-second minimum.
7. Open the agent detail for connectivity, readiness, policy digest, assigned check, recent individual results and administrative audit. The compact journal retains the most recent 100 runs per agent, independently of administrative audit. Each observation records the agent, check, objective, receipt time and reported evidence. The view labels results older than a minute as stale. Agent observations do not overwrite Core or application health. A TCP success or an offline agent provides no proof of operational health.

One identity can serve any explicitly assigned environment using the existing single check slot and host-installed definition. To switch checks, detach the previous assignment and install the target check's local policy. Core evaluates the target's own environment and service on assignment, lease and completion. **Edit agent** changes the environment list. Detach a check before removing its environment. Scoped administrators need access to every environment on a shared identity to inspect or manage it.

Migration 042 copies each original environment into the new grants table. Existing credentials, certificate identities and history retain their identifiers. Stop older Core writers before running migration 042 and start every replica on the same build. A binary-only downgrade cannot enforce edited grants. Preserve a matching pre-upgrade database backup. Upgrade the Agent and executor before using a secondary environment. Older Agents continue to enforce their original single-environment binding.


```json
{
  "executorId": "<local-executor-uuid>",
  "networks": ["<approved-ip>/32"],
  "timeoutSeconds": 10,
  "definition": {
    "configurationId": "<saved-check-uuid>",
    "environmentId": "<environment-uuid>",
    "serviceId": "<service-uuid>",
    "host": "<approved-ip>",
    "port": 443,
    "protocol": "tls",
    "verificationObjective": "SecureConnectivity"
  }
}
```

Use a canonical `/128` for a single IPv6 address. For TCP change both protocol and objective to `tcp` and `NetworkReachability`. With TLS the peer certificate needs the registered destination in a subject alternative name. A change to the local network ceiling, definition or Core target forces reevaluation. Other definitions on the same service remain independent.

For a hostname, keep the fully qualified name in `host` and add `hostPin` with one approved canonical IP inside `networks`. Core checks the name and the pinned address against the current Agent grant, applicable address Deny rules and deployment limits. The Agent resolves the absolute name through the system resolver and rejects the entire response if any returned address differs from the pin. The existing transport dials that numeric address, checks the peer and uses the registered hostname for TLS identity. Address rotation or dual-stack answers that include an unpinned address require an operator review of the definition. No controller or additional policy synchronization is required.

For example, a Kubernetes TCP check can use `lynx-aml-sentinel.lynx.svc.cluster.local` as `host` when the cluster domain is `cluster.local`. Set `hostPin` to the approved Service IP, and allow pod egress to the configured DNS resolver and the approved destination port. To run with a relative name such as `lynx-aml-sentinel.lynx`, set that name in `host` and put its operator-approved fully qualified expansion in `dnsName`. Core evaluates the requested name, approved expansion and pinned address. An applicable Deny on either name or the address blocks the operation. The Agent queries only the approved expansion through its system resolver. Configure the actual cluster domain or the deployment's equivalent DNS suffix.

Migration 053 adds the optional last-reported address pin. Existing literal definitions and credentials retain their identifiers and digests. Apply the migration through the normal Core startup migrator and upgrade all Core replicas before installing a matching Agent and local executor for a hostname. Keep a matching pre-upgrade database backup.

### Join without putting the token in an argument

Run `sudo alauda-agent join --core 'https://alauda.example.com:9700'` to enter the token at a hidden prompt. Use `--managed` for an Alauda-managed certificate and `--server-ca '/etc/alauda-agent/core-ca.pem'` for an explicitly provisioned private Core CA. For unattended enrollment, redirect a protected token file into standard input.

```sh
sudo alauda-agent join --managed --core 'https://alauda.example.com:9700' \
  --server-ca '/etc/alauda-agent/core-ca.pem' --token-stdin < /secure/path/enrollment-token
```

The dialog's copy-ready command uses `--token '<ENROLLMENT_TOKEN>'`. Inline arguments can be captured by shell history, process listings, or host-level command auditing. Use the hidden prompt or protected input where those exposures matter. Remove the protected input according to your deployment's secret handling procedures after successful use.

## Agent token authentication, authorization and recovery

Machine API commands use `POST /agent/v1/` with a fixed suffix, `Alauda-Protocol: 1` and a bearer specific to the operation. The invitation authorizes `enroll` once. The identity authorizes `auth/token` and the read-only `auth/status`. Two-minute access tokens authorize `heartbeat`, `jobs/poll`, `jobs/complete` and `leave`. Access requests supply a strictly increasing `Alauda-Sequence`. A renewal invalidates the previous access token. The database stores SHA-256 verifiers of random 256-bit secrets. Protect the individual machine credential on disk. A party holding it can exchange it until revocation.

Core timestamps heartbeats and reports the agent offline after 60 seconds. Authenticated heartbeats refresh the hostname so a replacement pod can retain its Agent identity and report its current name. The worker normally polls every five seconds and sends a heartbeat every fifteen, with jitter. Control requests time out after ten seconds. Errors back off up to a minute plus jitter. No other source takes over. At dispatch and completion, Core checks the assigned agent, enabled state, active check and deployment, environment, configuration and policy. A job carries a local definition ID and digests. The installed definition provides the destination. A job's execution budget is the lesser of the check and local budgets, at most 30 seconds. An expiring central Allow shortens the deadline further. Core verifies the current central revision in the lease transaction, and the executor rejects an expired deadline. Core allows five additional seconds to report. A local replay ledger is persisted before launch. Accepting the same report twice is idempotent. A new scheduled run may repeat a network observation after a lost report.

Human administration is under `/api/v1/settings/agents`. The existing RBAC scopes cover `agents.read`, `agents.enroll`, `agents.manage`, `agents.revoke` and `agents.assign`. Agent audit also requires `security.audit.read`. Environment-filtered human credentials are checked server-side. Application keys and agent credentials cannot administer agents.

| Administrative operation | Method and suffix |
| --- | --- |
| List, filter and paginate | GET collection; search, environment, pageSize, pageToken |
| Inspect metadata, recent evidence, lifecycle audit | GET /{id}, /{id}/history, /{id}/audit |
| Issue a single-use token | POST /enrollments |
| Replace or revoke an invitation | POST /{id}/enrollment with action Replace or Revoke |
| Edit the display name | PUT /{id} with name |
| Disable, enable or permanently revoke identity or invitation | POST /{id}/disable, /{id}/enable, /{id}/revoke |
| Permanently delete an agent from inventory | DELETE /{id} with confirmed and expectedCheck |
| Eligible sources for a saved check | GET /options/checks/{check} |
| Assign or explicitly return to Core | PUT /{id}/assignment with checkId and expectedCheck |
| Queue a test and follow the returned ID | POST /{id}/test, then GET /{id}/history |

**Revocation.** Revoke in Agents to invalidate access at Core. A leased operation cannot be recalled retroactively. The daemon checks identity and policy during long runs, cancels on control failure, and enforces the local deadline independently. On confirmed revocation it stops polling for that identity and preserves the local file for explicit recovery. For immediate containment stop the workload and restrict egress independently of Core.

**Deletion.** Delete agent requires verified HTTPS, a human credential with both `agents.manage` and `agents.revoke`, and access to the agent's environment. Delete invalidates credentials, pending invitations, sessions and leases, removes the agent from inventory and preserves the audit trail and recorded results. Core rejects deletion while a health check is assigned. Reassign or detach the check explicitly in the saved check editor. Older tombstones with assignments continue to reserve their checks until replacement is safe. Upgrade all Core replicas before using deletion. Core applies a migration for the optional display name. Existing installations retain their original enrollment names so older agents can continue renewing certificates after an administrator renames them in the console.

**Inventory states.** Each agent contributes to one summary bucket. Revoked and Disabled take precedence, followed by Pending enrollment, Offline after a previously observed connection is lost, Online for connected and ready agents, and Restricted for the remaining agents requiring attention. Connectivity, certificate state and readiness are displayed independently in the table and details.

**Local readiness.** The stock policy is `{}`. It deliberately disables execution and reports `LocalExecutionDisabled` while an enrolled Agent can still send heartbeats. A configured default-deny policy can omit `definition` and report Ready with zero assigned checks. Give it a distinct `executorId`, a time budget between 1 and 30 seconds, and an empty `networks` list until targets are approved. With a definition present, the executor also requires nonempty operator-approved networks. Both a matching installed definition and an explicit central authorization remain necessary for a check to execute. Older Core builds report the idle policy as Restricted until Core supports its readiness heartbeat.

**Enrollment interrupted.** If Core consumes an invitation and the client fails to persist its identity, revoke the agent in Core and issue a fresh invitation. Join refuses to overwrite an existing identity. The daemon never enrolls itself.

**Leave and uninstall.** Run `sudo alauda-agent leave` and verify revocation in Core. An unsuccessful leave retains the local file so the operator can retry or inspect the Core inventory. The signed uninstaller preserves configuration and identity by default. `--purge` explicitly removes their local directories.

**Rejected identity.** `IdentityRejected` means Core rejected the persisted machine credential over verified TLS. Review the Agent and its scopes in Core. If it was revoked or deleted, stop the Agent, isolate the previous identity and any pending file in private storage, and issue an authorized replacement invitation. Use the same durable volume and protected input for enrollment. Restore the original file after an unsuccessful enrollment only if Core still accepts that identity. Restore one workload replica and check the fresh authenticated heartbeat. The Agent never enrolls itself.

**Draft tests.** Install an exact local definition before previewing it. The operator can use a fresh configuration UUID for a draft before a monitor has been saved. The preview must match the installed environment, service, host, port and operation. For HTTP use `protocol: http` or `https` and `verificationObjective: HTTPResponse`. The optional `path`, `method` and `expectedStatus` fields default to `/`, GET and `200-299`, respectively. Omit fields with their default values. Each request uses the existing execution slot and reports the requested executor separately from observed execution. Install the scheduled definition with the saved check UUID after creating a monitor. A stale or unavailable definition prevents execution until the operator updates it.

**Network diagnostics.** Policy-only evaluation runs in Core and returns no runtime DNS or connection evidence. For an assigned Agent check, use the saved check action in the policy evaluator or `alauda health checks run --check-id CHECK_ID --agent-id AGENT_ID`. This takes the same lease and executes the same installed definition as scheduled checks. Hostname checks report DNS and resolved-address validation from the Agent when those stages run. The report exposes stage outcomes without disclosing returned addresses.

**Troubleshooting.** Use `sudo alauda-agent status`, `sudo alauda-agent doctor`, `systemctl status alauda-agent` and `journalctl -u alauda-agent`. A blocked check needs both the current Core permit and the matching local policy. A changed registered target requires a new local definition. A timeout waiting for an agent produces “Execution source unavailable.” Diagnose TLS with the provisioned CA and actual identity. Do not bypass certificate verification.

## Release and acceptance

Run `bash deploy/agent/package.sh amd64 .artifacts/agent-dist` or pass `arm64` to build a development archive from a checkout. Official Linux binaries use the canonical stable product tag, the checkout commit and its UTC timestamp. Core and Agent product versions align at release time. Agent API compatibility still depends on protocol 1 and the credentialless executor shipped in the same bundle.

On pull requests and stable product tags, the Agent workflow builds, runs and scans both Linux targets on native GitHub-hosted Ubuntu runners. It generates per-architecture SPDX inventories and exercises installation, systemd, managed and legacy enrollment, TCP policy, restart, upgrade while enrolled, rollback and revocation using isolated fixtures. Product publication starts only when a version tag is pushed.

The product tag workflow owns the release. It requires a protected, annotated `vX.Y.Z` tag referencing a commit reachable from `main` that matches `internal/buildinfo/VERSION`. Restrict who can create product tags, prevent tag updates and deletion, protect release workflow changes, and configure authorized reviewers for the `agent-release` environment, and enable GitHub attestations before publishing. After validated Core image publication, it attests both Agent archives, the three standalone scripts, the Agent and Core inventories, and `checksums.txt`. It verifies the new assets in a draft before marking the release public and checks the public downloads and runs the publicly downloaded installer with Cosign. The Core `latest` alias is promoted only after that verification.

Production activation additionally requires accepted CI results, verified release artifacts, verified ingress and independent egress controls, a trusted OS account and review of the local definition. Container and operational backup restoration gates remain tracked separately in the production runbook.


## Central outbound policy

Agent preflight requires a matching revisioned Agent Allow, an approved literal IP or hostname/address pin, current environment membership and a current lease/policy revision. Legacy installations also retain their configured network boundaries. The installed local executor policy,
networks and capability restrictions remain operator-owned and cannot be
expanded through Core. Stale or unavailable central authorization blocks new
dispatch; an already-admitted operation remains bounded by its lease and timeout.
See [network authorization](NETWORK_AUTHORIZATION.md).
