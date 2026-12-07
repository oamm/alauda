# Server TLS and certificates

Alauda can serve HTTPS directly on its existing Core port. Managed HTTPS uses a dedicated server CA and a persistent private directory. Distribute the public CA through a trusted deployment channel before a client sends a password, enrollment token, or bearer credential.

## Start a new single-Core installation

Use a versioned Core image that includes managed TLS. This example binds the local host and authorizes both loopback identities. For remote access select the actual external DNS names and IP addresses in `REGISTRY_TLS_HOSTS` and publish the port at the intended ingress boundary.

```sh
docker volume create alauda-data
docker run -d --name alauda --restart unless-stopped \
  -p 127.0.0.1:9700:9700 \
  -v alauda-data:/data \
  -e REGISTRY_TLS_MODE=auto \
  -e REGISTRY_TLS_HOSTS=localhost,127.0.0.1 \
  "$ALAUDA_IMAGE"

docker cp alauda:/data/tls/ca.crt ./alauda-ca.crt
curl --cacert ./alauda-ca.crt https://127.0.0.1:9700/readyz
```

Obtain the CA via authenticated Docker administration or the protected filesystem. Confirm its SHA-256 fingerprint with the deployment operator. The **TLS & Certificates** view shows the server certificate and CA fingerprints and exports the public CA to an already trusted administrator session. The bootstrap administrator credential is distributed separately through [container administration](DOCKER.md).

The image runs as UID/GID 1000. For a bind mount, provision the data directory for that service user. Docker's health check runs `registry probe`. It verifies native HTTPS using the deployment's local trust file and a certificate identity, then checks database readiness. In manual mode this local probe uses the operator-mounted certificate as its trust anchor. External clients verify the published server identity against their approved CA.

## Configure a standalone binary or mounted file

```yaml
server:
  address: "0.0.0.0"
  port: 9700
  tlsMode: auto
  tlsHosts: ["alauda.example.com", "192.0.2.40", "2001:db8::40"]
  tlsDirectory: "./data/tls"
  tlsAutoRenew: true
```

Use exact ASCII DNS names or unscoped unicast IPv4/IPv6 addresses. List the identities clients use, including any stable proxy upstream identity. The bind address and container IP carry no authorization. Set `REGISTRY_CONFIG` or run `registry -c /path/to/config.yaml server` to select the configuration file.

| YAML under `server` | Environment override | Behavior |
| --- | --- | --- |
| `tlsMode` | `REGISTRY_TLS_MODE` | `auto`, `manual`, or `disabled` |
| `tlsHosts` | `REGISTRY_TLS_HOSTS` | Comma-separated SAN identities for automatic issuance |
| `tlsDirectory` | `REGISTRY_TLS_DIRECTORY` | Dedicated directory. Defaults to `tls` beside the configured SQLite data path, including `/data/tls` in the image |
| `tlsAutoRenew` | `REGISTRY_TLS_AUTO_RENEW` | Server leaf renewal defaults to enabled in managed mode |
| `tlsCert` | `REGISTRY_TLS_CERT` | Manual PEM certificate chain |
| `tlsKey` | `REGISTRY_TLS_KEY` | Manual PEM private key |

Environment overrides YAML. Changes to mode, SANs, certificate directory, renewal policy, or manual PEM files take effect on restart. An existing deployment without an explicit mode keeps its listener behavior. Both legacy PEM settings select manual HTTPS. Their absence selects HTTP. A partial or incompatible configuration fails startup.

The `Server listening` diagnostic reports the bound address, selected protocol, TLS configuration source, and Core build. For native HTTPS it also reports the certificate source, expiry, and SANs. Managed mode includes its certificate directory. Run `registry probe --print-url` on the Core host to verify readiness and print the selected local origin. Settings shows the browser’s protocol separately from the transport Core observed. A TLS terminator can make those values differ.

## Manual certificates and externally terminated TLS

Set `server.tlsMode: manual` with both PEM paths, or use their environment equivalents. Mount the externally issued chain and key read-only in the container. Provision trust and SANs for the client-visible name. The certificate must be within its validity period and match the key. Restart Core after replacing manual material.

For TLS termination at a trusted reverse proxy or Kubernetes Ingress, disable native TLS explicitly only when the backend hop is an authorized private HTTP connection. Restrict that hop with independent network controls and preserve the original Host for authenticated browser requests. Core relies on its native TLS connection for TLS-sensitive privileges. Forwarded protocol and client-certificate headers carry no authority. Agent certificate enrollment and authenticated agent requests can use direct TLS or TLS passthrough. Choose manual or managed HTTPS between proxy and Core when the backend hop also requires encryption.

`server.tlsMode: disabled` or `REGISTRY_TLS_MODE=disabled` serves HTTP. Clients on an unencrypted hop can expose credentials and service data to observers. Keep HTTP on loopback or an isolated, authorized backend network. Core does not switch automatically to HTTP when a TLS configuration fails.

## Agent and SDK trust

The Agent verifies Core's URL identity with the system trust store or an explicitly provisioned public CA. Copy the CA to the host using a trusted channel and use the existing `install.sh --server https://alauda.example.com:9700 --ca-file /secure/path/alauda-ca.crt` workflow. Agent authentication, client certificate issuance, renewal, and revocation remain part of the independent [agent identity lifecycle](AGENT_IDENTITY.md).

For the .NET SDK, configure an absolute HTTPS registry URL and the private CA path through existing registration:

```csharp
services.AddAlaudaClient(options =>
{
    options.BaseAddress = new Uri("https://alauda.example.com:9700/");
    options.Security.TrustedCaCertificatePath = "/run/certs/alauda-ca.crt";
});
```

The SDK still validates the hostname, validity, chain, and server authentication purpose. Private CA trust applies to the configured registry client. Its application configuration key is `Alauda:Security:TrustedCaCertificatePath`, with optional environment override `ALAUDA_TRUSTED_CA_CERTIFICATE_PATH`.

## Renewal, backup, and recovery

- The dedicated CA uses ECDSA P-256, a ten-year validity, and server authentication trust. The server leaf uses a distinct key with a maximum 90-day lifetime. Core uses TLS 1.2 or later.
- Keep one Core per managed TLS directory on local persistent storage. Core checks renewal at startup and hourly. The renewal window begins 30 days before the leaf expires. An authorized SAN change reissues the leaf on restart. An administrator can confirm immediate renewal in **Settings → TLS & Certificates**. New connections use the new certificate after atomic replacement. Existing connections can complete with their existing TLS session.
- Back up the complete TLS directory and its adjacent `tls.lock` marker while Core is stopped. `ca.crt` is public. `ca.key` and the atomic `server.pem` bundle contain private keys. Keep backup copies encrypted and restrict restore access. Linux requires a private directory and private files. Windows restricts newly generated state to the process account and SYSTEM. Preserve private ACLs on restored folders and protect the parent directory and marker.
- Restore the original CA pair and the matching server bundle together. Core refuses missing or corrupt material when it has evidence of a previous initialization. Losing both the certificate directory and its marker is indistinguishable from a new installation. Protect the mounted volume and its backups accordingly.
- Plan CA replacement while the original CA is still valid. Create replacement material in a separate managed directory and distribute the new CA through a separately trusted channel. During the migration, clients that support multiple trust anchors can provision both. Switch Core to the replacement directory after confirming trust and retire the old root after the client migration. Keep the previous material protected for rollback. The agent identity CA is unaffected.
- Use externally managed TLS for multiple Core replicas, or provision the same administrator-managed server certificate and securely distribute its private key to the replicas. Managed certificate directories are single-writer.

For a hostname mismatch, first check the URL clients actually call and verify its SAN. Add the correct DNS name or IP through deployment configuration and restart Core to reissue the managed leaf. For an untrusted authority, compare the exported public certificate fingerprint with the deployment record and provision the correct trust anchor. For an expired managed leaf with automatic renewal disabled, enable renewal and restart if its CA is still valid. Replace an expired CA through the trust migration procedure.

For an SSL protocol error, check which process or container owns the port and whether its startup log says `protocol=http` or `protocol=https`. Sending TLS to an HTTP listener fails before certificate validation. If deploying in Docker, inspect the running container's Core version and published port on the selected Docker host. A rebuilt image does not replace an existing container until the deployment recreates it.
