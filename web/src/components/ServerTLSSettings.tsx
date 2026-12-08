import { useCallback, useEffect, useRef, useState } from "react";
import {
  Copy,
  Download,
  FileKey,
  Network,
  Settings2,
  ShieldAlert,
  ShieldCheck,
} from "lucide-react";
import { getServerTLSAuthority } from "../api";
import { DetailsList, errorText, useAdminData } from "./AdministrationUI";
import {
  ServerTLSActivationControl,
  useServerTLSActivation,
} from "./ServerTLSActivation";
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
  Checkbox,
  ContextualAction,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogBody,
  FormField,
  Input,
  LoadingState,
  StatusIndicator,
  Switch,
  Textarea,
} from "./ui";
import "./server-tls-settings.css";
import { HTTPAPISettings } from "./HTTPAPISettings";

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
  bootstrapAutoRenew?: boolean;
  usesBootstrapRenewal?: boolean;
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
  ownership?: "application" | "deployment";
  canManageTransport?: boolean;
  canUploadCustom?: boolean;
  allowedHosts?: string[];
  requiredHosts?: string[];
};

const modes = {
  auto: {
    label: "Managed TLS",
    icon: ShieldCheck,
    summary: "Core issues and renews its server certificate.",
    instructions:
      "Set server.tlsMode to auto and configure the Core DNS names and IP addresses in server.tlsHosts. Keep the TLS directory on persistent storage and distribute the public CA through a trusted channel.",
  },
  manual: {
    label: "Custom TLS certificate",
    icon: FileKey,
    summary: "Core serves a certificate supplied by your deployment.",
    instructions:
      "Set server.tlsMode to manual, provide PEM files in server.tlsCert and server.tlsKey, and provision client trust for the supplied certificate chain.",
  },
  external: {
    label: "External TLS termination",
    icon: Network,
    summary:
      "A trusted proxy serves HTTPS and connects to Core over private HTTP.",
    instructions:
      "Set server.tlsMode to external. Configure the public HTTPS origin in server.publicBaseURL and the proxy IP addresses or CIDRs in server.trustedProxies. Isolate the Core listener and have the proxy overwrite the forwarding headers.",
  },
  disabled: {
    label: "HTTP only",
    icon: ShieldAlert,
    summary: "Core serves unencrypted HTTP.",
    instructions:
      "Set server.tlsMode to disabled. To use browser sessions on a private HTTP endpoint, explicitly set server.publicBaseURL to that HTTP origin. Keep the listener on an authorized private interface.",
  },
};

function Fingerprint({ value }: { value: string }) {
  const [feedback, setFeedback] = useState("");
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setFeedback("Copied");
    } catch {
      setFeedback("Copy unavailable");
    }
  }
  return (
    <div className="tls-fingerprint">
      <details>
        <summary>
          <code>{value.slice(0, 16)}…</code>
        </summary>
        <code className="break-all">{value}</code>
      </details>
      <Button
        size="sm"
        variant="ghost"
        aria-label="Copy SHA-256 fingerprint"
        onClick={() => void copy()}
      >
        <Copy size={14} aria-hidden="true" />
      </Button>
      {feedback && <small role="status">{feedback}</small>}
    </div>
  );
}

export function ServerTLSSettings() {
  const [revision, refresh] = useState(0);
  const [downloading, setDownloading] = useState(false);
  const [downloadError, setDownloadError] = useState("");
  const [selection, setSelection] = useState<TransportMode>();
  const [draftHosts, setDraftHosts] = useState<string[]>();
  const [draftRenew, setDraftRenew] = useState<boolean | "bootstrap">();
  const [technical, setTechnical] = useState(false);
  const [copyStatus, setCopyStatus] = useState("");
  const [endpoint, setEndpoint] = useState<string>();
  const [proxies, setProxies] = useState<string>();
  const [editing, setEditing] = useState(false);
  const configuration = useRef<HTMLHeadingElement>(null);
  const activation = useServerTLSActivation();
  const result = useAdminData<ServerTLS>(url, revision, true);
  const transaction = activation?.view?.transaction;
  useEffect(() => {
    if (
      transaction?.state === "awaiting_confirmation" &&
      (!transaction.endpoint || transaction.endpoint === window.location.origin)
    ) {
      refresh((current) => current + 1);
    }
  }, [transaction?.id, transaction?.state, transaction?.endpoint]);
  const state = result.data;
  const lastRefresh = useRef("");
  const refreshCertificate = useCallback((completed: string) => {
    if (lastRefresh.current === completed) return;
    lastRefresh.current = completed;
    setEditing(false);
    setSelection(undefined);
    setDraftHosts(undefined);
    setDraftRenew(undefined);
    setEndpoint(undefined);
    setProxies(undefined);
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

  if (result.error && !state)
    return (
      <Alert tone="danger" title="TLS settings unavailable">
        {result.error}
      </Alert>
    );
  if (!state) return <LoadingState label="Loading TLS settings" />;

  const names = state.certificate?.dnsNames ?? [];
  const addresses = state.certificate?.ipAddresses ?? [];
  const browserProtocol =
    window.location.protocol === "https:" ? "HTTPS" : "HTTP";
  const active = modes[state.mode];
  const selected = selection ?? state.mode;
  const isExternal = state.mode === "external";
  const applicationManaged = state.ownership === "application";
  const nativeChoice = selected === "auto" || selected === "manual";
  const editable = editing && state.canManageTransport;
  const hosts = draftHosts ?? state.configuredHosts ?? [];
  const useBootstrapRenewal =
    draftRenew === "bootstrap" ||
    (draftRenew === undefined &&
      (state.usesBootstrapRenewal || state.mode === "manual"));
  const renewal = useBootstrapRenewal
    ? (state.bootstrapAutoRenew ?? true)
    : typeof draftRenew === "boolean"
      ? draftRenew
      : state.autoRenew;
  const sameHost = window.location.hostname
    .replace(/^\[|\]$/g, "")
    .replace(/\.$/, "")
    .toLowerCase();
  const canPrepare = Boolean(activation?.view);
  const candidateURL =
    endpoint ??
    ((selected === state.mode && state.publicBaseURL) ||
      (selected === "disabled" ? "http://" : "https://") +
        window.location.host);
  const technicalRows: [string, string][] = [
    ["Core listener", state.https ? "HTTPS" : "HTTP"],
    ["Negotiated TLS", state.tlsVersion ?? "None"],
    ["Public endpoint", state.publicBaseURL ?? window.location.origin],
    ["Trusted proxies", state.trustedProxies?.join(", ") || "None"],
    ["Certificate source", state.certificateSource ?? "None"],
    ["SHA-256", state.certificate?.fingerprint ?? "None"],
    [
      "Ownership",
      applicationManaged ? "Application managed" : "Deployment managed",
    ],
    ...(state.certificate
      ? (Object.entries({
          Issuer: state.certificate.issuer,
          "Common name": state.certificate.commonName,
          Serial: state.certificate.serial,
          "Public key": state.certificate.algorithm,
          Expires: certificateDate(state.certificate.expiresAt),
          SANs: [...names, ...addresses].join(", "),
        }).filter(([, v]) => Boolean(v)) as [string, string][])
      : []),
    ...(state.authority
      ? ([
          ["CA issuer", state.authority.issuer],
          ["CA fingerprint", state.authority.fingerprint],
          ["CA expiration", certificateDate(state.authority.expiresAt)],
        ] as [string, string][])
      : []),
    [
      "Recovery",
      activation?.view?.recoveryError ??
        activation?.view?.transaction?.state ??
        "No recorded transaction",
    ],
    ...Object.entries(state.origins ?? {}).map(([k, v]): [string, string] => [
      k + " source",
      v,
    ]),
  ];
  const diagnosticText = technicalRows.map((row) => row.join(": ")).join("\n");
  const days =
    state.certificate &&
    Math.ceil((state.certificate.expiresAt * 1000 - Date.now()) / 86_400_000);
  const formattedDate = (epoch?: number) =>
    epoch ? certificateDate(epoch) : undefined;

  return (
    <div className="tls-settings">
      {state.canManageTransport && (
        <ContextualAction
          label="Change transport mode"
          icon={Settings2}
          onClick={() => {
            setEditing(true);
            configuration.current?.focus();
          }}
        />
      )}
      {(state.authority || state.canManageTransport) && (
        <ServerTLSActivationControl
          applicationManaged={applicationManaged}
          onCompleted={refreshCertificate}
        />
      )}
      <dl className="tls-summary" aria-label="Transport summary">
        {[
          ["Effective transport", active.label],
          ["Core listener", state.https ? "HTTPS" : "HTTP"],
          [
            state.https
              ? "Certificate health"
              : isExternal
                ? "Certificate termination"
                : "Encryption",
            state.https ? (
              <StatusIndicator domain="certificate" status={state.status} />
            ) : isExternal ? (
              "Managed upstream"
            ) : (
              "Unencrypted"
            ),
          ],
          [
            state.certificate ? "Remaining validity" : "Browser connection",
            state.certificate
              ? days && days > 0
                ? `${days} ${days === 1 ? "day" : "days"}`
                : "Expired"
              : browserProtocol,
          ],
        ].map(([label, value]) => (
          <div className="tls-summary-item" key={String(label)}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <HTTPAPISettings key={revision} />
 <div className="tls-settings-columns">
        <Card className="tls-settings-panel">
          <h2 ref={configuration} tabIndex={-1}>
            Transport configuration
          </h2>
          <div
            className="server-transport-modes"
            role="group"
            aria-label="Transport setup options"
          >
            {(Object.keys(modes) as TransportMode[]).map((mode) => {
              const { icon: Icon, label, summary } = modes[mode];
              return (
                <button
                  key={mode}
                  type="button"
                  aria-pressed={selected === mode}
                  className="server-transport-option"
                  onClick={() => {
                    setEndpoint(undefined);
                    setSelection(mode);
                    setEditing(true);
                  }}
                >
                  <Icon size={17} aria-hidden="true" />
                  <span>
                    <strong>{label}</strong>
                    <small>{summary}</small>
                  </span>
                  {state.mode === mode ? (
                    <Badge>Active</Badge>
                  ) : editing && selected === mode ? (
                    <Badge>Selected</Badge>
                  ) : null}
                </button>
              );
            })}
          </div>
          {editable ? (
            <div className="tls-transport-form">
              <FormField label="Public endpoint">
                <Input
                  type="url"
                  value={candidateURL}
                  onChange={(e) => setEndpoint(e.target.value)}
                />
              </FormField>
              {selected === "external" && (
                <FormField
                  label="Trusted reverse proxies"
                  hint="IP addresses or CIDRs, separated by commas"
                >
                  <Input
                    value={proxies ?? state.trustedProxies?.join(", ") ?? ""}
                    onChange={(e) => setProxies(e.target.value)}
                  />
                </FormField>
              )}
              {nativeChoice && (
                <fieldset>
                  <legend>Authorized DNS names and IP addresses</legend>
                  <p className="admin-secondary">
                    The deployment sets the allowed names and the identities
                    that must stay in the certificate.
                  </p>
                  <div className="tls-host-options">
                    {state.allowedHosts?.map((name) => {
                      const required =
                        state.requiredHosts?.includes(name) ||
                        name === sameHost;
                      return (
                        <label key={name}>
                          <Checkbox
                            checked={hosts.includes(name)}
                            disabled={required}
                            onCheckedChange={(checked) =>
                              setDraftHosts(
                                checked
                                  ? [...hosts, name]
                                  : hosts.filter((host) => host !== name),
                              )
                            }
                          />
                          <span>
                            {name}
                            {required && <small>Required</small>}
                          </span>
                        </label>
                      );
                    })}
                  </div>
                </fieldset>
              )}
              {selected === "auto" ? (
                <div className="tls-renew-toggle">
                  <label className="tls-renew-toggle">
                    <Switch checked={renewal} onCheckedChange={setDraftRenew} />
                    Automatically renew managed certificates
                  </label>
                  {state.bootstrapAutoRenew !== undefined &&
                    !useBootstrapRenewal && (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setDraftRenew("bootstrap")}
                      >
                        Use bootstrap renewal policy
                      </Button>
                    )}
                </div>
              ) : (
                selected === "manual" && (
                  <p className="admin-secondary">
                    {activation?.view?.canReuseCustom
                      ? "Reuse the confirmed pair or import a replacement over native HTTPS."
                      : state.canUploadCustom
                        ? "Provide the certificate chain and private key in the validation dialog."
                        : "Import a new private key over native HTTPS."}
                  </p>
                )
              )}
              {nativeChoice && !hosts.includes(sameHost) && !endpoint && (
                <Alert tone="warning" title="Open a configured HTTPS endpoint">
                  The candidate must include the hostname used by this console.
                </Alert>
              )}
              <div className="admin-actions">
                <Button
                  variant="primary"
                  disabled={!canPrepare}
                  onClick={() =>
                    activation?.begin({
                      mode: selected,
                      publicBaseURL: candidateURL,
                      ...(selected === "external"
                        ? {
                            trustedProxies: (
                              proxies ??
                              state.trustedProxies?.join(",") ??
                              ""
                            )
                              .split(",")
                              .map((v) => v.trim())
                              .filter(Boolean),
                          }
                        : {}),
                      hosts,
                      autoRenew: selected === "auto" && renewal,
                      ...(selected === "auto" && useBootstrapRenewal
                        ? { useBootstrapRenewal: true }
                        : {}),
                    })
                  }
                >
                  Prepare transport change
                </Button>
              </div>
            </div>
          ) : (
            <details>
              <summary>Setup guidance</summary>
              <p>{modes[selected].instructions}</p>
            </details>
          )}
        </Card>
        {state.certificate && (
          <Card className="tls-settings-panel">
            <h2>Active server certificate</h2>
            <CertificateMetadata
              certificate={state.certificate}
              fingerprint={
                <Fingerprint value={state.certificate.fingerprint} />
              }
            />
            <h3>Subject alternative names</h3>
            {names.length || addresses.length ? (
              <div
                className="flex flex-wrap gap-2"
                aria-label="Certificate subject alternative names"
              >
                {names.map((name) => (
                  <Badge key={"dns:" + name}>{name}</Badge>
                ))}
                {addresses.map((ip) => (
                  <Badge key={"ip:" + ip}>{ip}</Badge>
                ))}
              </div>
            ) : (
              <p className="admin-secondary">
                The certificate contains no DNS or IP SAN entries.
              </p>
            )}
          </Card>
        )}
        <Card className="tls-settings-panel">
          <h2>Transport and trust</h2>
          <DetailsList
            items={[
              ["Browser connection", browserProtocol],
              ["Core listener", state.https ? "HTTPS" : "HTTP"],
              ...(state.tlsVersion
                ? [["Negotiated TLS", state.tlsVersion] as [string, string]]
                : []),
              [
                "Certificate trust",
                state.https || isExternal
                  ? "Evaluated by each client"
                  : "No TLS on this connection",
              ],
              ...(state.publicBaseURL
                ? [["Public endpoint", state.publicBaseURL] as [string, string]]
                : []),
              ...(isExternal
                ? ([
                    [
                      "Trusted proxies",
                      state.trustedProxies?.join(", ") || "None",
                    ],
                    [
                      "Ingress request",
                      state.externalIngressVerified
                        ? "Received through a trusted proxy over public HTTPS"
                        : "Trusted HTTPS ingress not observed",
                    ],
                  ] as [string, string][])
                : []),
            ]}
          />
          {state.mode === "disabled" && (
            <Alert tone="warning" title="Core serves unencrypted HTTP">
              Use an authorized private network or loopback interface.
            </Alert>
          )}
          <Button onClick={() => setTechnical(true)}>
            View technical details
          </Button>
        </Card>
        <Dialog open={technical} onOpenChange={setTechnical}>
          <DialogContent className="settings-diagnostics">
            <DialogHeader>
              <DialogTitle>Transport diagnostics</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <DetailsList items={technicalRows} />
              <Button
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(diagnosticText);
                    setCopyStatus("Copied");
                  } catch {
                    setCopyStatus("Clipboard unavailable");
                  }
                }}
              >
                Copy diagnostics
              </Button>
              <span role="status">{copyStatus}</span>
              {copyStatus === "Clipboard unavailable" && (
                <Textarea
                  readOnly
                  aria-label="Diagnostics to copy"
                  value={diagnosticText}
                  rows={4}
                  onFocus={(e) => e.currentTarget.select()}
                />
              )}
            </DialogBody>
          </DialogContent>
        </Dialog>
        {state.https && (
          <Card className="tls-settings-panel tls-management">
            <h2>Certificate management</h2>
            <DetailsList
              items={[
                [
                  "Automatic renewal",
                  state.renewalPaused
                    ? "Paused during activation"
                    : state.mode === "auto"
                      ? state.autoRenew
                        ? "Enabled"
                        : "Disabled"
                      : "Externally issued",
                ],
                ...(state.lastIssuedAt
                  ? [
                      [
                        "Last issuance or renewal",
                        formattedDate(state.lastIssuedAt),
                      ] as [string, string | undefined],
                    ]
                  : []),
                ...(state.nextRenewalAt
                  ? [
                      [
                        "Next renewal window",
                        formattedDate(state.nextRenewalAt),
                      ] as [string, string | undefined],
                    ]
                  : []),
              ]}
            />
            {state.renewalError && (
              <Alert tone="danger" title="Renewal needs attention">
                {state.renewalError}
              </Alert>
            )}
            {state.canManageTransport &&
              state.mode === "auto" &&
              activation?.view?.canPrepare &&
              state.configuredHosts?.includes(sameHost) && (
                <div className="admin-actions">
                  <Button
                    onClick={() =>
                      activation.begin({
                        mode: "auto",
                        publicBaseURL:
                          state.publicBaseURL ?? window.location.origin,
                        hosts: state.configuredHosts ?? [],
                        autoRenew: state.autoRenew,
                        ...(state.usesBootstrapRenewal
                          ? { useBootstrapRenewal: true }
                          : {}),
                      })
                    }
                  >
                    Renew managed certificate
                  </Button>
                </div>
              )}

            {state.authority && (
              <>
                <div className="admin-actions">
                  <Button loading={downloading} onClick={() => void download()}>
                    <Download size={16} aria-hidden="true" /> Download public CA
                    certificate
                  </Button>
                </div>
                {downloadError && (
                  <Alert tone="danger" title="CA download failed">
                    {downloadError}
                  </Alert>
                )}
              </>
            )}
          </Card>
        )}
      </div>
    </div>
  );
}
