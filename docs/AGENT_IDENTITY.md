# Agent certificate identity

The existing HTTPS origin and server certificate continue to belong to the deployment. Agent certificates use separate trust material. Core verifies possession of the TLS client key and matches the leaf SHA-256 fingerprint to the authorized agent record. Administrative APIs retain their human RBAC and environment scoping.

## Protocol

All machine requests are POST under /agent/v1/ with Alauda-Protocol 1 and no query. Certificate clients connect directly to Core or through TCP TLS passthrough.

| Operation | Authentication and result |
| --- | --- |
| certificates/enroll | Single-use invitation bearer, hostname, architecture, version and PEM CSR. Returns the authorized identity and public certificates. |
| certificates/identity | Active external client certificate. Returns the enrolled identity metadata. |
| certificates/renew | Active managed client certificate and fresh PEM CSR. Returns a staged replacement certificate. |
| certificates/activate | Staged replacement client certificate. Promotes the replacement and invalidates the previous certificate and access session. Retrying with the active certificate is safe. |
| auth/token and auth/status | Active client certificate for certificate identities. Existing machine bearer for legacy identities. |
| heartbeat, jobs/poll, jobs/complete and leave | Existing two-minute session and sequence checks. Certificate identities additionally require the exact active certificate on the connection. |

GET /api/v1/settings/agents reports the configured agent HTTPS endpoint, available authentication modes and an explanation for each unavailable mode. Agent environment edits require both management and enrollment capabilities and the previously observed environment IDs.

Administrative routes extend /api/v1/settings/agents. GET /certificate-authority returns deployment policy, public CA metadata and state. POST /certificate-authority/initialize initializes the managed CA once and requires unrestricted Administrator access. POST /enrollments accepts explicit environmentIds (or the original environmentId for a single grant) and an optional mode (Legacy, Managed, External). External enrollment supplies a public certificate chain and returns no token. POST /{id}/enrollment manages managed invitations using an explicit Replace or Revoke action. GET /{id}/certificate returns the registered public leaf. PUT /{id}/certificate explicitly replaces an external certificate. Only a human credential with management and enrollment authority can recover a revoked external identity. No request returns a private key.

## Deploy Core

Use a Core build containing migration 037 and an Agent build containing `enroll` and `enroll-external`. Preserve the Core database and deployment-managed HTTPS certificate. Upgrade all Core replicas before enrolling certificate-based agents. Use the same policy and custody key on all replicas of that database.

```yaml
server:
  tlsCert: /run/alauda/tls/fullchain.pem
  tlsKey: /run/alauda/tls/key.pem
agents:
  enabled: true
  coreUrl: https://alauda.example.com
  certificates:
    managed: true
    # Optional for coexistence or external-only mode
    # externalCAFile: /run/alauda/tls/external-agent-client-ca.pem
    lifetimeHours: 720
    renewalHours: 168
    enrollmentMinutes: 15
```

Merge this fragment into the existing Core configuration, using paths visible to Core. For standalone Docker, mount the configuration and certificates read-only, preserve the persistent SQLite volume or PostgreSQL connection, and provision the environment through the deployment's secret facility. Compose and native deployments use the same configuration and environment. Restart Core after changing its TLS files, policy or CA bundle. Recreate a container with its original storage, networking and ports when changing its environment.

Managed mode uses `ALAUDA_AGENT_CA_KEY`, a standard Base64 encoding of 32 independently generated random bytes. Provision it through the deployment secret store. Use a distinct key for [Infisical provider credential custody](EXTERNAL_SECRET_PROVIDERS.md#encryption-key-files). Keep the Agent CA key out of YAML, database backups, command arguments, images and logs. Core stores the P-256 signing key in an AES-256-GCM envelope bound to the public CA certificate using a random nonce and a key identifier. A compromised Core with access to the protection key can sign certificates. External-only and legacy installations do not require the key.

An unrestricted administrator initializes the five-year CA once from **Settings / Agent identity**. Record its displayed fingerprint. An existing CA row prevents initialization, including when custody is missing or invalid. An intact public CA can still authenticate existing certificates when custody is unavailable. Issuance stops when the CA cannot cover the configured lifetime. Policy applies to future certificates. The lifetime is 24 to 2160 hours, the renewal window is positive and shorter than the lifetime, and invitations expire after 1 to 15 minutes.

Core's native listener requests a client certificate when certificate identity is configured. Web administration and enrollment bootstrap can establish server-authenticated TLS. Normal certificate-based machine operations require proof of client key possession and current application authorization. Use direct HTTPS or Layer 4 TLS passthrough. TLS termination and re-encryption cannot convey the original agent key proof. Core ignores forwarded client certificate headers.

## Enroll and verify

1. In **Agents / Add agent**, select a name and authorized environment. Select **Alauda Managed** and generate the single-use token. Copy it while the dialog is open.
2. [Install the verified Agent package](AGENT.md#install-an-official-release) and use its privilege-dropping wrapper, or run the Linux binary under the dedicated service account. Copy the join command from the dialog or enter the token at the hidden prompt. Use `--token-stdin` with protected input to keep it out of command arguments.
3. If Core uses a private server CA, provision its trust anchor through a separate trusted channel. The managed agent CA signs client certificates.
4. Wait for an authenticated heartbeat. The `status` and `doctor` commands show identity metadata and verify connectivity. Configure the existing local executor and check assignment using [Agent operations](AGENT.md).

```sh
sudo alauda-agent join --managed --core 'https://alauda.example.com'
sudo alauda-agent join --managed --core 'https://alauda.example.com' --server-ca '/path/to/trusted-core-ca.pem'
```

The agent generates its private key locally and writes the identity to a single 0600 file atomically. A native installation uses `/var/lib/alauda-agent/identity/core.json`. If running the Linux binary in a container, provision the dedicated non-root account, executor, local policy, and private runtime directories as in the native installation. Persist `/var/lib/alauda-agent/identity` and `/var/lib/alauda-agent/state`. Keep the trusted Core CA file readable by the agent and protected from modification.

Core consumes the invitation when it commits the issued identity. If the agent loses the response or cannot persist the identity, revoke it in Core and use **Re-enroll agent** to issue a replacement token for the same ID. A disabled agent must be enabled explicitly. Use leave or authorized recovery to remove any existing local identity before re-enrolling.

### Externally managed

Configure `agents.certificates.externalCAFile` with an approved PEM bundle of dedicated client roots. In Agents, register the public leaf followed by any intermediates. Core verifies validity, algorithm, and client-authentication usage. The live TLS certificate must match the authorized fingerprint. Use a separate private key per agent.

```sh
sudo alauda-agent enroll-external --core https://alauda.example.com --certificate /path/to/client-chain.pem --key /path/to/client-key.pem
```

The key file must belong to the service user with restrictive permissions. It stays on the agent. Add `--server-ca` if Core uses private server trust. For external renewal, issue a replacement externally and bind its public chain in Agents. Stop the agent during cutover, securely move the old identity file out of its runtime directory, register the replacement locally, and restart the service. Confirm an authenticated heartbeat before destroying the secured old file. Running `leave` would revoke the identity, so use it for decommissioning. Core remembers superseded external fingerprints. External clients do not request managed renewal.

## Renewal, containment, and trust recovery

- **Renewal.** The agent generates a fresh key within its renewal window. It stores the validated candidate privately before confirming key possession to Core. A staged credential can activate for up to five minutes, ending earlier if its predecessor expires. Staging grants no access to jobs. Activation invalidates the previous fingerprint and session. A lost activation response can be retried with the staged key. Failures back off with jitter and preserve the installed file.
- **Containment.** Disablement pauses authorization. Revocation prevents new authentication, renewal, polling and result submission, including on an existing TLS connection. Already-started work is bounded by the local deadline and cancellation checks. Stop the service or isolate the host for immediate containment. Recovery of a managed agent uses a new invitation and key.
- **Backup.** Take a consistent SQLite or PostgreSQL backup, including the encrypted CA row. Retain the matching custody key separately under independent access control. Also preserve verified public fingerprints, current revocation evidence and the external trust configuration. Restore into an isolated Core with the original key, confirm the CA fingerprint, and reconcile agent bindings and revocations against current records before restoring ingress. An older snapshot can restore older authorization.
- **External CA rotation.** Add the approved successor external root to the existing bundle and restart all replicas. Verify both trust chains. Issue and bind the external replacement for each affected agent and verify heartbeats. Remove the previous root and restart all replicas after migration.
- **Managed CA retirement.** This version has a single managed CA slot. Schedule the transition before the issuance cutoff in Settings. An overlapping external trust bundle allows cutover in batches. Register the new external agent, verify its heartbeat and local policy, explicitly move the saved check assignment, and revoke the old managed identity. This mode change uses a new ID. Preserve the existing managed CA record and its backup. Establishing a fresh managed CA requires a separately initialized trust domain and fresh enrollment. Exercise the transition on a disposable deployment before retiring the active trust.
