import { useEffect, useState } from "react";
import {
  restRequest,
  type Environment,
  type HealthPreview,
  type HealthEvidence,
} from "../api";
import { send, useAdminData, errorText } from "./AdministrationUI";
import {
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
  Select,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "./ui";
export const agentsURL = "/api/v1/settings/agents";
export type Agent = {
  id: string;
  name: string;
  environmentId: string;
  administrativeStatus: string;
  enrollment: string;
  enrollmentExpires: number;
  registeredAt: number;
  lastHeartbeat: number;
  connectivity: string;
  readiness: string;
  hostname: string;
  architecture: string;
  version: string;
  policyRevision: string;
  executorId: string;
  localCheck: string;
  assignedCheck: string;
};
type Run = {
  id: string;
  configurationId: string;
  state: string;
  issued: number;
  finished: number;
  freshness: string;
  objective: string;
  evidence?: HealthEvidence & {
    durationMs: number;
    networkLatencyMs: number | null;
  };
};
const seconds = (n: number) => (n ? new Date(n * 1000).toLocaleString() : "—");
export async function testAgent(
  agent: Agent,
  target: { host: string; port: number; protocol: string },
  signal: AbortSignal,
  progress?: (state: "Pending" | "Running") => void,
): Promise<HealthPreview> {
  const job = await send<{ id: string }>(
    agentsURL + "/" + agent.id + "/test",
    "POST",
    {},
    signal,
  );
  for (let i = 0; i < 40; i++) {
    await new Promise((resolve) => setTimeout(resolve, 1500));
    signal.throwIfAborted();
    const runs = await restRequest<Run[]>(
      agentsURL + "/" + agent.id + "/history",
      { signal },
    );
    const run = runs.find((r) => r.id === job.id);
    if (run?.state === "Leased") progress?.("Running");
    const ev = run?.evidence;
    if (run && ev) {
      const evidence = {
        ...ev,
        verificationObjective: run.objective,
        authenticationRequired: false,
        verifiedCapabilities: ev.verifiedCapabilities ?? [],
      };
      const checkedAt = new Date(run.finished).toISOString();
      const diagnostic = {
        healthStatus: ev.operationalHealth,
        executionStatus: ev.checkOutcome,
        reasonCode: ev.diagnosticCode,
        message: "",
        networkReachability: ev.reachability,
        verificationLevel: ev.verificationLevel,
        durationMs: ev.durationMs,
        networkLatencyMs: ev.networkLatencyMs,
        target,
        executionSource: { type: "Agent", name: agent.name, agentId: agent.id },
        stages: [],
        executionId: run.id,
        configurationId: run.configurationId,
        checkedAt,
        evidence,
      };
      return {
        status: ev.checkOutcome,
        reasonCode: ev.diagnosticCode,
        message: "",
        executionSource: "Agent",
        verificationLevel: ev.verificationLevel,
        durationMs: ev.durationMs,
        checkedAt,
        diagnostics: diagnostic,
        evidence,
      };
    }
    if (run && ["Cancelled", "Expired"].includes(run.state)) break;
  }
  throw Error("Execution source unavailable.");
}
export function Agents({ environments }: { environments: Environment[] }) {
  const [revision, refresh] = useState(0),
    [selected, select] = useState(""),
    [search, find] = useState(""),
    [env, filter] = useState(""),
    [page, setPage] = useState(0),
    [action, setAction] = useState(""),
    [step, setStep] = useState(0),
    [name, setName] = useState(""),
    [environment, setEnvironment] = useState(""),
    [minutes, setMinutes] = useState(15),
    [bearer, setBearer] = useState(""),
    [invited, invite] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const list = useAdminData<{
      enabled: boolean;
      permissions: Record<string, boolean>;
      coreUrl: string;
      counts: {
        total: number;
        online: number;
        offline: number;
        restricted: number;
      };
      nextPageToken: string;
      agents: Agent[];
    }>(
      agentsURL +
        "?" +
        new URLSearchParams({
          pageSize: "25",
          pageToken: String(page),
          search,
          environment: env,
        }),
      revision,
    ),
    records = list.data?.agents ?? [];
  const current = useAdminData<Agent>(
    selected ? agentsURL + "/" + selected : "",
    revision,
  ).data;
  const pending = useAdminData<Agent>(
    invited ? agentsURL + "/" + invited : "",
    revision,
  ).data;
  const audit = useAdminData<
    { time: string; action: string; actor: string; outcome: string }[]
  >(
    selected && list.data?.permissions?.audit
      ? agentsURL + "/" + selected + "/audit"
      : "",
    revision,
  );
  const history = useAdminData<Run[]>(
    selected ? agentsURL + "/" + selected + "/history" : "",
    revision,
  );
  useEffect(() => {
    if (!invited || !bearer) return;
    let count = 0;
    const timer = setInterval(() => {
      refresh((r) => r + 1);
      if (++count >= 60) clearInterval(timer);
    }, 5000);
    return () => clearInterval(timer);
  }, [invited, bearer]);
  function close() {
    if (busy) return;
    setAction("");
    setBearer("");
    invite("");
    setStep(0);
    setName("");
    setError("");
  }
  async function work(fn: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await fn();
      refresh((r) => r + 1);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  const envName = (id: string) =>
    environments.find((e) => e.id === id)?.name ?? id;
  return (
    <section className="admin-workspace" aria-label="Agents">
      <header className="admin-actions">
        <Button
          disabled={!list.data?.enabled || !list.data.permissions?.enroll}
          onClick={() => setAction("add")}
        >
          Add agent
        </Button>
        <Button onClick={() => refresh((r) => r + 1)}>Refresh</Button>
      </header>
      {list.error && <p role="alert">{list.error}</p>}
      {list.data && !list.data.enabled && (
        <p>
          Distributed monitoring is disabled. Enable the deployment setting and
          connect through HTTPS.
        </p>
      )}
      <p>
        Total {list.data?.counts.total ?? "—"} · Online{" "}
        {list.data?.counts.online ?? "—"} · Offline{" "}
        {list.data?.counts.offline ?? "—"} · Restricted{" "}
        {list.data?.counts.restricted ?? "—"}
      </p>
      <div className="admin-actions">
        <Input
          aria-label="Search agents"
          placeholder="Search agents…"
          value={search}
          onChange={(e) => {
            setPage(0);
            find(e.target.value);
          }}
        />
        <Select
          aria-label="Filter environment"
          value={env}
          onChange={(e) => {
            setPage(0);
            filter(e.target.value);
          }}
        >
          <option value="">All environments</option>
          {environments.map((e) => (
            <option key={e.id} value={e.id}>
              {e.name}
            </option>
          ))}
        </Select>
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            {[
              "Name",
              "Environment",
              "Connectivity",
              "Readiness",
              "Platform",
              "Version",
              "Assigned checks",
              "Last seen",
            ].map((h) => (
              <TableHead key={h}>{h}</TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {records.map((a) => (
            <TableRow key={a.id}>
              <TableCell>
                <Button variant="ghost" onClick={() => select(a.id)}>
                  {a.name}
                </Button>
              </TableCell>
              <TableCell>{envName(a.environmentId)}</TableCell>
              <TableCell>{a.connectivity}</TableCell>
              <TableCell>{a.readiness}</TableCell>
              <TableCell>
                {a.architecture && "Linux " + a.architecture}
              </TableCell>
              <TableCell>{a.version || "—"}</TableCell>
              <TableCell>{a.assignedCheck ? 1 : 0}</TableCell>
              <TableCell>{seconds(a.lastHeartbeat)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <div className="admin-pagination">
        <Button
          disabled={!page}
          onClick={() => setPage(Math.max(0, page - 25))}
        >
          Previous
        </Button>
        <Button
          disabled={!list.data?.nextPageToken}
          onClick={() => setPage(Number(list.data?.nextPageToken))}
        >
          Next
        </Button>
      </div>
      {current && (
        <section>
          <h3>{current.name}</h3>
          <p>
            {current.administrativeStatus} · {current.enrollment} ·{" "}
            {current.connectivity} · {current.readiness}
          </p>
          <p>
            Agent ID <code>{current.id}</code> · Environment{" "}
            {envName(current.environmentId)} · Registered{" "}
            {seconds(current.registeredAt)}
          </p>
          <p>
            Local executor <code>{current.executorId || "—"}</code> · Policy{" "}
            <code>{current.policyRevision || "—"}</code>
          </p>
          <p>
            Assigned check <code>{current.assignedCheck || "None"}</code>
          </p>
          <p>
            Last heartbeat {seconds(current.lastHeartbeat)} ·{" "}
            {current.hostname || "Hostname unavailable"} · Linux{" "}
            {current.architecture || "—"} · Agent {current.version || "—"}
            {current.registeredAt > 0 && " / protocol 1"}
          </p>
          <div className="admin-actions">
            {current.administrativeStatus !== "Revoked" && (
              <>
                <Button
                  disabled={!list.data?.permissions?.manage}
                  onClick={() =>
                    setAction(
                      current.administrativeStatus === "Enabled"
                        ? "disable"
                        : "enable",
                    )
                  }
                >
                  {current.administrativeStatus === "Enabled"
                    ? "Disable"
                    : "Enable"}
                </Button>
                <Button
                  disabled={!list.data?.permissions?.revoke}
                  onClick={() => setAction("revoke")}
                >
                  Revoke identity or pending token
                </Button>
              </>
            )}
          </div>
          {audit.data && (
            <details>
              <summary>Administrative audit</summary>
              {audit.data.map((e) => (
                <p key={e.time + e.action}>
                  {new Date(e.time).toLocaleString()} · {e.actor} · {e.action} ·{" "}
                  {e.outcome}
                </p>
              ))}
            </details>
          )}
          <h4>Recent execution results</h4>
          {history.error && <p>{history.error}</p>}
          {history.data?.length === 0 && <p>No execution results.</p>}
          {history.data?.map((r) => (
            <p key={r.id}>
              {new Date(r.issued).toLocaleString()} · {r.state} · {r.freshness}{" "}
              {" · "} {r.evidence?.diagnosticCode ?? "Awaiting evidence"}
            </p>
          ))}
        </section>
      )}
      <Dialog
        open={!!action}
        onOpenChange={(open) => {
          if (!open) close();
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {action === "add"
                ? ["Configure agent", "Install agent", "Enroll agent"][step]
                : action + " agent?"}
            </DialogTitle>
            <DialogDescription>
              {action === "add"
                ? "Single-use enrollment token. Credentialless monitoring only. Local execution policy required."
                : current?.name}
            </DialogDescription>
          </DialogHeader>
          <DialogBody>
            {error && <p role="alert">{error}</p>}
            {action === "add" ? (
              step === 0 ? (
                <>
                  <FormField label="Agent name">
                    <Input
                      value={name}
                      maxLength={63}
                      onChange={(e) => setName(e.target.value)}
                    />
                  </FormField>
                  <FormField label="Environment">
                    <Select
                      value={environment}
                      onChange={(e) => setEnvironment(e.target.value)}
                    >
                      <option value="">Select environment</option>
                      {environments
                        .filter((e) => e.enabled)
                        .map((e) => (
                          <option key={e.id} value={e.id}>
                            {e.name}
                          </option>
                        ))}
                    </Select>
                  </FormField>
                  <FormField label="Expiration (minutes)">
                    <Input
                      type="number"
                      min={1}
                      max={15}
                      value={minutes}
                      onChange={(e) => setMinutes(Number(e.target.value))}
                    />
                  </FormField>
                </>
              ) : step === 1 ? (
                <>
                  <p>
                    Linux AMD64 and ARM64 with systemd. Check{" "}
                    <a
                      href="https://github.com/oamm/alauda/releases"
                      target="_blank"
                      rel="noreferrer"
                    >
                      official releases
                    </a>{" "}
                    for an attested agent-v0.1.0 installer. Release availability
                    is unverified.
                  </p>
                  <pre>
                    gh attestation verify install.sh --repo oamm/alauda
                    --signer-workflow
                    oamm/alauda/.github/workflows/agent-release.yml --source-ref
                    refs/tags/agent-v0.1.0 --deny-self-hosted-runners
                  </pre>
                  <code>sudo bash install.sh --version 0.1.0</code>
                  <Button
                    onClick={() =>
                      void navigator.clipboard
                        .writeText(
                          "gh attestation verify install.sh --repo oamm/alauda --signer-workflow oamm/alauda/.github/workflows/agent-release.yml --source-ref refs/tags/agent-v0.1.0 --deny-self-hosted-runners && sudo bash install.sh --version 0.1.0",
                        )
                        .catch(() =>
                          setError(
                            "Select and copy the installation commands.",
                          ),
                        )
                    }
                  >
                    Copy instructions
                  </Button>
                </>
              ) : (
                <>
                  <code>
                    sudo alauda-agent join --core {list.data?.coreUrl}
                  </code>
                  {bearer && (
                    <>
                      <FormField label="One-time enrollment token">
                        <Input readOnly value={bearer} />
                      </FormField>
                      <Button
                        onClick={() =>
                          void navigator.clipboard
                            .writeText(bearer)
                            .catch(() =>
                              setError("Copy the token from the field."),
                            )
                        }
                      >
                        Copy token
                      </Button>
                      <p>
                        {pending?.enrollment ?? "Pending"} · Expires{" "}
                        {seconds(pending?.enrollmentExpires ?? 0)}
                      </p>
                    </>
                  )}
                </>
              )
            ) : (
              <p>
                {action === "revoke"
                  ? "Revocation permanently invalidates this identity and its pending enrollment."
                  : "This changes whether the agent can receive work."}
              </p>
            )}
          </DialogBody>
          <DialogFooter>
            <Button disabled={busy} onClick={close}>
              Close
            </Button>
            {action === "add" ? (
              step < 2 ? (
                <Button
                  disabled={
                    !name || !environment || minutes < 1 || minutes > 15
                  }
                  onClick={() => setStep(step + 1)}
                >
                  Continue
                </Button>
              ) : bearer ? (
                <Button
                  onClick={() => {
                    select(invited);
                    close();
                  }}
                >
                  View agent
                </Button>
              ) : (
                <Button
                  disabled={busy}
                  onClick={() =>
                    void work(async () => {
                      const r = await send<{
                        id: string;
                        enrollmentToken: string;
                      }>(agentsURL + "/enrollments", "POST", {
                        name,
                        environmentId: environment,
                        minutes,
                      });
                      invite(r.id);
                      setBearer(r.enrollmentToken);
                    })
                  }
                >
                  Generate token
                </Button>
              )
            ) : (
              <Button
                disabled={busy}
                onClick={() =>
                  void work(async () => {
                    await send(
                      agentsURL + "/" + selected + "/" + action,
                      "POST",
                      {},
                    );
                    setAction("");
                  })
                }
              >
                Confirm
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}
