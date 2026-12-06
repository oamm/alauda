import { useEffect, useRef, useState } from "react";
import { FilterX, Plus, RefreshCw, Server, Terminal } from "lucide-react";
import {
  restRequest,
  type Environment,
  type HealthPreview,
  type HealthEvidence,
} from "../api";
import { send, useAdminData, errorText } from "./AdministrationUI";
import {
  ActionMenu,
  Alert,
  Button,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  Input,
  LoadingState,
  ResourceList,
  ResourceRow,
  SearchInput,
  Select,
  StatusIndicator,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Textarea,
  resolveStatus,
  semanticIcons,
  type StatusDefinition,
} from "./ui";
import {
  AgentConnectivity,
  AgentCertificateStatus,
  AgentDetails,
  AgentLastSeen,
  agentActions,
  type AgentAudit,
  type AgentLifecycleAction,
} from "./AgentDetails";
import {
  agentsURL,
  matchesAgent,
  useAgentInventory,
  type AgentFilter,
} from "./agent-inventory";
import type { AgentCertificate } from "./AgentIdentitySettings";
import "./agents.css";

export { agentsURL };
export type AgentIdentityMode = "Legacy" | "Managed" | "External";
const identityModes: Record<AgentIdentityMode, string> = {
  Managed: "Alauda Managed",
  External: "Externally Managed",
  Legacy: "Legacy credential",
};

function looksLikePublicCertificate(value: string) {
  return (
    value.trimStart().startsWith("-----BEGIN CERTIFICATE-----") &&
    !value.includes("PRIVATE KEY")
  );
}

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
  identityMode?: AgentIdentityMode;
  certificateStatus?: string;
  certificate?: AgentCertificate;
  renewedAt?: number;
  renewalOutcome?: string;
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
const cards: Array<{ filter: AgentFilter; definition: StatusDefinition }> = [
  {
    filter: "all",
    definition: { role: "neutral", label: "Total agents", icon: Server },
  },
  { filter: "online", definition: resolveStatus("connectivity", "Online") },
  { filter: "offline", definition: resolveStatus("connectivity", "Offline") },
  {
    filter: "restricted",
    definition: resolveStatus("readiness", "Restricted"),
  },
  {
    filter: "disabled",
    definition: resolveStatus("configuration", "Disabled"),
  },
  { filter: "pending", definition: resolveStatus("enrollment", "Pending") },
];
const pageSize = 25;

function AgentPlatform({ agent }: { agent: Agent }) {
  return agent.architecture || agent.version ? (
    <span className="agent-platform">
      <Terminal size={15} aria-hidden="true" />
      <span>
        <span>
          {agent.architecture
            ? "Linux " + agent.architecture
            : "Platform not reported"}
        </span>
        {agent.version && (
          <small className="agent-muted">{agent.version}</small>
        )}
      </span>
    </span>
  ) : (
    <span className="agent-muted">Not reported</span>
  );
}

export function Agents({
  environments,
  environmentScope = "",
  refreshRevision = 0,
}: {
  environments: Environment[];
  environmentScope?: string;
  refreshRevision?: number;
}) {
  const [revision, refresh] = useState(0);
  const [selected, select] = useState("");
  const [search, find] = useState("");
  const [querySearch, setQuerySearch] = useState("");
  const [status, setStatus] = useState<AgentFilter>("all");
  const [page, setPage] = useState(1);
  const [action, setAction] = useState<"" | "add" | AgentLifecycleAction>("");
  const [target, setTarget] = useState<Agent>();
  const [step, setStep] = useState(0);
  const [name, setName] = useState("");
  const [environment, setEnvironment] = useState("");
  const [minutes, setMinutes] = useState(15);
  const [mode, setMode] = useState<AgentIdentityMode>("Legacy");
  const [publicCertificate, setPublicCertificate] = useState("");
  const [expires, setExpires] = useState(0);
  const [bearer, setBearer] = useState("");
  const [invited, invite] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const operation = useRef(false);
  const scopeRevision = refreshRevision + "/" + revision;
  const list = useAgentInventory(environmentScope, querySearch, scopeRevision);
  const records = list.data?.agents ?? [];
  const matching = records.filter((agent) => matchesAgent(agent, status));
  const pageCount = Math.max(1, Math.ceil(matching.length / pageSize));
  const activePage = Math.min(page, pageCount);
  const rows = matching.slice(
    (activePage - 1) * pageSize,
    activePage * pageSize,
  );
  const permissions = list.error ? {} : (list.data?.permissions ?? {});
  const mayEnroll = Boolean(list.data?.enabled && permissions.enroll);
  const modes = list.data?.certificateModes ?? ["Legacy"];
  const maximumMinutes =
    mode === "Managed" ? (list.data?.enrollmentMinutes ?? 15) : 15;
  const mayInspect = Boolean(selected && !list.forbidden);
  const detail = useAdminData<Agent>(
    mayInspect ? agentsURL + "/" + selected : "",
    revision + refreshRevision,
    true,
  );
  const pending = useAdminData<Agent>(
    invited ? agentsURL + "/" + invited : "",
    revision,
    true,
  ).data;
  const audit = useAdminData<AgentAudit[]>(
    mayInspect && permissions.audit
      ? agentsURL + "/" + selected + "/audit"
      : "",
    revision + refreshRevision,
    true,
  );
  const history = useAdminData<Run[]>(
    mayInspect ? agentsURL + "/" + selected + "/history" : "",
    revision + refreshRevision,
    true,
  );
  const selectedName =
    records.find((agent) => agent.id === selected)?.name ??
    (target?.id === selected ? target.name : "");
  const envName = (id: string) =>
    environments.find((e) => e.id === id)?.name ?? id;
  const searching = search.trim() !== querySearch;
  const filtered = Boolean(search || status !== "all");

  useEffect(() => {
    const next = search.trim();
    if (next === querySearch) return;
    const timer = window.setTimeout(() => {
      setQuerySearch(next);
      setPage(1);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [search, querySearch]);
  useEffect(() => {
    setPage(1);
    select("");
  }, [environmentScope]);
  useEffect(() => {
    if (list.forbidden) {
      select("");
      setAction("");
      setTarget(undefined);
      setBearer("");
      setExpires(0);
      setPublicCertificate("");
      invite("");
      setStep(0);
      setName("");
      setError("");
    }
  }, [list.forbidden]);
  useEffect(() => {
    if (!invited || pending?.lastHeartbeat) return;
    let count = 0;
    const timer = window.setInterval(() => {
      if (!document.hidden) refresh((current) => current + 1);
      if (++count >= 60) window.clearInterval(timer);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [invited, pending?.lastHeartbeat]);
  useEffect(() => {
    if (!bearer || !expires) return;
    const timer = window.setTimeout(
      () => setBearer(""),
      Math.max(0, expires * 1000 - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [bearer, expires]);
  useEffect(() => {
    if (pending?.enrollment === "Consumed" || pending?.enrollment === "Revoked")
      setBearer("");
  }, [pending?.enrollment]);

  function choose(next: AgentFilter) {
    setStatus(next);
    setPage(1);
  }
  function clearFilters() {
    choose("all");
    find("");
    setQuerySearch("");
  }
  function close() {
    if (operation.current) return;
    setAction("");
    setTarget(undefined);
    setBearer("");
    setExpires(0);
    setPublicCertificate("");
    invite("");
    setStep(0);
    setName("");
    setError("");
  }
  async function work(fn: () => Promise<void>) {
    if (operation.current) return;
    operation.current = true;
    setBusy(true);
    setError("");
    try {
      await fn();
      refresh((r) => r + 1);
    } catch (e) {
      setError(errorText(e));
    } finally {
      operation.current = false;
      setBusy(false);
    }
  }
  function addAgent() {
    if (!mayEnroll) return;
    setEnvironment(
      environments.some((e) => e.enabled && e.id === environmentScope)
        ? environmentScope
        : "",
    );
    setError("");
    const preferred = modes.includes("Managed")
      ? "Managed"
      : modes.includes("External")
        ? "External"
        : "Legacy";
    setMode(preferred);
    setMinutes(
      preferred === "Managed" ? (list.data?.enrollmentMinutes ?? 15) : 15,
    );
    setAction("add");
  }

  function configureMode(next: AgentIdentityMode) {
    setMode(next);
    setPublicCertificate("");
    setMinutes(next === "Managed" ? (list.data?.enrollmentMinutes ?? 15) : 15);
  }

  function confirmAction(next: AgentLifecycleAction, agent: Agent) {
    setTarget(agent);
    setPublicCertificate("");
    setError("");
    setAction(next);
  }
  const permittedAction =
    target &&
    action !== "" &&
    action !== "add" &&
    agentActions(target, permissions, Boolean(list.data?.enabled)).some(
      (candidate) => candidate.action === action && !candidate.disabled,
    );

  const validAgentForm =
    !!name.trim() &&
    !!environment &&
    modes.includes(mode) &&
    (mode === "External"
      ? looksLikePublicCertificate(publicCertificate)
      : Number.isInteger(minutes) && minutes >= 1 && minutes <= maximumMinutes);
  const coreOrigin =
    "'" + (list.data?.coreUrl ?? "").replace(/'/g, "'\"'\"'") + "'";
  const enrollmentCommand =
    mode === "Managed"
      ? "sudo alauda-agent enroll --core " + coreOrigin
      : mode === "External"
        ? "sudo alauda-agent enroll-external --core " +
          coreOrigin +
          " --certificate /path/to/chain.pem --key /path/to/client-key.pem"
        : "sudo alauda-agent join --core " + coreOrigin;

  function menu(agent: Agent) {
    return (
      <ActionMenu
        label={"Actions for " + agent.name}
        items={[
          { label: "View details", onSelect: () => select(agent.id) },
          ...agentActions(agent, permissions, Boolean(list.data?.enabled)).map(
            (item) => ({
              label: item.label,
              disabled: item.disabled,
              destructive: item.destructive,
              onSelect: () => confirmAction(item.action, agent),
            }),
          ),
        ]}
      />
    );
  }
  function agentName(agent: Agent) {
    return (
      <Button
        className="agent-name"
        variant="link"
        onClick={() => select(agent.id)}
      >
        {agent.name}
      </Button>
    );
  }
  function readiness(agent: Agent) {
    return (
      <StatusIndicator
        domain="readiness"
        status={agent.readiness}
        variant="badge"
      />
    );
  }
  return (
    <section className="agent-console" aria-label="Agents">
      <div className="agent-toolbar">
        <FormField label="Search">
          <SearchInput
            aria-label="Search agents"
            placeholder="Search agents"
            maxLength={128}
            value={search}
            onChange={(event) => find(event.target.value)}
          />
        </FormField>
        <FormField label="Status">
          <Select
            aria-label="Filter agent status"
            value={status}
            onChange={(event) => choose(event.target.value as AgentFilter)}
          >
            {cards.map(({ filter, definition }) => (
              <option key={filter} value={filter}>
                {filter === "all" ? "All statuses" : definition.label}
              </option>
            ))}
          </Select>
        </FormField>
        {filtered && (
          <Button variant="ghost" onClick={clearFilters}>
            Clear filters
          </Button>
        )}
        <div className="agent-toolbar-actions">
          <Button
            variant="secondary"
            loading={list.loading && !!list.data}
            disabled={list.loading}
            onClick={() => refresh((r) => r + 1)}
          >
            <RefreshCw size={16} aria-hidden="true" />
            Refresh
          </Button>
          <Button variant="primary" disabled={!mayEnroll} onClick={addAgent}>
            <Plus size={16} aria-hidden="true" />
            Add agent
          </Button>
        </div>
      </div>

      {list.forbidden ? (
        <Alert tone="warning" title="Permission required">
          An administrative identity with permission to view agents is required.
        </Alert>
      ) : list.error ? (
        <Alert
          tone="danger"
          title={
            list.data ? "Agents could not be refreshed" : "Agents unavailable"
          }
        >
          {list.data ? "Showing the last available inventory. " : ""}
          {list.error}
        </Alert>
      ) : list.data && !list.data.enabled ? (
        <Alert tone="warning" title="Distributed monitoring unavailable">
          <p>
            Enrollment is disabled on this connection. Core requires{" "}
            <code>agents.enabled</code>, an HTTPS <code>agents.coreUrl</code>,
            and authentication.
          </p>
          <p>
            Configure Core with a trusted certificate and key using{" "}
            <code>server.tlsCert</code> and <code>server.tlsKey</code>. A
            reverse proxy must also connect to Core over HTTPS.
          </p>
        </Alert>
      ) : list.data && !permissions.enroll ? (
        <Alert tone="info" title="Enrollment permission required">
          Your account can view agents. Generating an enrollment token requires
          the agent enrollment permission.
        </Alert>
      ) : null}

      {list.data && (
        <div
          className="agent-summary"
          role="group"
          aria-label="Agent summary filters"
        >
          {cards.map(({ filter, definition }) => {
            const Icon = definition.icon ?? semanticIcons[definition.role];
            const count = records.filter((agent) =>
              matchesAgent(agent, filter),
            ).length;
            return (
              <button
                type="button"
                key={filter}
                className="agent-metric"
                data-semantic-role={definition.role}
                aria-pressed={status === filter}
                aria-label={
                  definition.label +
                  ", " +
                  (list.complete ? count : "calculating")
                }
                disabled={!list.complete}
                onClick={() => choose(filter)}
              >
                <span className="agent-metric-icon">
                  <Icon size={17} aria-hidden="true" />
                </span>
                <span className="agent-metric-copy">
                  <span className="agent-metric-label">{definition.label}</span>
                  <strong>{list.complete ? count : "\u2014"}</strong>
                </span>
              </button>
            );
          })}
        </div>
      )}
      {!list.data && list.loading && <LoadingState label="Loading agents" />}
      {list.data && !list.complete && !list.error && (
        <p className="agent-muted" role="status">
          Loading the remaining agents for this scope.
        </p>
      )}
      {list.data &&
        !list.error &&
        !list.loading &&
        !searching &&
        !rows.length &&
        (filtered ? (
          <EmptyState
            title="No matching agents"
            description="Try a different search or status filter."
            icon={FilterX}
            action={<Button onClick={clearFilters}>Clear filters</Button>}
          />
        ) : (
          <EmptyState
            title="No registered agents"
            description={
              mayEnroll
                ? "Add an agent to run credentialless health checks from another location."
                : "Agents will appear here after an authorized administrator enrolls them."
            }
            icon={Server}
            action={
              mayEnroll ? (
                <Button onClick={addAgent}>Add first agent</Button>
              ) : undefined
            }
          />
        ))}
      {rows.length > 0 && (
        <>
          <div className="agent-table-wrapper">
            <Table aria-label="Agents" className="agent-table">
              <TableHeader>
                <TableRow>
                  {[
                    "Agent",
                    "Connectivity",
                    "Readiness",
                    "Certificate",
                    "Platform and version",
                    "Assigned checks",
                    "Last seen",
                    "Actions",
                  ].map((label) => (
                    <TableHead
                      key={label}
                      numeric={label === "Assigned checks"}
                    >
                      {label}
                    </TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((agent) => (
                  <TableRow
                    key={agent.id}
                    data-selected={agent.id === selected || undefined}
                  >
                    <TableCell>
                      <span className="agent-cell">
                        {agentName(agent)}
                        <small className="agent-muted">
                          {envName(agent.environmentId)}
                        </small>
                        {(!agent.identityMode ||
                          agent.identityMode === "Legacy") &&
                          agent.administrativeStatus === "Revoked" && (
                            <StatusIndicator
                              domain="security"
                              status="Revoked"
                            />
                          )}
                        {(!agent.identityMode ||
                          agent.identityMode === "Legacy") &&
                          agent.enrollment === "Pending" && (
                            <StatusIndicator
                              domain="enrollment"
                              status="Pending"
                            />
                          )}
                      </span>
                    </TableCell>
                    <TableCell>
                      <AgentConnectivity agent={agent} />
                    </TableCell>
                    <TableCell>{readiness(agent)}</TableCell>
                    <TableCell>
                      <AgentCertificateStatus agent={agent} />
                    </TableCell>
                    <TableCell>
                      <AgentPlatform agent={agent} />
                    </TableCell>
                    <TableCell numeric>{agent.assignedCheck ? 1 : 0}</TableCell>
                    <TableCell>
                      <AgentLastSeen timestamp={agent.lastHeartbeat} />
                    </TableCell>
                    <TableCell>{menu(agent)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          <div className="agent-mobile-list">
            <ResourceList label="Agents">
              {rows.map((agent) => (
                <ResourceRow
                  key={agent.id}
                  title={agentName(agent)}
                  action={menu(agent)}
                  description={
                    <div className="agent-cell">
                      <span>{envName(agent.environmentId)}</span>
                      <div className="agent-mobile-states">
                        <AgentConnectivity agent={agent} />
                        {readiness(agent)}
                        <AgentCertificateStatus agent={agent} />
                        {(!agent.identityMode ||
                          agent.identityMode === "Legacy") &&
                          agent.enrollment === "Pending" && (
                            <StatusIndicator
                              domain="enrollment"
                              status="Pending"
                            />
                          )}
                        {(!agent.identityMode ||
                          agent.identityMode === "Legacy") &&
                          agent.administrativeStatus === "Revoked" && (
                            <StatusIndicator
                              domain="security"
                              status="Revoked"
                            />
                          )}
                      </div>
                      <AgentPlatform agent={agent} />
                      <div className="agent-mobile-meta">
                        <span>
                          {agent.assignedCheck
                            ? "1 assigned check"
                            : "No assigned checks"}
                        </span>
                        <span>
                          Last seen{" "}
                          <AgentLastSeen timestamp={agent.lastHeartbeat} />
                        </span>
                      </div>
                    </div>
                  }
                />
              ))}
            </ResourceList>
          </div>
          {pageCount > 1 && (
            <nav aria-label="Agent pagination" className="agent-pagination">
              <p aria-live="polite">
                Showing {(activePage - 1) * pageSize + 1} to{" "}
                {Math.min(activePage * pageSize, matching.length)}
                {list.complete ? " of " + matching.length : ""} agents
              </p>
              <div>
                <Button
                  size="sm"
                  disabled={activePage === 1}
                  onClick={() => setPage(activePage - 1)}
                >
                  Previous
                </Button>
                <Button
                  size="sm"
                  disabled={activePage === pageCount}
                  onClick={() => setPage(activePage + 1)}
                >
                  Next
                </Button>
              </div>
            </nav>
          )}
        </>
      )}
      {mayInspect && (
        <AgentDetails
          agent={detail.data}
          name={selectedName}
          error={detail.error}
          close={() => select("")}
          environment={envName}
          audit={audit}
          history={history}
          permissions={permissions}
          available={Boolean(list.data?.enabled)}
          onAction={confirmAction}
        />
      )}
      <Dialog
        open={!!action}
        onOpenChange={(open) => {
          if (!open) close();
        }}
      >
        <DialogContent
          className="agent-dialog"
          dismissLocked={busy}
          dismissDirty={false}
        >
          <DialogHeader>
            <DialogTitle>
              {action === "add"
                ? ["Configure agent", "Install agent", "Enroll agent"][step]
                : action === "replace-token"
                  ? "Generate replacement enrollment token?"
                  : action === "revoke-token"
                    ? "Revoke enrollment token?"
                    : action === "replace-certificate"
                      ? "Replace external certificate?"
                      : action + " agent?"}
            </DialogTitle>
            <DialogDescription>
              {action === "add"
                ? mode === "External"
                  ? "Use an externally issued client certificate for credentialless monitoring."
                  : "Single-use enrollment token. Credentialless monitoring only. Local execution policy required."
                : target?.name}
            </DialogDescription>
          </DialogHeader>
          <DialogBody className="agent-dialog-body">
            {error && (
              <Alert tone="danger" title="Agent operation failed">
                {error}
              </Alert>
            )}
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
                  <FormField label="Certificate management">
                    <Select
                      value={mode}
                      onChange={(e) =>
                        configureMode(e.target.value as AgentIdentityMode)
                      }
                    >
                      {modes.map((item) => (
                        <option key={item} value={item}>
                          {identityModes[item]}
                        </option>
                      ))}
                    </Select>
                  </FormField>
                  {mode === "External" ? (
                    <FormField
                      label="Public client certificate chain"
                      hint="Paste the PEM leaf first, followed by any intermediates. Keep the private key on the agent."
                    >
                      <Textarea
                        rows={4}
                        value={publicCertificate}
                        maxLength={20000}
                        onChange={(e) => setPublicCertificate(e.target.value)}
                      />
                    </FormField>
                  ) : (
                    <FormField label="Expiration (minutes)">
                      <Input
                        type="number"
                        min={1}
                        max={maximumMinutes}
                        value={minutes}
                        onChange={(e) => setMinutes(Number(e.target.value))}
                      />
                    </FormField>
                  )}
                </>
              ) : step === 1 ? (
                <>
                  {mode !== "Legacy" && (
                    <p>
                      Install an approved Linux AMD64 or ARM64 build that
                      supports certificate enrollment. If Core uses a private
                      server CA, provision its trusted certificate before
                      enrollment and pass <code>--server-ca PATH</code>.
                    </p>
                  )}
                  {mode === "Legacy" && (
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
                        for an attested agent-v0.2.0 installer. Release
                        availability is unverified.
                      </p>
                      <pre>
                        gh attestation verify install.sh --repo oamm/alauda
                        --signer-workflow
                        oamm/alauda/.github/workflows/agent-release.yml
                        --source-ref refs/tags/agent-v0.2.0
                        --deny-self-hosted-runners
                      </pre>
                      <code>sudo bash install.sh --version 0.2.0</code>
                      <Button
                        onClick={() =>
                          void navigator.clipboard
                            .writeText(
                              "gh attestation verify install.sh --repo oamm/alauda --signer-workflow oamm/alauda/.github/workflows/agent-release.yml --source-ref refs/tags/agent-v0.2.0 --deny-self-hosted-runners && sudo bash install.sh --version 0.2.0",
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
                  )}
                </>
              ) : (
                <>
                  <code className="agent-certificate-fingerprint">
                    {enrollmentCommand}
                  </code>
                  {mode === "Managed" && (
                    <p>
                      Enter the token at the hidden prompt, or use{" "}
                      <code>--token-stdin</code> with a protected input.
                    </p>
                  )}
                  {bearer && (
                    <>
                      <FormField label="One-time enrollment token">
                        <Input readOnly autoComplete="off" value={bearer} />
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
                        Keep the token private. Expires{" "}
                        {seconds(expires || pending?.enrollmentExpires || 0)}.
                      </p>
                    </>
                  )}
                  {invited && (
                    <p role="status">
                      {pending?.lastHeartbeat
                        ? "Authenticated heartbeat received."
                        : pending?.enrollment === "Revoked"
                          ? "Enrollment revoked."
                          : !bearer &&
                              expires > 0 &&
                              expires * 1000 <= Date.now() &&
                              pending?.enrollment !== "Consumed"
                            ? "Enrollment token expired."
                            : "Waiting for an authenticated agent heartbeat."}
                    </p>
                  )}
                </>
              )
            ) : action === "replace-certificate" ? (
              <FormField
                label="Replacement public certificate chain"
                hint="Use an externally issued certificate with a matching local key. Replacing it invalidates the previous certificate and session."
              >
                <Textarea
                  rows={4}
                  maxLength={20000}
                  value={publicCertificate}
                  onChange={(event) => setPublicCertificate(event.target.value)}
                />
              </FormField>
            ) : (
              <p>
                {action === "revoke"
                  ? "Revocation invalidates this certificate, sessions, and pending enrollment."
                  : action === "replace-token"
                    ? "Issue a new single-use token for this agent. Any unused token will be invalidated."
                    : action === "revoke-token"
                      ? "Invalidate the pending enrollment token."
                      : "This changes whether the agent can receive work."}
              </p>
            )}
          </DialogBody>
          <DialogFooter>
            <Button variant="secondary" disabled={busy} onClick={close}>
              Close
            </Button>
            {action === "add" ? (
              step < 2 ? (
                <Button
                  disabled={!mayEnroll || !validAgentForm}
                  onClick={() => setStep(step + 1)}
                >
                  Continue
                </Button>
              ) : invited ? (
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
                  variant="primary"
                  disabled={busy || !mayEnroll || !validAgentForm}
                  onClick={() =>
                    void work(async () => {
                      const r = await send<{
                        id: string;
                        enrollmentToken?: string;
                        expiresAt?: number;
                      }>(agentsURL + "/enrollments", "POST", {
                        name,
                        environmentId: environment,
                        ...(mode === "Legacy"
                          ? { minutes }
                          : mode === "Managed"
                            ? { minutes, mode }
                            : { mode, certificate: publicCertificate }),
                      });
                      invite(r.id);
                      setExpires(r.expiresAt ?? 0);
                      setBearer(r.enrollmentToken ?? "");
                      setPublicCertificate("");
                    })
                  }
                >
                  {mode === "External"
                    ? "Register public certificate"
                    : "Generate token"}
                </Button>
              )
            ) : (
              <Button
                variant={
                  action === "revoke" || action === "revoke-token"
                    ? "danger"
                    : "primary"
                }
                disabled={
                  busy ||
                  !permittedAction ||
                  (action === "replace-certificate" &&
                    !looksLikePublicCertificate(publicCertificate))
                }
                onClick={() => {
                  if (!target || !permittedAction) return;
                  void work(async () => {
                    const path = agentsURL + "/" + target.id;
                    if (action === "replace-token") {
                      const result = await send<{
                        id: string;
                        enrollmentToken: string;
                        expiresAt: number;
                      }>(path + "/enrollment", "POST", { action: "Replace" });
                      setMode("Managed");
                      invite(result.id);
                      setExpires(result.expiresAt);
                      setBearer(result.enrollmentToken);
                      setStep(2);
                      setAction("add");
                      return;
                    }
                    if (action === "revoke-token") {
                      await send(path + "/enrollment", "POST", {
                        action: "Revoke",
                      });
                    } else if (action === "replace-certificate") {
                      await send(path + "/certificate", "PUT", {
                        certificate: publicCertificate,
                      });
                    } else {
                      await send(path + "/" + action, "POST", {});
                    }
                    setAction("");
                    setTarget(undefined);
                  });
                }}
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
