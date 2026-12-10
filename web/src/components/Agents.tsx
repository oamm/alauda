import { useCallback, useEffect, useRef, useState } from "react";
import {
  FilterX,
  Plus,
  Server,
  Terminal,
  Trash2,
} from "lucide-react";
import {
  APIError,
  restRequest,
  type Environment,
  type HealthPreview,
  type HealthEvidence,
} from "../api";
import { send, useAdminData, errorText } from "./AdministrationUI";
import {
  DialogFeedback,
  ActionMenu,
  Alert,
  Button,
  notify,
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
  MultiSelect,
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
  agentReadiness,
  agentsURL,
  matchesAgent,
  useAgentInventory,
  type AgentFilter,
} from "./agent-inventory";
import type { AgentCertificate } from "./AgentIdentitySettings";
import {
  AgentEnrollment,
  EnrollmentCoreURL,
  enrollmentOrigin,
} from "./AgentEnrollment";
import "./agents.css";

export { agentsURL };
export type AgentIdentityMode = "Legacy" | "Managed" | "External";
const identityModes: Record<AgentIdentityMode, string> = {
  Managed: "Managed certificates",
  External: "External certificates",
  Legacy: "Agent token",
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
  environmentIds?: string[];
  administrativeStatus: string;
  enrollment: string;
  enrollmentExpires: number;
  registeredAt: number;
  lastHeartbeat: number;
  connectivity: string;
  readiness: string;
  readinessReason?: string;
  autonomous?: boolean;
  synchronization?: {
    state: "Stale" | "Expired" | "Pending" | "Applied";
    appliedRevision?: string;
    desiredRevision: string;
    reportedAtMs: number;
    authorizedUntilMs: number;
    synchronizedChecks: number;
    pendingResults: number;
    oldestPending?: number;
    lastDelivery?: number;
    storageBytes?: number;
    storageError?: boolean;
    dataGaps: number;
  };
  httpSupported?: boolean;
  dnsSupported?: boolean;
  assignedChecks?: string[];
  inventoryStatus?: string;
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
export function agentOperationIssue(a: Agent, capability?: "dns" | "http", environment?: string): string {
  if (environment && !(a.environmentIds ?? [a.environmentId]).includes(environment))
    return "Agent is outside this execution environment";
  if (a.administrativeStatus && a.administrativeStatus !== "Enabled") return "Agent must be enabled";
  if (a.enrollment && a.enrollment !== "Consumed") return "Agent must enroll first";
  if (capability === "http" && !a.httpSupported) return "Upgrade this Agent for HTTP checks";
  if (capability === "dns" && !a.dnsSupported) return "Upgrade this Agent for DNS checks";
  return "";
}

type Run = {
  id: string;
  configurationId: string;
  state: string;
  issued: number;
  finished: number;
  freshness: string;
  objective: string;
  agentId: string;
  evidenceSource: string;
  centralPolicyRevision?: string;
  localPolicyRevision?: string;
  evidence?: HealthEvidence & {
    durationMs: number;
    networkLatencyMs: number | null;
    dnsStatus?: string;
    addressValidation?: string;
  };
};
export async function testAgent(
  agent: Pick<Agent, "id" | "name" | "assignedCheck">,
  target: { host: string; port: number; protocol: string },
  signal: AbortSignal,
  progress?: (state: "Pending" | "Running") => void,
): Promise<HealthPreview> {
  const job = await send<{ id: string }>(
    agentsURL + "/" + agent.id + "/test",
    "POST",
    { healthCheckId: agent.assignedCheck },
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
    if (run && (run.agentId !== agent.id || run.configurationId !== agent.assignedCheck || run.evidenceSource !== "Agent"))
      throw Error("Agent evidence did not match the requested execution context.");
    if (run?.state === "Leased") progress?.("Running");
    const ev = run?.evidence;
    if (run && ev) {
      const evidence = {
        ...ev,
        operation: run.objective === "SecureConnectivity" ? "check-certificate" : "connect",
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
        stages: [
          ...(ev.dnsStatus ? [{ name: "DnsResolution", status: ev.dnsStatus }] : []),
          ...(ev.addressValidation ? [{ name: "ResolvedAddressPolicy", status: ev.addressValidation }] : []),
        ],
        executionId: run.id,
        configurationId: run.configurationId,
        centralPolicyRevision: run.centralPolicyRevision,
        localPolicyRevision: run.localPolicyRevision,
        dnsStatus: ev.dnsStatus,
        addressValidation: ev.addressValidation,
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
  {
    filter: "offline",
    definition: resolveStatus("connectivity", "Unexpectedly offline"),
  },
  {
    filter: "restricted",
    definition: resolveStatus("readiness", "Restricted"),
  },
  {
    filter: "disabled",
    definition: resolveStatus("configuration", "Disabled"),
  },
  { filter: "pending", definition: resolveStatus("enrollment", "Pending") },
  { filter: "revoked", definition: resolveStatus("certificate", "Revoked") },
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

function deletionBlocked(error: unknown) {
  return (
    error instanceof APIError &&
    (error.code === "agent_not_found" || error.code === "agent_has_assignments")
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
  const [name, setName] = useState("");
  const [selectedEnvironments, setEnvironments] = useState<string[]>([]);
  const [minutes, setMinutes] = useState(15);
  const [mode, setMode] = useState<AgentIdentityMode>("Legacy");
  const [publicCertificate, setPublicCertificate] = useState("");
  const [expires, setExpires] = useState(0);
  const [bearer, setBearer] = useState("");
  const [invited, invite] = useState("");
  const [enrollmentGeneration, setEnrollmentGeneration] = useState(0);
  const [error, setError] = useState<Error>();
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
  const clearBearer = useCallback(() => setBearer(""), []);
  const refreshConnected = useCallback(() => refresh((value) => value + 1), []);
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
      setName("");
      setError(undefined);
    }
  }, [list.forbidden]);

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
    setName("");
    setError(undefined);
  }
  async function work(fn: () => Promise<void>) {
    if (operation.current) return;
    operation.current = true;
    setBusy(true);
    setError(undefined);
    try {
      await fn();
      refresh((r) => r + 1);
    } catch (e) {
      setError(e instanceof Error ? e : new Error(errorText(e)));
      if (action === "delete" && deletionBlocked(e)) refresh((r) => r + 1);
    } finally {
      operation.current = false;
      setBusy(false);
    }
  }
  function addAgent() {
    if (!mayEnroll) return;
    setEnvironments(
      environments.some((e) => e.enabled && e.id === environmentScope)
        ? [environmentScope]
        : [],
    );
    setError(undefined);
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
    select("");
    setName(agent.name);
    setEnvironments(agent.environmentIds ?? [agent.environmentId]);
    setPublicCertificate("");
    setError(undefined);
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
    selectedEnvironments.length > 0 &&
    !!enrollmentOrigin(list.data?.coreUrl ?? "") &&
    modes.includes(mode) &&
    (mode === "External"
      ? looksLikePublicCertificate(publicCertificate)
      : Number.isInteger(minutes) && minutes >= 1 && minutes <= maximumMinutes);
  async function replaceEnrollment(
    id: string,
    identityMode: AgentIdentityMode,
  ) {
    const result = await send<{
      id: string;
      enrollmentToken: string;
      expiresAt: number;
    }>(agentsURL + "/" + id + "/enrollment", "POST", { action: "Replace" });
    setMode(identityMode);
    invite(result.id);
    setExpires(result.expiresAt);
    setBearer(result.enrollmentToken);
    setEnrollmentGeneration((generation) => generation + 1);
    setAction("add");
  }

  const environmentField = (
    <>
      <FormField label="Environments">
        <MultiSelect
          aria-label="Environments"
          searchLabel={environments.length > 8 ? "Search environments" : undefined}
          options={environments
            .filter((e) => e.enabled)
            .map((e) => ({ value: e.id, label: e.name }))}
          value={selectedEnvironments}
          onValueChange={setEnvironments}
          placeholder="Select environments"
        />
      </FormField>
      <div className="agent-chips">
        {selectedEnvironments.map((id) => (
          <button
            type="button"
            key={id}
            aria-label={"Remove " + envName(id)}
            onClick={() =>
              setEnvironments(
                selectedEnvironments.filter((value) => value !== id),
              )
            }
          >
            {envName(id)} ×
          </button>
        ))}
      </div>
    </>
  );
  function environmentChips(agent: Agent) {
    const names = (agent.environmentIds ?? [agent.environmentId]).map(envName);
    return (
      <span className="agent-chips" title={names.join(", ")}>
        {names.slice(0, 3).map((n, i) => (
          <span key={i}>{n}</span>
        ))}
        {names.length > 3 && <span>+{names.length - 3}</span>}
      </span>
    );
  }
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
        status={agentReadiness(agent)}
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
            {list.data.enrollmentIssue ||
              "Core requires agents.enabled, an agent-accessible HTTPS agents.coreUrl, and authentication."}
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
                          {environmentChips(agent)}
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
                    <TableCell numeric>{agent.assignedChecks?.length ?? (agent.assignedCheck ? 1 : 0)}</TableCell>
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
                      <span>{environmentChips(agent)}</span>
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
                          {`${agent.assignedChecks?.length ?? (agent.assignedCheck ? 1 : 0)} assigned`}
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
          className={
            action === "add"
              ? "agent-dialog agent-enrollment-dialog"
              : action === "delete"
                ? "agent-dialog agent-delete-dialog"
                : "agent-dialog"
          }
          dismissLocked={busy}
          dismissDirty={false}
        >
          <DialogHeader>
            <DialogTitle>
              {action === "add" ? (
                <span className="agent-dialog-title">
                  <span className="agent-dialog-icon">
                    <Server size={17} aria-hidden="true" />
                  </span>
                  {invited ? "Connect your agent" : "Enroll agent"}
                </span>
              ) : action === "delete" ? (
                <span className="agent-dialog-title">
                  <span className="agent-dialog-icon destructive">
                    <Trash2 size={17} aria-hidden="true" />
                  </span>
                  Delete agent
                </span>
              ) : action === "edit" ? (
                "Edit agent"
              ) : action === "replace-token" ? (
                "Generate replacement enrollment token?"
              ) : action === "revoke-token" ? (
                "Revoke enrollment token?"
              ) : action === "replace-certificate" ? (
                "Replace external certificate?"
              ) : (
                action + " agent?"
              )}
            </DialogTitle>
            <DialogDescription>
              {action === "add"
                ? invited
                  ? "Install the agent and run the join command on the target server."
                  : "Choose the environments and authentication for this agent."
                : target?.name}
            </DialogDescription>
            {action === "add" && (
              <ol
                className="agent-enrollment-steps"
                aria-label="Enrollment progress"
              >
                <li aria-current={!invited ? "step" : undefined}>
                  1. Configure
                </li>
                <li aria-current={invited ? "step" : undefined}>2. Connect</li>
              </ol>
            )}
          </DialogHeader>
          <DialogBody className="agent-dialog-body">
            {error && (
              <DialogFeedback title={action === "delete"
                    ? "Agent deletion failed"
                    : "Agent operation failed"
                } message={error.message} />
            )}
            {action === "add" ? (
              !invited ? (
                <>
                  <FormField label="Agent name">
                    <Input
                      value={name}
                      maxLength={63}
                      onChange={(e) => setName(e.target.value)}
                    />
                  </FormField>
                  {environmentField}
                  <fieldset className="agent-auth-picker">
                    <legend>Agent authentication</legend>
                    {(["Managed", "External", "Legacy"] as const).map(
                      (item) => (
                        <label
                          key={item}
                          data-selected={mode === item}
                          aria-disabled={!modes.includes(item)}
                        >
                          <input
                            type="radio"
                            name="agent-authentication"
                            checked={mode === item}
                            disabled={!modes.includes(item)}
                            onChange={() => configureMode(item)}
                          />
                          <span>
                            <strong>{identityModes[item]}</strong>{" "}
                            {item === "Managed" && modes.includes(item) && (
                              <small>Recommended</small>
                            )}
                            <span>
                              {!modes.includes(item)
                                ? list.data?.unavailableModes?.[item] ||
                                  "Unavailable on this Core. Check Agent identity settings."
                                : item === "Managed"
                                  ? "Core issues and renews the client certificate."
                                  : item === "External"
                                    ? "Register a public certificate issued by your CA."
                                    : "Use a bearer credential for compatibility."}
                            </span>
                          </span>
                        </label>
                      ),
                    )}
                  </fieldset>
                  <div className="agent-enrollment-fields">
                    <EnrollmentCoreURL url={list.data?.coreUrl ?? ""} />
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
                  </div>
                </>
              ) : (
                <AgentEnrollment
                  key={enrollmentGeneration}
                  id={invited}
                  name={name}
                  environment={selectedEnvironments.map(envName)}
                  mode={mode}
                  advertisedCore={list.data?.coreUrl ?? ""}
                  managedServerCA={Boolean(
                    list.data?.serverUsesManagedCA ??
                    list.data?.serverCARequired,
                  )}
                  token={bearer}
                  expires={expires}
                  busy={busy}
                  clearToken={clearBearer}
                  onConnected={refreshConnected}
                  onEnrolled={refreshConnected}
                  regenerate={
                    mayEnroll && mode !== "External"
                      ? () => void work(() => replaceEnrollment(invited, mode))
                      : undefined
                  }
                />
              )
            ) : action === "edit" ? (
              <>
                <FormField label="Agent name">
                  <Input
                    value={name}
                    maxLength={63}
                    onChange={(event) => setName(event.target.value)}
                  />
                </FormField>
                {permissions.enroll && environmentField}
              </>
            ) : action === "delete" && target ? (
              <>
                <dl className="agent-enrollment-summary">
                  <div>
                    <dt>Environment</dt>
                    <dd>{environmentChips(target)}</dd>
                  </div>
                  <div>
                    <dt>Administrative status</dt>
                    <dd>
                      <StatusIndicator
                        domain={
                          target.administrativeStatus === "Enabled"
                            ? "configuration"
                            : "security"
                        }
                        status={target.administrativeStatus}
                        variant="badge"
                      />
                    </dd>
                  </div>
                  <div>
                    <dt>Assigned health checks</dt>
                    <dd>
                      {target.assignedCheck ||
                      (error instanceof APIError &&
                        error.code === "agent_has_assignments")
                        ? 1
                        : 0}
                    </dd>
                  </div>
                  <div>
                    <dt>Connectivity</dt>
                    <dd>
                      <AgentConnectivity agent={target} />
                    </dd>
                  </div>
                </dl>
                <Alert tone="danger" title="Permanent deletion">
                  Deleting this agent removes it from the inventory and
                  permanently invalidates its enrollment credentials and active
                  sessions. Historical health check results and audit events
                  will be preserved.
                </Alert>
                {target.assignedCheck && (
                  <Alert tone="warning" title="Assigned health check">
                    Reassign or detach the health check before deleting this
                    agent.
                  </Alert>
                )}
              </>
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
              {action === "add" && invited ? "Close" : "Cancel"}
            </Button>
            {action === "add" ? (
              invited ? (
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
                        environmentIds: selectedEnvironments,
                        ...(mode === "Legacy"
                          ? { minutes }
                          : mode === "Managed"
                            ? { minutes, mode }
                            : { mode, certificate: publicCertificate }),
                      });
                      invite(r.id);
                      setExpires(r.expiresAt ?? 0);
                      setBearer(r.enrollmentToken ?? "");
                      setEnrollmentGeneration((generation) => generation + 1);
                      setPublicCertificate("");
                    })
                  }
                >
                  {mode === "External"
                    ? "Register public certificate"
                    : "Generate enrollment token"}
                </Button>
              )
            ) : (
              <Button
                variant={
                  action === "revoke" ||
                  action === "revoke-token" ||
                  action === "delete"
                    ? "danger"
                    : "primary"
                }
                disabled={
                  busy ||
                  !permittedAction ||
                  (action === "edit" &&
                    (!name.trim() || !selectedEnvironments.length)) ||
                  (action === "delete" &&
                    (Boolean(target?.assignedCheck) ||
                      deletionBlocked(error))) ||
                  (action === "replace-certificate" &&
                    !looksLikePublicCertificate(publicCertificate))
                }
                onClick={() => {
                  if (!target || !permittedAction) return;
                  void work(async () => {
                    const path = agentsURL + "/" + target.id;
                    if (action === "replace-token") {
                      await replaceEnrollment(
                        target.id,
                        target.identityMode ?? "Legacy",
                      );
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
                    } else if (action === "edit") {
                      const previous = target.environmentIds ?? [
                        target.environmentId,
                      ];
                      const changed =
                        previous.length !== selectedEnvironments.length ||
                        previous.some(
                          (id) => !selectedEnvironments.includes(id),
                        );
                      await send(path, "PUT", {
                        name: name.trim(),
                        ...(permissions.enroll && changed
                          ? {
                              environmentIds: selectedEnvironments,
                              expectedEnvironmentIds: previous,
                            }
                          : {}),
                      });
                    } else if (action === "delete") {
                      await send(path, "DELETE", {
                        confirmed: true,
                        expectedCheck: target.assignedCheck ?? "",
                      });
                      notify.success("Agent deleted", target.name);
                    } else {
                      await send(path + "/" + action, "POST", {});
                    }
                    setAction("");
                    setTarget(undefined);
                  });
                }}
              >
                {action === "delete"
                  ? busy
                    ? "Deleting…"
                    : "Delete agent"
                  : action === "edit"
                    ? "Save changes"
                    : "Confirm"}
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}
