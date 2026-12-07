import { useState } from "react";
import { Download, RotateCw } from "lucide-react";
import { getServerTLSAuthority } from "../api";
import { DetailsList, errorText, send, useAdminData } from "./AdministrationUI";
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
  ConfirmationDialog,
  LoadingState,
  StatusIndicator,
} from "./ui";

const url = "/api/v1/settings/tls";

type ServerCertificate = AgentCertificate & {
  dnsNames?: string[];
  ipAddresses?: string[];
};

type ServerTLS = {
  mode: "disabled" | "auto" | "manual";
  https: boolean;
  connectionProtocol?: "http" | "https";
  tlsVersion?: string;
  autoRenew: boolean;
  status: string;
  certificate?: ServerCertificate;
  authority?: AgentCertificate;
  configuredHosts?: string[];
  nextRenewalAt?: number;
  lastIssuedAt?: number;
  renewalError?: string;
  canRenew: boolean;
  origins?: Record<string, string>;
};

const modeNames = {
  auto: "Managed TLS",
  manual: "Administrator-provided certificate",
  disabled: "Disabled",
};

export function ServerTLSSettings() {
  const [revision, refresh] = useState(0);
  const [confirm, setConfirm] = useState(false);
  const [renewing, setRenewing] = useState(false);
  const [downloading, setDownloading] = useState(false);
  const [renewError, setRenewError] = useState("");
  const [downloadError, setDownloadError] = useState("");
  const result = useAdminData<ServerTLS>(url, revision);
  const state = result.data;

  async function renew() {
    setRenewing(true);
    setRenewError("");
    try {
      await send(url + "/renew", "POST", { confirmed: true });
      setConfirm(false);
    } catch (error) {
      setRenewError(errorText(error));
    } finally {
      setRenewing(false);
      refresh((current) => current + 1);
    }
  }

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
  const formattedDate = (epoch?: number) => epoch ? certificateDate(epoch) : undefined;

  return (
    <div className="admin-stack max-w-3xl">
      <Card className="admin-stack p-4">
        <h3>Transport overview</h3>
        <DetailsList items={[
          ["Mode", modeNames[state.mode]],
          ["Browser connection", browserProtocol],
          ["Core connection", state.connectionProtocol?.toUpperCase()],
          ["Negotiated TLS", state.tlsVersion],
          ["Core listener", state.https ? "HTTPS" : "HTTP"],
          ["Certificate health", <StatusIndicator domain="certificate" status={state.status} />],
          ["Automatic renewal", state.mode === "auto" ? state.autoRenew ? "Enabled" : "Disabled" : "Managed by the deployment"],
        ]} />
        {state.connectionProtocol === "http" && browserProtocol === "HTTPS" && <Alert tone="info" title="HTTPS terminates upstream">The browser uses HTTPS. Core received this request over HTTP.</Alert>}
        {!state.https && browserProtocol === "HTTP" && <Alert tone="warning" title="This connection uses HTTP">Use a trusted TLS terminator or enable native HTTPS for remote deployments.</Alert>}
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
          <h3>Server certificate authority</h3>
          <CertificateMetadata certificate={state.authority} />
          <div className="admin-actions">
            <Button loading={downloading} onClick={() => void download()}>
              <Download size={16} aria-hidden="true" /> Download public CA certificate
            </Button>
          </div>
          {downloadError && <Alert tone="danger" title="CA download failed">{downloadError}</Alert>}
        </Card>
      )}
      <Card className="admin-stack p-4">
        <h3>Certificate management</h3>
        <p className="admin-secondary">Mode, hostnames, storage location, and automatic renewal are deployment settings. Changes require a Core restart.</p>
        <DetailsList items={[
          ["Mode source", state.origins?.mode],
          ["Certificate material", modeNames[state.mode]],
          ["Hostname source", state.mode === "auto" ? state.origins?.hosts : undefined],
          ["Configured hosts", state.configuredHosts?.join(", ")],
          ["Storage source", state.mode === "auto" ? state.origins?.directory : undefined],
          ["Renewal policy source", state.mode === "auto" ? state.origins?.autoRenew : undefined],
        ]} />
        {state.canRenew && (
          <div className="admin-actions">
            <Button onClick={() => { setRenewError(""); setConfirm(true); }}>
              <RotateCw size={16} aria-hidden="true" /> Renew server certificate
            </Button>
          </div>
        )}
      </Card>
      {confirm && <ConfirmationDialog
        title="Renew server certificate?"
        description="Core will issue a replacement server certificate from the current authority and use it for new connections."
        confirmLabel="Renew certificate"
        pending={renewing}
        error={renewError}
        onCancel={() => setConfirm(false)}
        onConfirm={() => void renew()}
      />}
    </div>
  );
}
