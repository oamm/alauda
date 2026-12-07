import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { APIError, requestTLSActivation } from "../api";
import {
  Alert, Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter,
  DialogHeader, DialogTitle, FormField, Input,
} from "./ui";
import { DetailsList, errorText } from "./AdministrationUI";

type State = "prepared" | "applying" | "awaiting_confirmation" | "confirmed" | "rolled_back" | "recovery_failed";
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
};
type View = {
  transaction: Transaction | null;
  serverTime: number;
  timeoutSeconds: number;
  canPrepare: boolean;
  canUpload: boolean;
  canActivate: boolean;
  canConfirm: boolean;
  canRollback: boolean;
  recoveryError?: string;
};
type Snapshot = { transaction: Transaction; offset: number; estimatedDeadline?: number };
const storageKey = "alauda.tls.activation";
const terminal = ["confirmed", "rolled_back", "recovery_failed"];
const pending = (tx?: Transaction | null) => Boolean(tx && !terminal.includes(tx.state));

function readSnapshot(): Snapshot | undefined {
  try {
    const saved = JSON.parse(sessionStorage.getItem(storageKey) ?? "null") as Snapshot | null;
    if (saved?.transaction && typeof saved.transaction.id === "string" && Number.isFinite(saved.offset)) return saved;
  } catch { /* Session storage may be unavailable. */ }
  return undefined;
}

function storeSnapshot(snapshot?: Snapshot) {
  try {
    if (snapshot) sessionStorage.setItem(storageKey, JSON.stringify(snapshot));
    else sessionStorage.removeItem(storageKey);
  } catch { /* Core still owns recovery when session storage is unavailable. */ }
}

const ActivationContext = createContext<{
  watch: (enabled: boolean) => void;
  begin: () => void;
  show: () => void;
  view?: View;
  terminalResult?: string;
} | undefined>(undefined);

export function ServerTLSActivationControl({ onCompleted }: { onCompleted: (result: string) => void }) {
  const activation = useContext(ActivationContext);
  const watch = activation?.watch;
  useEffect(() => {
    watch?.(true);
    return () => watch?.(false);
  }, [watch]);
  const result = activation?.terminalResult;
  useEffect(() => { if (result) onCompleted(result); }, [result, onCompleted]);
  if (!activation?.view) return null;
  return (
    <div className="admin-actions">
      {activation.view.recoveryError && <Alert tone="danger" title="TLS recovery needs attention">{activation.view.recoveryError}</Alert>}
      {activation.view.canPrepare && <Button onClick={activation.begin}>Prepare certificate change</Button>}
      {pending(activation.view.transaction) && <Button onClick={activation.show}>View certificate activation</Button>}
    </div>
  );
}

export function ServerTLSActivationProvider({ children }: { children: ReactNode }) {
  const [cached, setCached] = useState(readSnapshot);
  const [open, setOpen] = useState(Boolean(cached));
  const [compose, setCompose] = useState(false);
  const [watch, setWatch] = useState(false);
  const [view, setView] = useState<View>();
  const [connected, setConnected] = useState(false);
  const [sessionExpired, setSessionExpired] = useState(false);
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState("");
  const [certificate, setCertificate] = useState<File>();
  const [key, setKey] = useState<File>();
  const [now, setNow] = useState(Date.now);
  const [terminalResult, setTerminalResult] = useState<string>();
  const action = useRef(0);
  const dismissed = useRef<string | undefined>(undefined);
  const known = useRef(cached?.transaction.id);

  function accept(next: View) {
    setView(next);
    setConnected(true);
    setSessionExpired(false);
    setError((message) => message.startsWith("Core did not acknowledge") ? "" : message);
    const tx = next.transaction;
    if (!tx) {
      if (known.current) {
        setError("Core no longer reports this transaction. Check the certificate shown in Settings and inspect Core logs before retrying.");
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
        const next = await requestTLSActivation<View>("", { signal: controller.signal });
        if (controller.signal.aborted || epoch !== action.current) return;
        accept(next);
        failures = 0;
      } catch (error) {
        if (controller.signal.aborted || epoch !== action.current) return;
        setConnected(false);
        if (error instanceof APIError && [401, 403].includes(error.status)) setSessionExpired(true);
        failures++;
      }
      if (!controller.signal.aborted && epoch === action.current) {
        timer = setTimeout(poll, failures ? Math.min(8000, 750 * 2 ** failures) : open ? 1200 : 5000);
      }
    }
    void poll();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [shouldPoll, open]);

  useEffect(() => {
    if (!open) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [open]);

  function begin() {
    dismissed.current = undefined;
    known.current = undefined;
    setError("");
    setCached(undefined);
    storeSnapshot();
    setCompose(true);
    setOpen(true);
  }

  function dismiss() {
    if (busy) return;
    dismissed.current = cached?.transaction.id;
    setOpen(false);
    setCompose(false);
    setCertificate(undefined);
    setKey(undefined);
    setError("");
    if (!pending(cached?.transaction)) {
      known.current = undefined;
      setCached(undefined);
      storeSnapshot();
    }
  }

  async function run(operation: "prepare" | "activate" | "confirm" | "rollback") {
    if (busy) return;
    const tx = cached?.transaction;
    if (operation !== "prepare" && !tx) return;
    action.current++;
    setBusy(operation);
    setError("");
    if (operation === "activate" && cached) {
      const clock = Date.now();
      const estimate = { ...cached, estimatedDeadline: clock + cached.offset + (view?.timeoutSeconds ?? 180) * 1000 };
      setCached(estimate);
      storeSnapshot(estimate);
      setNow(clock);
    }
    try {
      let body = {};
      if (operation === "prepare" && (certificate || key)) {
        if (!certificate || !key || certificate.size + key.size > 64 * 1024) {
          setError("Choose both PEM files. Their combined size must be 64 KiB or less.");
          return;
        }
        body = { certificatePem: await certificate.text(), keyPem: await key.text() };
      } else if (operation === "confirm") {
        body = { confirmed: true };
      }
      const path = operation === "prepare" ? "/prepare" : `/${encodeURIComponent(tx!.id)}/${operation}`;
      setCertificate(undefined);
      setKey(undefined);
      const next = await requestTLSActivation<View>(path, { method: "POST", body: JSON.stringify(body) });
      accept(next);
    } catch (error) {
      setConnected(false);
      if (error instanceof APIError) {
        if ([401, 403].includes(error.status)) setSessionExpired(true);
        else setError(errorText(error));
      } else {
        setError("Core did not acknowledge the request. Reconnecting to check the existing transaction.");
      }
    } finally {
      setBusy(undefined);
    }
  }

  const tx = cached?.transaction;
  const active = pending(tx);
  const deadline = tx?.deadline ?? cached?.estimatedDeadline ?? tx?.preparedUntil;
  const windowStarted = Boolean(tx?.deadline || cached?.estimatedDeadline);
  const remaining = deadline === undefined ? 0 : Math.max(0, Math.ceil((deadline - now - (cached?.offset ?? 0)) / 1000));
  const elapsed = active && deadline !== undefined && remaining === 0;
  const managing = Boolean(busy || !connected || elapsed);
  const title = busy === "prepare" ? "Preparing" : tx?.state === "recovery_failed" ? "Recovery failed" :
    tx?.state === "confirmed" ? "Confirmed" : tx?.state === "rolled_back" ? "Rolled back" :
    elapsed ? "Recovering" : sessionExpired ? "Sign-in required" :
    busy === "activate" ? "Applying certificate" : !connected && !tx ? "Reconnecting" :
    !connected ? "Connection interrupted" : tx?.state === "applying" ? "Reconnecting" :
    tx?.state === "awaiting_confirmation" ? "Awaiting confirmation" : tx ? "Ready to activate" : "Prepare certificate change";
  const tone = tx?.state === "recovery_failed" ? "danger" : tx?.state === "confirmed" || tx?.state === "rolled_back" ? "success" :
    elapsed || !connected || tx?.state === "awaiting_confirmation" ? "warning" : "info";

  return <ActivationContext.Provider value={{ watch: setWatch, begin, show: () => { dismissed.current = undefined; setOpen(true); }, view, terminalResult }}>
    {children}
    <Dialog open={open} onOpenChange={(next) => { if (!next) dismiss(); }}>
      <DialogContent size="lg" density="compact" dismissLocked={Boolean(busy)} dismissDirty={false}>
        <DialogHeader>
          <DialogTitle>Server certificate activation</DialogTitle>
          <DialogDescription>Core verifies and manages the temporary certificate and its automatic rollback.</DialogDescription>
        </DialogHeader>
        <DialogBody className="admin-stack">
          <Alert tone={tone} title={title}>
            {elapsed ? "The estimated deadline has passed. Waiting for Core to report the recovery result." :
              sessionExpired ? "Sign in again in a separate tab. Core continues to enforce the deadline." :
              tx?.state === "recovery_failed" ? "Use the local TLS recovery procedure to inspect certificate storage and Core logs." :
              !connected ? "Core cannot be reached. The displayed transaction information may be stale. Automatic rollback continues on Core." :
              tx?.reason ?? (tx?.state === "awaiting_confirmation" ? "Core verified a fresh TLS handshake. Confirm from a connection using the candidate." :
                tx?.state === "applying" ? "Waiting for Core to verify the certificate on its listener." :
                tx?.state === "confirmed" ? "The candidate is now the confirmed server certificate." :
                tx ? "Core preserved the current certificate. Activate the candidate to start the confirmation window." :
                "Core can issue a new managed certificate or, when authorized, verify a deployment certificate.")}
          </Alert>
          {error && <Alert tone="warning" title={error} />}
          {tx && <DetailsList items={[
            ["Previous SHA-256 fingerprint", <code className="break-all">{tx.previousFingerprint}</code>],
            ["Candidate SHA-256 fingerprint", <code className="break-all">{tx.candidateFingerprint}</code>],
            ["Core handshake", tx.state === "rolled_back" ? tx.restoredVerified ? "Restored certificate verified" : "Restored certificate verification pending or unavailable" : tx.verifiedAt ? "Candidate verified" : "Pending"],
            ["Confirmation window", active ? windowStarted ? `${connected && tx.deadline ? "" : "Estimated "}${remaining}s remaining` : `Starts on activation (${view?.timeoutSeconds ?? 180}s)` : undefined],
            ["Automatic rollback", active && windowStarted ? elapsed ? "Awaiting Core status" : tx.deadline ? "Scheduled on Core" : "Waiting for Core to report its deadline" : undefined],
          ]} />}
          {compose && view?.canUpload && !tx && <>
            <FormField label="Certificate chain (optional)"><Input type="file" accept=".pem,.crt" onChange={(event) => setCertificate(event.target.files?.[0])} /></FormField>
            <FormField label="Matching private key (optional)"><Input type="file" accept=".pem,.key" onChange={(event) => setKey(event.target.files?.[0])} /></FormField>
            <p className="admin-secondary">Leave both empty to renew with the existing managed CA.</p>
          </>}
          {(sessionExpired || (active && tx?.deadline)) && window.location.protocol === "https:" &&
            <a className="admin-secondary underline" href={window.location.origin} target="_blank" rel="noreferrer">
              {sessionExpired ? "Sign in in another tab" : "Open the HTTPS endpoint in another tab"}
            </a>}
        </DialogBody>
        <DialogFooter>
          <Button disabled={Boolean(busy)} onClick={dismiss}>{active ? "Continue in background" : "Close"}</Button>
          {compose && !tx && <Button variant="primary" loading={busy === "prepare"} disabled={!view?.canPrepare || managing} onClick={() => void run("prepare")}>Prepare certificate</Button>}
          {tx?.state === "prepared" && <Button variant="primary" disabled={!view?.canActivate || managing} onClick={() => void run("activate")}>Activate certificate</Button>}
          {active && <Button disabled={!view?.canRollback || managing} onClick={() => void run("rollback")}>Revert changes</Button>}
          {tx?.state === "awaiting_confirmation" && <Button variant="primary" disabled={!view?.canConfirm || managing} onClick={() => void run("confirm")}>Confirm changes</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </ActivationContext.Provider>;
}
