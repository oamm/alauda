import { useState, type ReactNode } from "react";
import { ArrowUpRight, Download, Fingerprint } from "lucide-react";
import { DetailsList, errorText, send, useAdminData } from "./AdministrationUI";
import { agentsURL } from "./agent-inventory";
import {
  Alert,
  Button,
  Card,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  LoadingState,
} from "./ui";

export type AgentCertificate = {
  commonName: string;
  issuer: string;
  fingerprint: string;
  serial: string;
  algorithm: string;
  issuedAt: number;
  expiresAt: number;
};

export function certificateDate(timestamp: number) {
  return (
    new Date(timestamp * 1000).toLocaleString(undefined, {
      dateStyle: "medium",
      timeStyle: "short",
      timeZone: "UTC",
    }) + " UTC"
  );
}

export function CertificateMetadata({
  certificate,
  fingerprint,
}: {
  certificate: AgentCertificate;
  fingerprint?: ReactNode;
}) {
  const days = Math.max(
    0,
    Math.floor((certificate.expiresAt * 1000 - Date.now()) / 86_400_000),
  );
  return (
    <DetailsList
      items={[
        ["Common name", certificate.commonName || undefined],
        ["Issuer", certificate.issuer || undefined],
        [
          "SHA-256 fingerprint",
          fingerprint ?? <code className="agent-certificate-fingerprint">
            {certificate.fingerprint}
          </code>,
        ],
        [
          "Serial number",
          <code className="agent-certificate-fingerprint">
            {certificate.serial}
          </code>,
        ],
        ["Public key algorithm", certificate.algorithm],
        ["Issued", certificateDate(certificate.issuedAt)],
        ["Expires", certificateDate(certificate.expiresAt)],
        [
          "Remaining validity",
          days === 0 && certificate.expiresAt * 1000 > Date.now()
            ? "Less than one day"
            : days + (days === 1 ? " day" : " days"),
        ],
      ]}
    />
  );
}

export function downloadCertificate(pem: string, filename: string) {
  const url = URL.createObjectURL(
    new Blob([pem], { type: "application/x-pem-file" }),
  );
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

type Authority = {
  managed: boolean;
  external: boolean;
  externalTrusted: boolean;
  status: string;
  certificate?: AgentCertificate;
  publicCertificate?: string;
  lifetimeHours: number;
  renewalHours: number;
  enrollmentMinutes: number;
  canInitialize: boolean;
  summary: {
    valid: number;
    expiring: number;
    expired: number;
    revoked: number;
    pending: number;
  };
};

const authorityURL = agentsURL + "/certificate-authority";
const diagnostics: Record<string, string> = {
  "Custody unavailable":
    "Provision the separate ALAUDA_AGENT_CA_KEY deployment secret and restart Core. Restore the original key for an existing authority.",
  "Not initialized":
    "Initialize the agent-only authority once the deployment custody key is in place.",
  Invalid:
    "Restore the original CA material from a trusted backup and verify its fingerprint.",
  "Invalid policy":
    "Review certificate policy durations in the deployment configuration.",
  Expired:
    "Managed issuance is unavailable. Use the trust recovery procedure before attempting enrollment.",
  "Rotation required":
    "The authority has insufficient validity for the configured certificate lifetime.",
  "Expiring soon":
    "Plan the trust transition while the existing authority is still valid.",
};

export function AgentIdentitySettings() {
  const [revision, refresh] = useState(0);
  const [confirm, setConfirm] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const result = useAdminData<Authority>(authorityURL, revision);
  const ca = result.data;

  async function initialize() {
    if (saving || !ca?.canInitialize) return;
    setSaving(true);
    setError("");
    try {
      await send(authorityURL + "/initialize", "POST", { confirmed: true });
      setConfirm(false);
      refresh((n) => n + 1);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setSaving(false);
    }
  }

  async function copyFingerprint(fingerprint: string) {
    try {
      await navigator.clipboard.writeText(fingerprint);
      setMessage("Public fingerprint copied.");
    } catch {
      setMessage("Select and copy the SHA-256 fingerprint.");
    }
  }

  if (result.loading && !ca)
    return <LoadingState label="Loading agent identity" />;
  if (result.error || !ca)
    return (
      <Alert tone="danger" title="Agent identity unavailable">
        {result.error}
      </Alert>
    );
  return (
    <div className="settings-content">
      <Card
        className="settings-card shadow-none"
        aria-label="Certificate management"
      >
        <h2>Certificate management</h2>
        <DetailsList
          items={[
            [
              "Alauda Managed",
              ca.managed ? "Enabled by deployment" : "Disabled",
            ],
            [
              "Externally Managed",
              ca.externalTrusted
                ? "External issuers trusted by deployment"
                : ca.external
                  ? "Trust file unavailable or invalid"
                  : "Disabled",
            ],
            [
              "Legacy agents",
              "Existing individual credentials remain supported",
            ],
          ]}
        />
        {ca.managed && ca.externalTrusted && (
          <p>Managed and external identities can coexist on this Core.</p>
        )}
        <p>
          Core uses its deployment-provisioned HTTPS certificate. External
          client certificates are issued and renewed by their external
          authority.
        </p>
      </Card>
      <Card
        className="settings-card shadow-none"
        aria-label="Managed certificate authority"
      >
        <h2>Managed certificate authority</h2>
        <DetailsList
          items={[
            ["Status", ca.status],
            ["Trust scope", "Alauda Agent client authentication"],
            [
              "Key custody",
              ca.certificate
                ? ca.status === "Custody unavailable"
                  ? "Protected key unavailable"
                  : "Protected deployment key"
                : undefined,
            ],
          ]}
        />
        {diagnostics[ca.status] && (
          <Alert
            title="Certificate authority status"
            tone={ca.status === "Not initialized" ? "info" : "warning"}
          >
            {diagnostics[ca.status]}
          </Alert>
        )}
        {ca.certificate && <CertificateMetadata certificate={ca.certificate} />}
        <div className="agent-identity-actions">
          {ca.canInitialize && (
            <Button
              variant="primary"
              onClick={() => {
                setError("");
                setConfirm(true);
              }}
            >
              <Fingerprint size={16} aria-hidden="true" /> Initialize managed CA
            </Button>
          )}
          {ca.publicCertificate && (
            <Button
              variant="secondary"
              onClick={() =>
                downloadCertificate(
                  ca.publicCertificate!,
                  "alauda-agent-ca.pem",
                )
              }
            >
              <Download size={16} aria-hidden="true" /> Download public CA
              certificate
            </Button>
          )}
          {ca.certificate && (
            <Button
              variant="secondary"
              onClick={() => void copyFingerprint(ca.certificate!.fingerprint)}
            >
              Copy public fingerprint
            </Button>
          )}
        </div>
        {message && <p role="status">{message}</p>}
      </Card>
      {ca.managed && (
        <Card
          className="settings-card shadow-none"
          aria-label="Certificate policy"
        >
          <h2>Certificate policy</h2>
          <DetailsList
            items={[
              [
                "Client certificate lifetime",
                ca.lifetimeHours ? ca.lifetimeHours + " hours" : undefined,
              ],
              [
                "Renewal window",
                ca.renewalHours
                  ? ca.renewalHours + " hours before expiry"
                  : undefined,
              ],
              [
                "Default token lifetime",
                ca.enrollmentMinutes
                  ? ca.enrollmentMinutes + " minutes"
                  : undefined,
              ],
              ["Automatic renewal", "Managed agent certificates"],
            ]}
          />
          <p>
            Deployment settings apply to future issuance. Existing certificates
            keep their validity and renewal window.
          </p>
        </Card>
      )}
      <Card
        className="settings-card shadow-none"
        aria-label="Agent identity summary"
      >
        <h2>Agent identity summary</h2>
        <DetailsList
          items={[
            ["Valid identities", ca.summary.valid],
            ["Expiring within 7 days", ca.summary.expiring],
            ["Expired certificates", ca.summary.expired],
            ["Revoked identities", ca.summary.revoked],
            ["Pending managed enrollment", ca.summary.pending],
          ]}
        />
        <div>
          <Button asChild variant="secondary">
            <a href="/agents">
              View agents <ArrowUpRight size={15} aria-hidden="true" />
            </a>
          </Button>
        </div>
      </Card>
      <Dialog
        open={confirm}
        onOpenChange={(open) => {
          if (!saving) setConfirm(open);
        }}
      >
        <DialogContent dismissLocked={saving}>
          <DialogHeader>
            <DialogTitle>Initialize managed agent CA?</DialogTitle>
            <DialogDescription>
              This creates a persistent, dedicated trust anchor for managed
              agent client certificates.
            </DialogDescription>
          </DialogHeader>
          {error && (
            <DialogBody>
              <Alert tone="danger" title="Initialization failed">
                {error}
              </Alert>
            </DialogBody>
          )}
          <DialogFooter>
            <Button disabled={saving} onClick={() => setConfirm(false)}>
              Cancel
            </Button>
            <Button
              variant="primary"
              loading={saving}
              onClick={() => void initialize()}
            >
              Initialize certificate authority
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
