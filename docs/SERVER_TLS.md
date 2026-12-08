# Server TLS and certificates

Alauda can serve HTTPS directly on its existing Core port. Managed HTTPS uses a dedicated server CA and a persistent private directory. Distribute the public CA through a trusted deployment channel before a client sends a password, enrollment token, or bearer credential.

## Start a new single-Core installation

Use a versioned Core image that includes managed TLS. Managed HTTPS enables the native HTTPS transaction in Settings by default. The command here binds the local host and authorizes two loopback identities. For remote access select the actual external DNS names and IP addresses in `REGISTRY_TLS_HOSTS` and publish the port at the intended ingress boundary.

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
  tlsOwnership: application
  tlsHosts: ["alauda.example.com", "192.0.2.40", "2001:db8::40"]
  tlsDirectory: "./data/tls"
  tlsAutoRenew: true
```

Use exact ASCII DNS names or unscoped unicast IPv4/IPv6 addresses. List the identities clients use, including any stable proxy upstream identity. The bind address and container IP carry no authorization. Set `REGISTRY_CONFIG` or run `registry -c /path/to/config.yaml server` to select the configuration file.

| YAML under `server` | Environment override | Behavior |
| --- | --- | --- |
| `tlsMode` | `REGISTRY_TLS_MODE` | `auto` (managed TLS), `manual` (custom TLS), `external` (proxy TLS), or `disabled` (HTTP only) |
| `tlsOwnership` | `REGISTRY_TLS_OWNERSHIP` | `deployment` or `application`. Application ownership is the default for supported listeners |
| `tlsHosts` | `REGISTRY_TLS_HOSTS` | Comma-separated SAN identities for automatic issuance |
| `tlsDirectory` | `REGISTRY_TLS_DIRECTORY` | Dedicated directory. Defaults to `tls` beside the configured SQLite data path, including `/data/tls` in the image |
| `tlsAutoRenew` | `REGISTRY_TLS_AUTO_RENEW` | Server leaf renewal defaults to enabled in managed mode |
| `tlsCert` | `REGISTRY_TLS_CERT` | Manual PEM certificate chain |
| `tlsKey` | `REGISTRY_TLS_KEY` | Manual PEM private key |
| `publicBaseURL` | `REGISTRY_PUBLIC_BASE_URL` | Exact public origin, including a nondefault port. Required and HTTPS in external mode. An explicitly configured HTTP origin in disabled mode opts that host into HTTP browser sessions |
| `trustedProxies` | `REGISTRY_TRUSTED_PROXIES` | Socket peer IP addresses or CIDRs trusted by external mode. The environment value is comma-separated |

Under deployment ownership, environment variables override YAML, and changes to listener and certificate configuration take effect on restart. An existing deployment without an explicit mode keeps its listener behavior. Both legacy PEM settings select manual HTTPS. Their absence selects HTTP. A partial or incompatible configuration fails startup.

For delegated Docker deployments, mount the YAML file read-only at `/run/alauda/config.yaml`, set `REGISTRY_CONFIG=/run/alauda/config.yaml`, set `tlsDirectory: /data/tls`, and keep the data volume mounted at `/data`. Use the same Core port mapping for subsequent transport changes. Provision the public CA to clients before their first HTTPS login.

The `Server listening` diagnostic reports the bound address, selected protocol, TLS configuration source, and Core build. For native HTTPS it also reports the certificate source, expiry, and SANs. Managed mode includes its certificate directory. Run `registry probe --print-url` on the Core host to verify readiness and print the selected local origin. Settings shows the browser’s protocol separately from the transport Core observed. A TLS terminator can make those values differ.

## Custom TLS certificates

Set `server.tlsMode: manual` with both PEM paths, or use their environment equivalents. Mount the externally issued chain and key read-only in the container. Provision trust and SANs for the client-visible name. The certificate must be within its validity period and match the key. Restart Core after replacing manual material.

For standalone Docker, mount the certificate chain and private key read-only and make them readable by the Core container user. Set `ALAUDA_IMAGE` to the versioned image containing this feature.

```bash
docker run -d --name alauda \
  -p 9700:9700 -v alauda-data:/data \
  --mount type=bind,src=/secure/alauda-tls,dst=/run/alauda-tls,readonly \
  -e REGISTRY_TLS_MODE=manual \
  -e REGISTRY_TLS_CERT=/run/alauda-tls/server.crt \
  -e REGISTRY_TLS_KEY=/run/alauda-tls/server.key \
  "$ALAUDA_IMAGE"
```

## External TLS termination

Set `tlsMode: external` and configure the exact public HTTPS origin and the trusted proxy IPs or CIDRs as Core sees them. Core requires a trusted socket peer, a single `X-Forwarded-Proto: https` and a single `X-Forwarded-Host` matching the configured origin. The trusted proxy can also supply one client IP in `X-Forwarded-For` for audit and rate limiting. Omit that header if the proxy cannot reliably determine the client. Configure the last proxy hop to overwrite forwarding headers. Core rejects lists or conflicting values. RFC `Forwarded` and client-certificate headers are outside this trust contract.

The proxy manages the public certificate, client trust and any HTTP-to-HTTPS redirects. The proxy-to-Core hop is unencrypted. Isolate it with a private network, loopback, a private service plus a network policy, or equivalent controls. Restrict trusted CIDRs to the proxy workloads or addresses. Avoid exposing the Core port directly. Core serves local `/healthz` and `/readyz` probes over HTTP without forwarding headers. Other requests require the configured ingress. The Settings view reports observed ingress metadata. Check the proxy certificate from the client network.

### Standalone Docker with Nginx

In this example Nginx runs on the Docker host. Core's published port is restricted to loopback. `<proxy-peer-IP-or-CIDR>` is the source seen **inside the Core container**. Docker bridge or NAT may translate the proxy's source to a bridge address. Substitute the verified address for your deployment.

```bash
docker run -d --name alauda \
  -p 127.0.0.1:9700:9700 -v alauda-data:/data \
  -e REGISTRY_TLS_MODE=external \
  -e REGISTRY_PUBLIC_BASE_URL=https://alauda.example.com \
  -e 'REGISTRY_TRUSTED_PROXIES=<proxy-peer-IP-or-CIDR>' \
  "$ALAUDA_IMAGE"
```

```nginx
server {
    listen 443 ssl;
    server_name alauda.example.com;
    ssl_certificate     /secure/ingress/fullchain.pem;
    ssl_certificate_key /secure/ingress/private.key;

    location / {
        proxy_pass http://127.0.0.1:9700;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $http_host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header Forwarded "";
        proxy_buffering off;
    }
}
```

Route only the intended host to this virtual server. Reject unexpected hosts at the proxy. If both services run in containers, connect them on a private Docker network and leave Core's port unpublished. Use the Core service name as Nginx's upstream and trust the actual proxy peer. [Nginx proxy documentation](https://nginx.org/en/docs/http/ngx_http_proxy_module.html)

### Kubernetes Ingress

Use a private ClusterIP Service pointing at Core's HTTP port. Configure Core with `REGISTRY_TLS_MODE=external`, `REGISTRY_PUBLIC_BASE_URL=https://alauda.example.com` and `REGISTRY_TRUSTED_PROXIES` set to the verified source addresses of the ingress controller. Set Core's readiness probe to HTTP `/readyz`. Apply network policy or equivalent ingress restrictions to permit the controller and the required health probes. On the controller, configure the forwarding headers described above and ensure client-supplied values are overwritten. If it cannot produce one authenticated client IP, have it omit `X-Forwarded-For` instead of forwarding a client-controlled chain.

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: alauda
spec:
  ingressClassName: <your-controller-class>
  tls:
    - hosts: [alauda.example.com]
      secretName: alauda-ingress-tls
  rules:
    - host: alauda.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: alauda
                port:
                  number: 9700
```

The named Secret holds the ingress certificate and key. The controller's configuration determines the actual last-hop source address and header behavior. [Kubernetes Ingress TLS documentation](https://kubernetes.io/docs/concepts/services-networking/ingress/#tls)

## HTTP-only deployment

`server.tlsMode: disabled` serves plain HTTP and preserves existing certificates. Traffic can expose credentials and service discovery information to network observers. Use a private interface or loopback. To explicitly authorize browser session cookies at a particular HTTP endpoint, set its HTTP origin as `publicBaseURL`. Upgrades without that opt-in preserve the existing cookie policy for legacy downstream TLS deployments.

```bash
docker run -d --name alauda \
  -p 127.0.0.1:9700:9700 -v alauda-data:/data \
  -e REGISTRY_TLS_MODE=disabled \
  -e REGISTRY_PUBLIC_BASE_URL=http://127.0.0.1:9700 \
  "$ALAUDA_IMAGE"
```

## Change transport modes

### Apply a transport change from Settings

Settings uses the existing protected activation journal for Managed TLS, Custom TLS, External TLS termination and HTTP only. Each mode chooses the protocol for new connections on the same bound port. Deployment files and environment variables still supply the bootstrap configuration. Set `tlsOwnership: deployment` for a deployment-controlled listener. Native TLS remains mandatory when Agents are enabled.

Select **Change transport mode**, choose the mode and enter the public origin clients will use. For external termination, provision HTTPS at the proxy first. Enter the actual proxy peer addresses, isolate its HTTP backend and overwrite incoming forwarding headers. For direct HTTP, choose a private origin explicitly. Anyone able to observe that connection can read its traffic. Browser or enterprise HTTPS-only policies can prevent HTTP access at a previously secured hostname.

Managed TLS retains the existing CA and supports selecting approved SANs and automatic renewal. Upload a custom server certificate, its intermediates and matching private key over native HTTPS. From an HTTP backend, first switch to Managed TLS to import a new key, or reuse a previously confirmed custom pair. Core validates the chain against its system trust store or the explicit activation CA file, and checks the selected SANs. Provision client trust independently. Bootstrap certificates with wildcard-only identities need exact approved TLS names for management.

Prepare and activate from the original origin. Core records the previous confirmed state and a 180-second deadline. It verifies the new Core listener locally. For an origin change, follow the candidate link and authenticate at that endpoint. External confirmation also requires a request through the configured HTTPS proxy. When activating direct HTTP from HTTPS, Core expires the initiating browser's Secure cookie and requires a separate HTTP session. Sign in again after rollback if needed. The preparing administrator must confirm before the deadline. Failed verification, deadline expiry or Core restart before confirmation restores the previous configuration.

Keep the journal, CA, original server material and adjacent lock marker together on persistent storage. To return to bootstrap configuration, stop Core, archive `activation.json` in protected storage, and restart with the desired deployment settings. Restore the archived journal only with a compatible bootstrap mode, SAN policy and trust configuration.

The Transport activation dialog validates a proposed mode before preparing the change. Core returns each blocking requirement, its configuration source, and a corrective action. An enabled `agents.enabled` requires Managed TLS or Custom TLS because Agent connections authenticate at the Core listener. Selecting an explicit HTTP origin with Agents disabled produces an unencrypted-transport warning and permits preparation when the remaining requirements pass.

API clients can POST the transport candidate to `/api/v1/settings/tls/activation/prepare?validateOnly=true` using the same administrator authorization as preparation. This returns a sanitized `validation.requirements` list without opening a transaction. Preparation repeats validation against current state. Managed leaf issuance takes place during preparation, and Core probes the actual listener after activation.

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

## Safe certificate activation

In **Settings → TLS & Certificates**, use **Prepare certificate change** for deployment-owned Managed TLS or the transport form for application-owned HTTPS. Preparation validates the new leaf and keeps the confirmed certificate serving. The confirmation window begins on activation. Core persists the deadline and serves the candidate on new TLS handshakes for up to 180 seconds. Core verifies a fresh handshake against its actual listener before enabling confirmation. Confirmation must arrive from the same administrator on a non-resumed connection that Core recorded as using that candidate. Core gives existing connections a short grace period before closing connections that negotiated the previous certificate, including pooled HTTP/2 connections.

The dialog can reconnect after a lost response and recover its transaction ID after a refresh if the browser can load the page. If the browser stops trusting the temporary certificate, keep the existing tab open while Core rolls back. A forced reload may show the browser's TLS error until Core restores the previous certificate. Closing a tab, logging out, or losing connectivity leaves the timer running. A Core restart reconciles any unconfirmed activation to the last confirmed identity, even if confirmation time remained.

Managed renewal uses the existing server CA. To permit PEM replacement, configure `server.tlsActivationCAFile` or `REGISTRY_TLS_ACTIVATION_CA_FILE` with a Core-readable trust bundle approved by the deployment. Core checks the chain and certificate lifetime and requires the DNS and IP SANs to match the existing authorized identities. It never accepts a trust anchor from the browser. A confirmed deployment certificate supersedes managed renewal until a managed leaf is confirmed again. The deployment continues to provision mounted bootstrap keys and upstream proxy certificates.

A fresh Core handshake proves that its listener served the expected fingerprint under its configured trust policy. It does not prove trust in an individual browser, SDK, Agent, or reverse proxy. Provision any new trust before activation. Opening the endpoint in another tab is a manual check. The administrator still confirms in Settings over a connection Core bound to the verified candidate.

## Renewal, backup, and recovery

- The dedicated CA uses ECDSA P-256, a ten-year validity, and server authentication trust. The server leaf uses a distinct key with a maximum 90-day lifetime. Core uses TLS 1.2 or later.
- Keep one Core per managed TLS directory on local persistent storage. Core checks renewal at startup and hourly. The renewal window begins 30 days before the leaf expires. An authorized SAN change reissues the managed leaf on restart. Automatic and immediate managed renewal pause during certificate activation.
- Back up the complete TLS directory and its adjacent `tls.lock` marker while Core is stopped. `ca.crt` is public. `ca.key`, `server.pem`, and the optional `activation.json` journal contain private keys. Keep backup copies encrypted and restrict restore access. Linux requires a private directory and private files. Windows restricts newly generated state to the process account and SYSTEM. Preserve private ACLs on restored folders and protect the parent directory and marker.
- Restore the original CA pair and the matching server bundle together. Core refuses missing or corrupt material when it has evidence of a previous initialization. Losing both the certificate directory and its marker is indistinguishable from a new installation. Protect the mounted volume and its backups accordingly.
- If Core reports recovery failure, stop it and preserve the complete protected TLS directory before making changes. Restore the last known-good snapshot of the directory and deployment trust configuration. To explicitly recover the original managed identity, move `activation.json` out of the directory to protected storage with Core stopped, keep `ca.crt` and `ca.key` in place, and restart in managed mode. Verify the expected CA fingerprint and listener before returning traffic. This discards the activation overlay and uses the original managed bundle or renews that leaf under the same CA if needed.
- Plan CA replacement while the original CA is still valid. Create replacement material in a separate managed directory and distribute the new CA through a separately trusted channel. During the migration, clients that support multiple trust anchors can provision both. Switch Core to the replacement directory after confirming trust and retire the old root after the client migration. Keep the previous material protected for rollback. The agent identity CA is unaffected.
- Use externally managed TLS for multiple Core replicas, or provision the same administrator-managed server certificate and securely distribute its private key to the replicas. Managed certificate directories are single-writer.

For a hostname mismatch, first check the URL clients actually call and verify its SAN. Add the correct DNS name or IP through deployment configuration and restart Core to reissue the managed leaf. For an untrusted authority, compare the exported public certificate fingerprint with the deployment record and provision the correct trust anchor. For an expired managed leaf with automatic renewal disabled, enable renewal and restart if its CA is still valid. Replace an expired CA through the trust migration procedure.

For an SSL protocol error, check which process or container owns the port and whether its startup log says `protocol=http` or `protocol=https`. Sending TLS to an HTTP listener fails before certificate validation. If deploying in Docker, inspect the running container's Core version and published port on the selected Docker host. A rebuilt image does not replace an existing container until the deployment recreates it.

## Restricted HTTP alongside HTTPS

TLS & Certificates includes Internal API compatibility for explicitly authorized
private registry API sources. HTTPS, certificate validation and Agent channels
remain independent. The deployment owns the separate listener port; the application
persists the operational policy and applies it per request without restart.
See [HTTP API compatibility](HTTP_API_COMPATIBILITY.md) for exact keys, routes,
source/proxy rules, migration and deployment requirements.
