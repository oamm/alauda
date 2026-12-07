import { useCallback, useRef, useState } from "react";
import { Download, FileKey, Network, ShieldAlert, ShieldCheck } from "lucide-react";
import { getServerTLSAuthority } from "../api";
import { DetailsList, errorText, useAdminData } from "./AdministrationUI";
import { ServerTLSActivationControl } from "./ServerTLSActivation";
import {
  type AgentCertificate,
  CertificateMetadata,
  certificateDate,
  downloadCertificate,
} from "./AgentIdentitySettings";
import {
  Alert,
  Badge,
  Button,
  Card,
  LoadingState,
  StatusIndicator,
} from "./ui";

const url = "/api/v1/settings/tls";

type ServerCertificate = AgentCertificate & {
  dnsNames?: string[];
  ipAddresses?: string[];
};

type TransportMode = "disabled" | "auto" | "manual" | "external";

type ServerTLS = {
  mode: TransportMode;
  https: boolean;
  connectionProtocol?: "http" | "https";
  tlsVersion?: string;
  autoRenew: boolean;
  renewalPaused?: boolean;
  status: string;
  certificate?: ServerCertificate;
  authority?: AgentCertificate;
  configuredHosts?: string[];
  nextRenewalAt?: number;
  lastIssuedAt?: number;
  renewalError?: string;
  certificateSource?: string;
  origins?: Record<string, string>;
  publicBaseURL?: string;
  trustedProxies?: string[];
  externalIngressVerified?: boolean;
};

const modes = {
  auto: {
    label: "Managed TLS", icon: ShieldCheck, summary: "Core issues and renews its server certificate.",
    instructions: "Set server.tlsMode to auto and configure the Core DNS names and IP addresses in server.tlsHosts. Keep the TLS directory on persistent storage and distribute the public CA through a trusted channel.",
  },
  manual: {
    label: "Custom TLS certificate", icon: FileKey, summary: "Core serves a certificate supplied by your deployment.",
    instructions: "Set server.tlsMode to manual, provide PEM files in server.tlsCert and server.tlsKey, and provision client trust for the supplied certificate chain.",
  },
  external: {
    label: "External TLS termination", icon: Network, summary: "A trusted proxy serves HTTPS and connects to Core over private HTTP.",
    instructions: "Set server.tlsMode to external. Configure the public HTTPS origin in server.publicBaseURL and the proxy IP addresses or CIDRs in server.trustedProxies. Isolate the Core listener and have the proxy overwrite the forwarding headers.",
  },
  disabled: {
    label: "HTTP only", icon: ShieldAlert, summary: "Core serves unencrypted HTTP.",
    instructions: "Set server.tlsMode to disabled. To use browser sessions on a private HTTP endpoint, explicitly set server.publicBaseURL to that HTTP origin. Keep the listener on an authorized private interface.",
  },
};

export function ServerTLSSettings() {
  const [revision, refresh] = useState(0);
  const [downloading, setDownloading] = useState(false);
  const [downloadError, setDownloadError] = useState("");
  const [selection, setSelection] = useState<TransportMode>();
  const result = useAdminData<ServerTLS>(url, revision, true);
  const state = result.data;
  const lastRefresh = useRef("");
  const refreshCertificate = useCallback((completed: string) => {
    if (lastRefresh.current === completed) return;
    lastRefresh.current = completed;
    refresh((current) => current + 1);
  }, []);

  async function download() {
    setDownloading(true);
    setDownloadError("");
    try {
      downloadCertificate(await getServerTLSAuthority(), "alauda-ca.crt");
    } catch (error) {
      setDownloadError(errorText(error));
    } finally {
      setDownloading(false);
    }
  }

  if (result.error)
    return <Alert tone="danger" title="TLS settings unavailable">{result.error}</Alert>;
  if (!state) return <LoadingState label="Loading TLS settings" />;

  const names = state.certificate?.dnsNames ?? [];
  const addresses = state.certificate?.ipAddresses ?? [];
  const browserProtocol = window.location.protocol === "https:" ? "HTTPS" : "HTTP";
  const active = modes[state.mode];
  const selected = selection ?? state.mode;
  const isExternal = state.mode === "external";
  const formattedDate = (epoch?: number) => epoch ? certificateDate(epoch) : undefined;

  return (
    <div className="admin-stack max-w-4xl">
      <Card className="admin-stack p-4">
        <h3>Transport configuration</h3>
        <p className="admin-secondary">The deployment controls the listener. Select a mode to review its setup requirements.</p>
        <div className="server-transport-modes" role="group" aria-label="Transport setup options">
          {(Object.keys(modes) as TransportMode[]).map((mode) => {
            const { icon: Icon, label, summary } = modes[mode];
            return <button key={mode} type="button" aria-pressed={selected === mode}
              className="server-transport-option" onClick={() => setSelection(mode)}>
              <Icon size={17} aria-hidden="true" />
              <span><strong>{label}</strong><small>{summary}</small></span>
              {state.mode === mode && <Badge>Active</Badge>}
            </button>;
          })}
        </div>
        <div className="server-transport-instructions" aria-live="polite">
          <strong>{modes[selected].label} setup</strong>
          <p className="admin-secondary">{modes[selected].instructions}</p>
          <p className="admin-secondary">Apply changes through deployment configuration and restart Core. Keep the previous settings available for rollback.</p>
        </div>
      </Card>
      <Card className="admin-stack p-4">
        <h3>Transport overview</h3>
        <DetailsList items={[
          ["Effective mode", active.label],
          ["Mode source", state.origins?.mode ?? "Deployment configuration"],
          ["Browser connection", browserProtocol],
          ["Core request transport", state.connectionProtocol?.toUpperCase()],
          ["Negotiated TLS", state.tlsVersion],
          ["Core listener", state.https ? "HTTPS" : "HTTP"],
          ["Public endpoint", state.publicBaseURL],
          ["Public endpoint source", state.origins?.publicBaseURL],
          ["Trusted proxies", isExternal ? state.trustedProxies?.join(", ") : undefined],
          ["Trusted proxy source", isExternal ? state.origins?.trustedProxies : undefined],
          ["Ingress request", isExternal ? state.externalIngressVerified ? "Received through a trusted proxy over public HTTPS" : "Trusted HTTPS ingress not observed" : undefined],
          ["Local certificates", state.https ? undefined : "Not in use"],
          ["Certificate health", state.https ? <StatusIndicator domain="certificate" status={state.status} /> : undefined],
          ["External certificate management", isExternal ? "Managed by the proxy or ingress" : undefined],
          ["Automatic renewal", !state.https ? "Not applicable" : state.renewalPaused ? "Paused during activation" : state.mode === "auto" ? state.autoRenew ? "Enabled" : "Disabled" : "Managed by the deployment"],
        ]} />
        {isExternal && <Alert tone="info" title="TLS is managed upstream">The proxy or ingress serves the public certificate. Core receives HTTP and depends on the deployment to isolate that connection. Check public certificate validity from the client network.</Alert>}
        {state.mode === "disabled" && <Alert tone="warning" title="Core serves unencrypted HTTP">Credentials and service discovery information may travel without encryption. Restrict HTTP to an explicitly authorized private network or loopback interface.</Alert>}
        {state.renewalError && <Alert tone="danger" title="Renewal needs attention">{state.renewalError}</Alert>}
      </Card>
      {state.certificate && (
        <Card className="admin-stack p-4">
          <h3>Server certificate</h3>
          <CertificateMetadata certificate={state.certificate} />
          {state.lastIssuedAt !== undefined && <DetailsList items={[
            ["Last issuance or renewal", formattedDate(state.lastIssuedAt)],
            ["Next renewal window", formattedDate(state.nextRenewalAt)],
          ]} />}
          <h3>Subject alternative names</h3>
          {names.length || addresses.length ? (
            <div className="flex flex-wrap gap-2" aria-label="Certificate subject alternative names">
              {names.map((name) => <Badge key={"dns:" + name}>{name}</Badge>)}
              {addresses.map((ip) => <Badge key={"ip:" + ip}>{ip}</Badge>)}
            </div>
          ) : <p className="admin-secondary">The certificate contains no DNS or IP SAN entries.</p>}
        </Card>
      )}
      {state.authority && (
        <Card className="admin-stack p-4">
          <h3>Managed server certificate authority</h3>
          <CertificateMetadata certificate={state.authority} />
          <div className="admin-actions">
            <Button loading={downloading} onClick={() => void download()}>
              <Download size={16} aria-hidden="true" /> Download public CA certificate
            </Button>
          </div>
          {downloadError && <Alert tone="danger" title="CA download failed">{downloadError}</Alert>}
        </Card>
      )}
      {state.https && <Card className="admin-stack p-4">
        <h3>Certificate management</h3>
        <p className="admin-secondary">Mode, hostnames, storage location, and automatic renewal are deployment settings. Changes require a Core restart.</p>
        <DetailsList items={[
          ["Mode source", state.origins?.mode],
          ["Certificate material", state.certificateSource ?? active.label],
          ["Hostname source", state.mode === "auto" ? state.origins?.hosts : undefined],
          ["Configured hosts", state.configuredHosts?.join(", ")],
          ["Storage source", state.mode === "auto" ? state.origins?.directory : undefined],
          ["Renewal policy source", state.mode === "auto" ? state.origins?.autoRenew : undefined],
        ]} />
        {state.mode === "auto" && <ServerTLSActivationControl onCompleted={refreshCertificate} />}
      </Card>}
    </div>
  );
}
