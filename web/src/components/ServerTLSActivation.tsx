import {
  createContext,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { CircleCheck, CircleX, Info, TriangleAlert, Copy } from "lucide-react";
import {
  type TransportValidation,
  APIError,
  getServerTLSAuthority,
  requestTLSActivation,
} from "../api";
import {
  DialogFeedback,
  Alert,
  Button,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FormField,
  Input,
} from "./ui";
import { DetailsList, errorText } from "./AdministrationUI";
import {
  certificateDate,
  downloadCertificate,
  type AgentCertificate,
} from "./AgentIdentitySettings";

export type RuntimeTransport = {
  mode: "auto" | "manual" | "external" | "disabled";
  publicBaseURL?: string;
  trustedProxies?: string[];
  hosts: string[];
  autoRenew: boolean;
  useBootstrapRenewal?: boolean;
};
const modeNames = {
  auto: "Managed TLS",
  manual: "Custom TLS certificate",
  external: "External TLS termination",
  disabled: "HTTP only",
};
function modeName(mode: string) {
  return modeNames[mode as keyof typeof modeNames] ?? "Unsupported mode";
}

function ValidationResults({
  report,
  edit,
}: {
  report: TransportValidation;
  edit: () => void;
}) {
  const blockers = report.requirements.filter(
    (r) => r.status === "Blocking",
  ).length;
  const secondary = report.requirements.filter(
    (r) => r.status === "Not applicable" || r.status === "Not evaluated",
  );
  const severity = {
    Blocking: 0,
    Warning: 1,
    Passed: 2,
    "Not evaluated": 3,
    "Not applicable": 4,
  };
  const visible = report.requirements
    .filter((r) => !secondary.includes(r))
    .sort((a, b) => severity[a.status] - severity[b.status]);
  return (
    <section
      className="transport-validation"
      aria-label="Transport validation results"
    >
      <div className="transport-endpoints">
        <div>
          <small>Current transport</small>
          <strong>{modeName(report.currentMode)}</strong>
          <span>{report.currentEndpoint || "Endpoint unavailable"}</span>
        </div>
        <div>
          <small>Requested transport</small>
          <strong>{modeName(report.requestedMode)}</strong>
          <span>
            {report.candidateEndpoint || "No valid endpoint supplied"}
          </span>
        </div>
      </div>
      {blockers ? (
        <DialogFeedback title={`${blockers} blocking requirement${blockers === 1 ? "" : "s"} must be resolved`}
          message={visible.find((item) => item.status === "Blocking")?.title} />
      ) : <h3 role="status">No blocking requirements found</h3>}
      <ul>
        {visible.map((r) => {
          const Icon =
            r.status === "Blocking"
              ? CircleX
              : r.status === "Warning"
                ? TriangleAlert
                : CircleCheck;
          return (
            <li key={r.code} data-state={r.status}>
              <Icon size={16} aria-hidden="true" />
              <div>
                <strong>{r.title}</strong>
                <p>{r.explanation}</p>
                {r.status === "Blocking" && (
                  <>
                    <dl>
                      {[
                        ["Expected", r.expected],
                        ["Actual", r.actual],
                        ["Property", r.property],
                        ["Source", r.source],
                      ].map(
                        ([label, value]) =>
                          value && (
                            <div key={label}>
                              <dt>{label}</dt>
                              <dd>{value}</dd>
                            </div>
                          ),
                      )}
                    </dl>
                    <p>{r.action}</p>
                    {[
                      "transport_mode",
                      "public_endpoint",
                      "endpoint_scheme",
                      "proxy_mode",
                      "proxy_trust",
                      "managed_renewal",
                      "agents_native_https",
                      "required_identities",
                      "allowed_identities",
                      "endpoint_identity",
                      "certificate_names",
                      "activation_roots",
                      "key_upload_https",
                    ].includes(r.code) && (
                      <Button size="sm" variant="link" onClick={edit}>
                        Edit transport settings
                      </Button>
                    )}
                  </>
                )}
              </div>
              <span
                className="validation-status"
                title={r.code + " · " + r.source}
              >
                {r.status}
              </span>
            </li>
          );
        })}
      </ul>
      {secondary.map((r) => (
        <p className="validation-secondary" key={r.code}>
          <Info size={14} aria-hidden="true" />
          <span>
            {r.title} · {r.status}. {r.explanation}
          </span>
        </p>
      ))}
    </section>
  );
}

type State =
  | "prepared"
  | "applying"
  | "awaiting_confirmation"
  | "confirmed"
  | "rolled_back"
  | "recovery_failed";
type Transaction = {
  id: string;
  state: State;
  previousFingerprint: string;
  candidateFingerprint: string;
  preparedUntil: number;
  activatedAt?: number;
  deadline?: number;
  verifiedAt?: number;
  restoredVerified?: boolean;
  reason?: string;
  endpoint?: string;
  previousTransport?: RuntimeTransport;
  candidateTransport?: RuntimeTransport;
};
type View = {
  transaction: Transaction | null;
  serverTime: number;
  timeoutSeconds: number;
  canPrepare: boolean;
  canUpload: boolean;
  canReuseCustom?: boolean;
  canActivate: boolean;
  canConfirm: boolean;
  canRollback: boolean;
  recoveryError?: string;
  candidateCertificate?: AgentCertificate;
};
type Snapshot = {
  transaction: Transaction;
  offset: number;
  estimatedDeadline?: number;
};
const storageKey = "alauda.tls.activation";
const terminal = ["confirmed", "rolled_back", "recovery_failed"];
const pending = (tx?: Transaction | null) =>
  Boolean(tx && !terminal.includes(tx.state));

function readSnapshot(): Snapshot | undefined {
  try {
    const saved = JSON.parse(
      sessionStorage.getItem(storageKey) ?? "null",
    ) as Snapshot | null;
    if (
      saved?.transaction &&
      typeof saved.transaction.id === "string" &&
      Number.isFinite(saved.offset)
    )
      return saved;
  } catch {
    /* Session storage may be unavailable. */
  }
  return undefined;
}

function storeSnapshot(snapshot?: Snapshot) {
  try {
    if (snapshot) sessionStorage.setItem(storageKey, JSON.stringify(snapshot));
    else sessionStorage.removeItem(storageKey);
  } catch {
    /* Core still owns recovery when session storage is unavailable. */
  }
}

const ActivationContext = createContext<
  | {
      watch: (enabled: boolean) => void;
      begin: (settings?: RuntimeTransport) => void;
      show: () => void;
      view?: View;
      terminalResult?: string;
    }
  | undefined
>(undefined);

export function useServerTLSActivation() {
  return useContext(ActivationContext);
}

export function ServerTLSActivationControl({
  onCompleted,
  applicationManaged = false,
}: {
  onCompleted: (result: string) => void;
  applicationManaged?: boolean;
}) {
  const activation = useContext(ActivationContext);
  const watch = activation?.watch;
  useEffect(() => {
    watch?.(true);
    return () => watch?.(false);
  }, [watch]);
  const result = activation?.terminalResult;
  useEffect(() => {
    if (result) onCompleted(result);
  }, [result, onCompleted]);
  if (
    !activation?.view ||
    (!activation.view.recoveryError &&
      !pending(activation.view.transaction) &&
      (applicationManaged || !activation.view.canPrepare))
  )
    return null;
  return (
    <div className="admin-actions">
      {activation.view.recoveryError && (
        <Alert tone="danger" title="TLS recovery needs attention">
          {activation.view.recoveryError}
        </Alert>
      )}
      {!applicationManaged && activation.view.canPrepare && (
        <Button onClick={() => activation.begin()}>
          Prepare certificate change
        </Button>
      )}
      {pending(activation.view.transaction) && (
        <Button onClick={activation.show}>View pending activation</Button>
      )}
    </div>
  );
}

export function ServerTLSActivationProvider({
  children,
}: {
  children: ReactNode;
}) {
  const [cached, setCached] = useState(readSnapshot);
  const [open, setOpen] = useState(Boolean(cached));
  const [compose, setCompose] = useState(false);
  const [watch, setWatch] = useState(false);
  const [view, setView] = useState<View>();
  const [connected, setConnected] = useState(false);
  const [sessionExpired, setSessionExpired] = useState(false);
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState("");
  const [validation, setValidation] = useState<TransportValidation>();
  const [copyStatus, setCopyStatus] = useState("");
  const [certificate, setCertificate] = useState<File>();
  const [intermediates, setIntermediates] = useState<File>();
  const [key, setKey] = useState<File>();
  const [proposed, setProposed] = useState<RuntimeTransport>();
  const [fileRevision, setFileRevision] = useState(0);
  const [now, setNow] = useState(Date.now);
  const [terminalResult, setTerminalResult] = useState<string>();
  const action = useRef(0);
  const dismissed = useRef<string | undefined>(undefined);
  const known = useRef(cached?.transaction.id);

  function accept(next: View) {
    setView(next);
    setConnected(true);
    setSessionExpired(false);
    setError((message) =>
      message.startsWith("Core did not acknowledge") ? "" : message,
    );
    const tx = next.transaction;
    if (!tx) {
      if (known.current) {
        setError(
          "Core no longer reports this transaction. Check the certificate shown in Settings and inspect Core logs before retrying.",
        );
        known.current = undefined;
        setCached(undefined);
        storeSnapshot();
      }
      return;
    }
    if (pending(tx) && dismissed.current !== tx.id) setOpen(true);
    if (known.current !== tx.id && !pending(tx)) return;
    known.current = tx.id;
    setCompose(false);
    const snapshot = { transaction: tx, offset: next.serverTime - Date.now() };
    setCached(snapshot);
    storeSnapshot(snapshot);
    if (terminal.includes(tx.state)) setTerminalResult(`${tx.id}:${tx.state}`);
  }

  const shouldPoll = (watch || open) && !busy;
  useEffect(() => {
    if (!shouldPoll) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let failures = 0;
    const epoch = action.current;
    async function poll() {
      try {
        const next = await requestTLSActivation<View>("", {
          signal: controller.signal,
        });
        if (controller.signal.aborted || epoch !== action.current) return;
        accept(next);
        failures = 0;
      } catch (error) {
        if (controller.signal.aborted || epoch !== action.current) return;
        setConnected(false);
        if (error instanceof APIError && [401, 403].includes(error.status))
          setSessionExpired(true);
        failures++;
      }
      if (!controller.signal.aborted && epoch === action.current) {
        timer = setTimeout(
          poll,
          failures ? Math.min(8000, 750 * 2 ** failures) : open ? 1200 : 5000,
        );
      }
    }
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [shouldPoll, open]);

  useEffect(() => {
    if (!open) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [open]);

  function begin(settings?: RuntimeTransport) {
    dismissed.current = undefined;
    if (pending(cached?.transaction) || pending(view?.transaction)) {
      setOpen(true);
      return;
    }
    known.current = undefined;
    setError("");
    setCached(undefined);
    storeSnapshot();
    setValidation(undefined);
    setCopyStatus("");
    setProposed(settings);
    setCompose(true);
    setOpen(true);
    if (settings) void run("validate", settings);
  }

  function dismiss() {
    if (busy) return;
    dismissed.current = cached?.transaction.id;
    setOpen(false);
    setCompose(false);
    setCertificate(undefined);
    setIntermediates(undefined);
    setKey(undefined);
    setProposed(undefined);
    setError("");
    if (!pending(cached?.transaction)) {
      known.current = undefined;
      setCached(undefined);
      storeSnapshot();
    }
  }

  async function run(
    operation: "validate" | "prepare" | "activate" | "confirm" | "rollback",
    settings = proposed,
  ) {
    if (busy) return;
    const tx = cached?.transaction;
    if (operation !== "prepare" && operation !== "validate" && !tx) return;
    action.current++;
    setBusy(operation);
    setError("");
    if (operation === "activate" && cached) {
      const clock = Date.now();
      const estimate = {
        ...cached,
        estimatedDeadline:
          clock + cached.offset + (view?.timeoutSeconds ?? 180) * 1000,
      };
      setCached(estimate);
      storeSnapshot(estimate);
      setNow(clock);
    }
    try {
      let body = {};
      if (operation === "prepare" || operation === "validate") {
        body = settings ? { transport: settings } : {};
        if (certificate || key || intermediates) {
          if (!settings && (!certificate || !key)) {
            setError("Choose both the certificate and matching private key.");
            return;
          }
          if (
            (certificate?.size ?? 0) +
              (key?.size ?? 0) +
              (intermediates?.size ?? 0) >
            64 * 1024
          ) {
            setError(
              "The combined PEM files exceed 64 KiB. Choose smaller files.",
            );
            return;
          }
          const [leaf, chain, privateKey] = await Promise.all([
            certificate?.text(),
            intermediates?.text(),
            key?.text(),
          ]);
          body = {
            ...body,
            certificatePem: chain ? (leaf ?? "") + "\n" + chain : leaf,
            keyPem: privateKey,
          };
        }
      } else if (operation === "confirm") {
        body = { confirmed: true };
      }
      if (operation === "validate") {
        const result = await requestTLSActivation<{
          validation: TransportValidation;
        }>("/prepare?validateOnly=true", {
          method: "POST",
          body: JSON.stringify(body),
        });
        setValidation(result.validation);
        setConnected(true);
        setCopyStatus("");
        return;
      }
      const path =
        operation === "prepare"
          ? "/prepare"
          : `/${encodeURIComponent(tx!.id)}/${operation}`;
      const next = await requestTLSActivation<View>(path, {
        method: "POST",
        body: JSON.stringify(body),
      });
      setCertificate(undefined);
      setIntermediates(undefined);
      setKey(undefined);
      setFileRevision((value) => value + 1);
      accept(next);
    } catch (error) {
      if (error instanceof APIError) {
        if (error.validation) {
          setValidation(error.validation);
          setCopyStatus("");
          setConnected(true);
          return;
        }
        if ([401, 403].includes(error.status)) setSessionExpired(true);
        else setError(errorText(error));
      } else {
        setConnected(false);
        setValidation(undefined);
        setError(
          "Core did not acknowledge the request. Reconnecting to check the existing transaction.",
        );
      }
    } finally {
      setBusy(undefined);
    }
  }

  const tx = cached?.transaction;
  const transportChange = Boolean(proposed || tx?.candidateTransport);
  const candidate = view?.candidateCertificate;
  const active = pending(tx);
  const deadline =
    tx?.deadline ?? cached?.estimatedDeadline ?? tx?.preparedUntil;
  const windowStarted = Boolean(tx?.deadline || cached?.estimatedDeadline);
  const remaining =
    deadline === undefined
      ? 0
      : Math.max(0, Math.ceil((deadline - now - (cached?.offset ?? 0)) / 1000));
  const elapsed = active && deadline !== undefined && remaining === 0;
  const managing = Boolean(busy || !connected || elapsed);
  const title =
    busy === "prepare"
      ? "Preparing"
      : tx?.state === "recovery_failed"
        ? "Recovery failed"
        : tx?.state === "confirmed"
          ? "Confirmed"
          : tx?.state === "rolled_back"
            ? "Rolled back"
            : elapsed
              ? "Recovering"
              : sessionExpired
                ? "Sign-in required"
                : busy === "activate"
                  ? "Applying certificate"
                  : !connected && !tx
                    ? "Reconnecting"
                    : !connected
                      ? "Connection interrupted"
                      : tx?.state === "applying"
                        ? "Reconnecting"
                        : tx?.state === "awaiting_confirmation"
                          ? "Awaiting confirmation"
                          : tx
                            ? "Ready to activate"
                            : "Prepare certificate change";
  const tone =
    tx?.state === "recovery_failed"
      ? "danger"
      : tx?.state === "confirmed" || tx?.state === "rolled_back"
        ? "success"
        : elapsed || !connected || tx?.state === "awaiting_confirmation"
          ? "warning"
          : "info";

  return (
    <ActivationContext.Provider
      value={{
        watch: setWatch,
        begin,
        show: () => {
          dismissed.current = undefined;
          setOpen(true);
        },
        view,
        terminalResult,
      }}
    >
      {children}
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!next) dismiss();
        }}
      >
        <DialogContent
          size="lg"
          className={
            transportChange ? "transport-activation-dialog" : undefined
          }
          density="compact"
          dismissLocked={Boolean(busy)}
          dismissDirty={false}
        >
          <DialogHeader>
            <DialogTitle>
              {transportChange
                ? "Transport activation"
                : "Server certificate activation"}
            </DialogTitle>
            <DialogDescription>
              Core verifies the active listener and manages the confirmation
              deadline and rollback.
            </DialogDescription>
          </DialogHeader>
          <DialogBody className="admin-stack">
            {(!compose ||
              !proposed ||
              tx ||
              sessionExpired ||
              (!connected && !busy)) && (
              <Alert tone={tone} title={title}>
                {elapsed
                  ? "The estimated deadline has passed. Waiting for Core to report the recovery result."
                  : sessionExpired
                    ? "Sign in again in a separate tab. Core continues to enforce the deadline."
                    : tx?.state === "recovery_failed"
                      ? "Use the local TLS recovery procedure to inspect certificate storage and Core logs."
                      : !connected
                        ? "Core cannot be reached. The displayed transaction information may be stale. Automatic rollback continues on Core."
                        : (tx?.reason ??
                          (tx?.state === "awaiting_confirmation"
                            ? "Core verified the listener. Confirm from the candidate endpoint."
                            : tx?.state === "applying"
                              ? "Waiting for Core to verify its listener."
                              : tx?.state === "confirmed"
                                ? "Core saved the confirmed configuration."
                                : tx
                                  ? "Core preserved the current certificate. Activate the candidate to start the confirmation window."
                                  : "Core can issue a new managed certificate or, when authorized, verify a deployment certificate."))}
              </Alert>
            )}
            {error && <DialogFeedback title="Transport operation failed" message={error} />}
            {tx && (
              <DetailsList
                items={[
                  [
                    "Previous transport",
                    tx.previousTransport
                      ? modeNames[tx.previousTransport.mode]
                      : undefined,
                  ],
                  [
                    "Candidate transport",
                    tx.candidateTransport
                      ? modeNames[tx.candidateTransport.mode]
                      : undefined,
                  ],
                  ["Candidate endpoint", tx.endpoint],
                  [
                    "Candidate names and IPs",
                    tx.candidateTransport &&
                    ["auto", "manual"].includes(tx.candidateTransport.mode)
                      ? tx.candidateTransport.hosts?.join(", ")
                      : undefined,
                  ],
                  [
                    "Candidate renewal",
                    tx.candidateTransport?.mode === "auto"
                      ? tx.candidateTransport.autoRenew
                        ? "Enabled"
                        : "Disabled"
                      : undefined,
                  ],
                  ["Candidate issuer", candidate?.issuer],
                  [
                    "Candidate expires",
                    candidate
                      ? certificateDate(candidate.expiresAt)
                      : undefined,
                  ],
                  [
                    "Previous SHA-256 fingerprint",
                    !tx.previousTransport ||
                    ["auto", "manual"].includes(tx.previousTransport.mode) ? (
                      <code className="break-all">
                        {tx.previousFingerprint}
                      </code>
                    ) : undefined,
                  ],
                  [
                    "Candidate SHA-256 fingerprint",
                    !tx.candidateTransport ||
                    ["auto", "manual"].includes(tx.candidateTransport.mode) ? (
                      <code className="break-all">
                        {tx.candidateFingerprint}
                      </code>
                    ) : undefined,
                  ],
                  [
                    "Listener verification",
                    tx.state === "rolled_back"
                      ? tx.restoredVerified
                        ? "Restored listener verified"
                        : "Restored listener verification pending or unavailable"
                      : tx.verifiedAt
                        ? "Candidate verified"
                        : "Pending",
                  ],
                  [
                    "Confirmation window",
                    active
                      ? windowStarted
                        ? `${connected && tx.deadline ? "" : "Estimated "}${remaining}s remaining`
                        : `Starts on activation (${view?.timeoutSeconds ?? 180}s)`
                      : undefined,
                  ],
                  [
                    "Automatic rollback",
                    active && windowStarted
                      ? elapsed
                        ? "Awaiting Core status"
                        : tx.deadline
                          ? "Scheduled on Core"
                          : "Waiting for Core to report its deadline"
                      : undefined,
                  ],
                ]}
              />
            )}
            {tx?.state === "prepared" &&
              tx.candidateTransport?.mode === "auto" && (
                <Button
                  onClick={async () => {
                    try {
                      downloadCertificate(
                        await getServerTLSAuthority(),
                        "alauda-ca.crt",
                      );
                    } catch (e) {
                      setError(errorText(e));
                    }
                  }}
                >
                  Download candidate public CA
                </Button>
              )}
            {compose &&
              proposed &&
              !tx &&
              (validation ? (
                <ValidationResults report={validation} edit={dismiss} />
              ) : (
                <p role="status">
                  {busy === "validate"
                    ? "Checking transport requirements…"
                    : "Validate this candidate to inspect Core’s requirements."}
                </p>
              ))}
            {compose &&
              view?.canUpload &&
              !tx &&
              (!proposed || proposed.mode === "manual") && (
                <div className="admin-stack" key={fileRevision}>
                  <FormField
                    label={
                      proposed
                        ? "Server certificate (PEM)"
                        : "Certificate chain (optional)"
                    }
                  >
                    <Input
                      type="file"
                      disabled={Boolean(busy)}
                      accept=".pem,.crt"
                      onChange={(event) => {
                        setValidation(undefined);
                        setCertificate(event.target.files?.[0]);
                      }}
                    />
                  </FormField>
                  {proposed && (
                    <FormField label="Intermediate certificate chain (optional)">
                      <Input
                        type="file"
                        disabled={Boolean(busy)}
                        accept=".pem,.crt"
                        onChange={(event) => {
                          setValidation(undefined);
                          setIntermediates(event.target.files?.[0]);
                        }}
                      />
                    </FormField>
                  )}
                  <FormField
                    label={
                      proposed
                        ? "Matching private key (PEM)"
                        : "Matching private key (optional)"
                    }
                  >
                    <Input
                      type="file"
                      disabled={Boolean(busy)}
                      accept=".pem,.key"
                      onChange={(event) => {
                        setValidation(undefined);
                        setKey(event.target.files?.[0]);
                      }}
                    />
                  </FormField>
                  <p className="admin-secondary">
                    {proposed
                      ? view.canReuseCustom
                        ? "Leave both files empty to reuse the previously confirmed custom certificate."
                        : "Provision client trust for the candidate before activation."
                      : "Leave both empty to renew with the existing managed CA."}
                  </p>
                </div>
              )}
            {compose &&
              proposed &&
              !tx &&
              validation &&
              copyStatus === "Copy manually" && (
                <FormField label="Select and copy diagnostics">
                  <Input
                    readOnly
                    autoFocus
                    value={JSON.stringify(validation)}
                    onFocus={(event) => event.currentTarget.select()}
                  />
                </FormField>
              )}
            {(sessionExpired ||
              (active && (tx?.deadline || cached?.estimatedDeadline))) && (
              <a
                className="admin-secondary underline"
                href={
                  (tx?.endpoint ?? window.location.origin) + "/settings/tls"
                }
                target="_blank"
                rel="noreferrer"
              >
                {sessionExpired
                  ? "Sign in in another tab"
                  : "Open candidate endpoint and sign in"}
              </a>
            )}
          </DialogBody>
          <DialogFooter>
            {compose && proposed && !tx && (
              <Button
                variant="secondary"
                disabled={!validation || Boolean(busy)}
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(
                      JSON.stringify(validation, null, 2),
                    );
                    setCopyStatus("Diagnostics copied");
                  } catch {
                    setCopyStatus("Copy manually");
                  }
                }}
              >
                <Copy size={14} />
                {copyStatus || "Copy diagnostics"}
              </Button>
            )}
            <Button disabled={Boolean(busy)} onClick={dismiss}>
              {active ? "Continue in background" : "Close"}
            </Button>
            {compose &&
              proposed &&
              !tx &&
              (!validation ||
                validation.requirements.some(
                  (r) => r.status === "Blocking",
                )) && (
                <Button
                  variant="primary"
                  disabled={Boolean(busy)}
                  loading={busy === "validate"}
                  onClick={() => void run("validate")}
                >
                  Validate again
                </Button>
              )}
            {compose &&
              !tx &&
              (!proposed ||
                (validation &&
                  !validation.requirements.some(
                    (r) => r.status === "Blocking",
                  ))) && (
                <Button
                  variant="primary"
                  loading={busy === "prepare"}
                  disabled={
                    !view?.canPrepare ||
                    managing ||
                    Boolean(
                      proposed?.mode === "manual" &&
                      !view.canReuseCustom &&
                      (!certificate || !key),
                    )
                  }
                  onClick={() => void run("prepare")}
                >
                  {proposed ? "Prepare activation" : "Prepare certificate"}
                </Button>
              )}
            {tx?.state === "prepared" && (
              <Button
                variant="primary"
                disabled={!view?.canActivate || managing}
                onClick={() => void run("activate")}
              >
                {transportChange
                  ? "Activate transport"
                  : "Activate certificate"}
              </Button>
            )}
            {active && (
              <Button
                disabled={!view?.canRollback || managing}
                onClick={() => void run("rollback")}
              >
                Revert changes
              </Button>
            )}
            {tx?.state === "awaiting_confirmation" && (
              <Button
                variant="primary"
                disabled={!view?.canConfirm || managing}
                onClick={() => void run("confirm")}
              >
                Confirm changes
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </ActivationContext.Provider>
  );
}
