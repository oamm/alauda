# Alauda Agent 0.1

The Linux agent initiates HTTPS connections to one enrolled Core. Core authorizes a saved check, leases one job and records the individual observation. The agent passes a revision-bound request to the installed Go `alauda-executor` subprocess. Its root-owned policy fixes the destination and operation. Both Core and the subprocess use the existing health policy engine. The agent has no Registry database access.

Protocol 1 supports one assigned check per agent, one execution at a time, and two objectives. TCP uses Network reachability. TLS uses Secure connectivity with a certificate valid for the literal IP. Hostnames, custom certificate warning thresholds, application protocols, service credentials and secret resolution are outside this version. An explicitly configured private IP is supported. Loopback and protected addresses are rejected for distributed assignments.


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

For a source checkout, the [local PowerShell launcher](DEVELOPMENT.md#enable-agents-for-local-development) accepts a trusted certificate, private key, and Agent origin for an opt-in HTTPS launch.

## Install an authorized release

The repository is `oamm/alauda`. The expected tag is `agent-v0.2.0`. These commands require an actual release from the protected tag. Install GitHub CLI from a trusted, signed OS package before downloading the installer. The CLI must support workflow and source-ref attestation verification. Linux with systemd, bash, Python 3, util-linux, coreutils, a CA trust store and an AMD64 or ARM64 CPU are required. GitHub may require authenticated read access for attestation verification. Provision it to the verifying account through the supported GitHub CLI credential mechanism.

```sh
gh release download agent-v0.2.0 --repo oamm/alauda -p install.sh -p uninstall.sh
for f in install.sh uninstall.sh; do
  gh attestation verify "$f" --repo oamm/alauda \
    --signer-workflow oamm/alauda/.github/workflows/agent-release.yml \
    --source-ref refs/tags/agent-v0.2.0 --deny-self-hosted-runners || exit 1
done
sudo bash install.sh --version 0.2.0
sudo alauda-agent status
```

The installer verifies the attested release manifest, hashes the archive and extracts exactly two regular executables and one unit into a temporary directory. The service starts unprivileged with an empty local policy. Root owns the binaries, unit and `/etc/alauda-agent/security-policy.json`. Separate private directories under `/var/lib/alauda-agent` hold the individual identity and runtime state. The CLI wrapper drops root privileges. Reinstalling preserves identity and policy. Manual updates require an explicit, verified version. Use only the published artifacts from a trusted tag.

## Join with an existing individual credential, authorize and observe

1. In **Agents → Add agent**, select a name, environment and lifetime. Generate the enrollment token in the last step. The default and maximum lifetime are fifteen minutes. Copy it before closing the modal.
2. Run `sudo alauda-agent join --core https://alauda.example.com`. Enter the token at the hidden prompt. For automation, pipe the value from a protected input into `sudo alauda-agent join --core https://alauda.example.com --token-stdin`. Avoid arguments, shell history and environment dumps. The daemon picks up the new identity without a restart. An enrolled agent can be online while its execution policy is restricted.
3. Save an instance Health Check for the desired registered IP. Set TCP and Network reachability, or TLS and Secure connectivity. Use the configuration, environment and service UUIDs from the registry. To avoid running the definition from Core while preparing it, first keep its Core-specific destination authorization closed. The v0.1 source selector assigns enabled, saved instance checks.
4. In Security, create an explicit Allow rule for **Agent**, the exact destination IP, port, TCP/TLS protocol, environment and service. Configure the deployment CIDR ceiling and allowed port separately. Existing Core and wildcard Allow rules retain their previous reach. Wildcard Deny rules also restrict agents. An assignment itself grants no destination access.
5. Install the policy below locally as root. Replace every placeholder. Generate a separate executor UUID locally, for example with `uuidgen`. Keep the parent directory and file root-owned and non-writable by the service. Replace the policy atomically. The executor UUID selects a local definition. Core authenticates the remote agent with a separate credential.
6. Run `sudo alauda-agent policy validate`, `sudo alauda-agent policy show` and `sudo alauda-agent doctor`. At the next heartbeat the agent reports its policy and configuration digests. In the saved check editor select the compatible agent under **Execution source** and choose **Apply execution source**. **Test check** waits for that test's own job ID. Scheduled runs use the saved interval with a five-second minimum.
7. Open the agent detail for connectivity, readiness, policy digest, assigned check, recent individual results and administrative audit. The compact journal retains the most recent 100 runs per agent, independently of administrative audit. Each observation records the agent, check, objective, receipt time and reported evidence. The view labels results older than a minute as stale. Agent observations do not overwrite Core or application health. A TCP success or an offline agent provides no proof of operational health.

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

Use a canonical `/128` for a single IPv6 address. For TCP change both protocol and objective to `tcp` and `NetworkReachability`. With TLS the peer certificate needs the registered IP in a subject alternative name. A change to the local network ceiling, definition or Core target forces reevaluation. Other definitions on the same service remain independent.

## Legacy transport, authorization and recovery

Machine API commands use `POST /agent/v1/` with a fixed suffix, `Alauda-Protocol: 1` and a bearer specific to the operation. The invitation authorizes `enroll` once. The identity authorizes `auth/token` and the read-only `auth/status`. Two-minute access tokens authorize `heartbeat`, `jobs/poll`, `jobs/complete` and `leave`. Access requests supply a strictly increasing `Alauda-Sequence`. A renewal invalidates the previous access token. The database stores SHA-256 verifiers of random 256-bit secrets. Protect the individual machine credential on disk. A party holding it can exchange it until revocation.

Core timestamps heartbeats and reports the agent offline after 60 seconds. The worker normally polls every five seconds and sends a heartbeat every fifteen, with jitter. Control requests time out after ten seconds. Errors back off up to a minute plus jitter. No other source takes over. At dispatch and completion, Core checks the assigned agent, enabled state, active check and deployment, environment, configuration and policy. The actual job carries a local definition ID and digests; no hostname, command, script or payload comes from the job. A job's execution budget is the lesser of the check and local budgets, at most 30 seconds. Core allows five additional seconds to report. A local replay ledger is persisted before launch. Accepting the same report twice is idempotent. A new scheduled run may repeat a network observation after a lost report. There is no exactly-once network guarantee.

Human administration is under `/api/v1/settings/agents`. The existing RBAC scopes cover `agents.read`, `agents.enroll`, `agents.manage`, `agents.revoke` and `agents.assign`. Agent audit also requires `security.audit.read`. Environment-filtered human credentials are checked server-side. Application keys and agent credentials cannot administer agents.

| Administrative operation | Method and suffix |
| --- | --- |
| List, filter and paginate | GET collection; search, environment, pageSize, pageToken |
| Inspect metadata, recent evidence, lifecycle audit | GET /{id}, /{id}/history, /{id}/audit |
| Issue a single-use token | POST /enrollments |
| Disable, enable or permanently revoke identity or invitation | POST /{id}/disable, /{id}/enable, /{id}/revoke |
| Eligible sources for a saved check | GET /options/checks/{check} |
| Assign or explicitly return to Core | PUT /{id}/assignment with checkId and expectedCheck |
| Queue a test and follow the returned ID | POST /{id}/test, then GET /{id}/history |

**Revocation.** Revoke in Agents to invalidate access at Core. A leased operation cannot be recalled retroactively. The daemon checks identity and policy during long runs, cancels on control failure, and enforces the local deadline independently. On confirmed revocation it discards the local credential. A temporary outage preserves identity. For immediate containment stop the unit and restrict egress independently of Core.

**Enrollment interrupted.** If Core consumes an invitation and the client fails to persist its identity, revoke the agent in Core and issue a fresh invitation. Join refuses to overwrite an existing identity. The daemon never enrolls itself.

**Leave and uninstall.** Run `sudo alauda-agent leave` and verify revocation in Core. A disconnected leave erases the local credential and reports pending remote revocation. Run the verified `sudo bash uninstall.sh` to remove the service and executables. Configuration and identity are preserved by default. `--purge` explicitly removes their local directories. Purging or uninstalling a host does not revoke a credential copied elsewhere.

**Troubleshooting.** Use `sudo alauda-agent status`, `sudo alauda-agent doctor`, `systemctl status alauda-agent` and `journalctl -u alauda-agent`. A blocked check needs both the current Core permit and the matching local policy. A changed registered target requires a new local definition. A timeout waiting for an agent produces “Execution source unavailable.” Diagnose TLS with the provisioned CA and actual identity. Do not bypass certificate verification.

## Release and acceptance

Build candidate archives with `bash deploy/agent/package.sh x64 dist-agent` and `bash deploy/agent/package.sh arm64 dist-agent`. The following tests use synthetic fixtures:

```sh
go test ./... -count=1
(cd web && npm ci && npm test && npm run build)
```

The Agent workflow builds and scans both Linux targets, emits SPDX inventories and computes checksums. On a disposable GitHub-hosted Linux VM it exercises a real service, HTTPS enrollment, a permitted TCP socket, a denied local destination, restart and revocation. The protected release job attests all assets, verifies the signer and tag, exercises the verified installer and uninstaller on a fresh runner, then creates the release. An administrator must protect `agent-v*` tags and workflow changes, configure the `agent-release` environment and reviewers, and allow artifact attestations. Publication requires a manual dispatch from a protected agent tag whose version matches the binary in the official repository. Pull requests build candidates only.

Production activation additionally requires accepted CI results, verified release artifacts, verified ingress and independent egress controls, a trusted OS account and review of the local definition. Container and operational backup restoration gates remain tracked separately in the production runbook.
