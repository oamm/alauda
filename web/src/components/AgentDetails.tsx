import { restRequest } from "../api";
import { useState } from "react";
import { agentReadiness, agentReadinessExplanation, agentsURL } from "./agent-inventory";
import {
  CertificateMetadata,
  certificateDate,
  downloadCertificate,
} from "./AgentIdentitySettings";
import { DetailsList, errorText, send, useAdminData } from "./AdministrationUI";
import { executionReason, type MonitorSynchronization } from "./ExecutionQueue";
import {
  DialogFeedback,
  Alert,
  Button,
  DialogBody,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Drawer,
  DrawerContent,
  LoadingState,
  FormField,
  Input,
  StatusIndicator,
  Tooltip,
} from "./ui";
import type { Agent } from "./Agents";

const exactTime = (timestamp: number) =>
  timestamp > 0 ? new Date(timestamp * 1000).toLocaleString() : "Not available";

const relative = new Intl.RelativeTimeFormat("en", {
  numeric: "auto",
  style: "short",
});
const intervals = [
  [86_400, "day"],
  [3600, "hour"],
  [60, "minute"],
  [1, "second"],
] as const;

export function AgentLastSeen({ timestamp }: { timestamp: number }) {
  if (!timestamp) return <span className="agent-muted">Never</span>;
  const date = new Date(timestamp * 1000);
  const age = Math.floor((Date.now() - date.getTime()) / 1000);
  const interval = intervals.find(([size]) => age >= size);
  return (
    <Tooltip label={exactTime(timestamp)}>
      <time tabIndex={0} dateTime={date.toISOString()}>
        {interval
          ? relative.format(-Math.floor(age / interval[0]), interval[1])
          : "Just now"}
      </time>
    </Tooltip>
  );
}

export function AgentConnectivity({ agent }: { agent: Agent }) {
  // Core reports an inactive agent with a previous heartbeat as Offline.
  // Present it as administratively unmonitored instead of an outage.
  const status =
    agent.administrativeStatus === "Enabled"
      ? agent.connectivity
      : "Not monitored";
  return (
    <StatusIndicator
      domain="connectivity"
      status={status === "Offline" ? "unexpectedly offline" : status}
      variant="badge"
    />
  );
}

export type AgentLifecycleAction =
  | "enable"
  | "disable"
  | "revoke"
  | "revoke-token"
  | "replace-token"
  | "replace-certificate"
  | "edit"
  | "delete";

type LifecycleMenuAction = {
  action: AgentLifecycleAction;
  label: string;
  disabled: boolean;
  destructive: boolean;
};

export function AgentCertificateStatus({ agent }: { agent: Agent }) {
  if (agent.administrativeStatus === "Revoked")
    return (
      <StatusIndicator domain="certificate" status="Revoked" variant="badge" />
    );
  if (!agent.registeredAt && !agent.certificate)
    return (
      <span className="agent-muted">
        {agent.enrollment === "Pending"
          ? "Pending enrollment"
          : "No credential issued"}
      </span>
    );
  if (!agent.identityMode || agent.identityMode === "Legacy")
    return <span className="agent-muted">Agent token</span>;
  return (
    <StatusIndicator
      domain="certificate"
      status={agent.certificateStatus ?? "Unknown"}
      variant="badge"
    />
  );
}

export function agentActions(
  agent: Agent,
  permissions: Record<string, boolean>,
  available: boolean,
) {
  const actions: LifecycleMenuAction[] = [];
  const active = agent.administrativeStatus === "Enabled";
  const disabled = agent.administrativeStatus === "Disabled";
  if (permissions.manage && available)
    actions.push({
      action: "edit",
      label: "Edit agent",
      disabled: false,
      destructive: false,
    });
  if (active || disabled) {
    actions.push(
      {
        action: active ? "disable" : "enable",
        label: active ? "Disable agent" : "Enable agent",
        disabled: !permissions.manage || (disabled && !available),
        destructive: false,
      },
      {
        action: "revoke",
        label:
          agent.enrollment === "Pending" && agent.identityMode !== "Managed"
            ? "Revoke enrollment"
            : "Revoke credentials",
        disabled: !permissions.revoke,
        destructive: true,
      },
    );
  }
  if (agent.identityMode !== "External") {
    if (agent.enrollment === "Pending" && active)
      actions.push({
        action: "revoke-token",
        label: "Revoke enrollment token",
        disabled: !available || !permissions.enroll,
        destructive: true,
      });
    if (
      agent.administrativeStatus === "Revoked" ||
      (active &&
        ["Pending", "Expired", "Revoked"].includes(agent.enrollment)) ||
      (active && agent.certificateStatus === "Expired")
    ) {
      actions.push({
        action: "replace-token",
        label:
          agent.certificate || agent.registeredAt
            ? "Re-enroll agent"
            : "Generate replacement token",
        disabled: !available || !permissions.enroll,
        destructive: false,
      });
    }
  }
  if (
    agent.identityMode === "External" &&
    (active || disabled || agent.administrativeStatus === "Revoked")
  )
    actions.push({
      action: "replace-certificate",
      label:
        agent.administrativeStatus === "Revoked"
          ? "Re-enroll with external certificate"
          : "Replace external certificate",
      disabled:
        !available ||
        !permissions.manage ||
        (agent.administrativeStatus === "Revoked" && !permissions.enroll),
      destructive: false,
    });
  if (permissions.delete)
    actions.push({
      action: "delete",
      label: "Delete agent",
      disabled: false,
      destructive: true,
    });
  return actions.filter((action) => !action.disabled);
}

export type AgentAudit = {
  time: string;
  action: string;
  actor: string;
  outcome: string;
};
export type HistoricalRun = {
  id: string;
  issued: number;
  state: string;
  freshness: string;
  evidence?: { diagnosticCode: string };
};
type Result<T> = { data?: T; error?: string; loading: boolean };

function AgentRuntimeSettings({ agent, editable }: { agent: Agent; editable: boolean }) {
  const [override, setOverride] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const value = override ?? (agent.requestPollOverride ? String(agent.desiredRequestPollSeconds) : "");
  const seconds = value ? Number(value) : 0;
  const invalid = value !== "" && (!Number.isInteger(seconds) || seconds < 15 || seconds > 300);
  async function apply() {
    if (busy || invalid) return;
    setBusy(true);
    setNotice("");
    setError("");
    try {
      await send<void>(agentsURL + "/" + encodeURIComponent(agent.id) + "/runtime", "PUT", { requestPollSeconds: seconds });
      setNotice("Saved. The Agent will apply this setting on synchronization.");
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  return <>
    <DetailsList items={[
      ["Desired request polling", agent.desiredRequestPollSeconds ? `${agent.desiredRequestPollSeconds} s${agent.requestPollOverride ? " (override)" : " (default)"}` : undefined],
      ["Applied request polling", agent.appliedRequestPollSeconds ? `${agent.appliedRequestPollSeconds} s` : undefined],
    ]} />
    {editable && <details>
      <summary>Advanced settings</summary>
      <FormField label="Request polling interval (seconds)" error={invalid ? "Enter a whole number between 15 and 300." : undefined}>
        <Input type="number" min={15} max={300} step={1} value={value} placeholder="Inherit default"
          disabled={busy} onChange={(event) => setOverride(event.target.value)} />
      </FormField>
      <small>Clear the field to inherit Core’s default.</small>
      <div><Button onClick={() => void apply()} disabled={busy || invalid || override === undefined}>Apply settings</Button></div>
      {notice && <p role="status">{notice}</p>}
      {error && <p role="alert">{error}</p>}
    </details>}
  </>;
}

export function AgentDetails({
  agent,
  name,
  error,
  close,
  environment,
  audit,
  history,
  permissions,
  available,
  onAction,
}: {
  agent?: Agent;
  name: string;
  error?: string;
  close: () => void;
  environment: (id: string) => string;
  audit: Result<AgentAudit[]>;
  history: Result<HistoricalRun[]>;
  permissions: Record<string, boolean>;
  available: boolean;
  onAction: (action: AgentLifecycleAction, agent: Agent) => void;
}) {
  const [downloadError, setDownloadError] = useState("");
  const [downloading, setDownloading] = useState(false);
  const sync = agent?.synchronization;
  const monitors = useAdminData<MonitorSynchronization[]>(agent?.id ? agentsURL + "/" + encodeURIComponent(agent.id) + "/monitors" : "");
  const syncTime = (ms?: number) => ms ? new Date(ms).toLocaleString() : undefined;
  const syncStatus = sync && ({
    Stale: "Stale telemetry",
    Expired: "Authorization expired",
    Pending: "Awaiting acknowledgement",
    Applied: "Applied",
    Synchronized: "Synchronized",
    Outdated: "Outdated",
    Failed: "Failed",
  })[sync.state];

  async function download() {
    if (!agent?.certificate || downloading) return;
    setDownloading(true);
    setDownloadError("");
    try {
      const result = await restRequest<{ certificate: string }>(
        agentsURL + "/" + agent.id + "/certificate",
      );
      downloadCertificate(
        result.certificate,
        "alauda-agent-" + agent.id + ".pem",
      );
    } catch {
      setDownloadError("Public certificate download unavailable.");
    } finally {
      setDownloading(false);
    }
  }

  return (
    <Drawer
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <DrawerContent className="agent-details">
        <DialogHeader>
          <DialogTitle>{agent?.name || name || "Agent details"}</DialogTitle>
          <DialogDescription>
            {agent
              ? (agent.environmentIds ?? [agent.environmentId])
                  .map(environment)
                  .join(", ")
              : "Agent activity and configuration"}
          </DialogDescription>
        </DialogHeader>
        <DialogBody className="agent-details-body">
          {error && (
            <Alert tone="danger" title="Agent details unavailable">
              {error}
            </Alert>
          )}
          {!agent && !error && <LoadingState label="Loading agent details" />}
          {agent && (
            <>
              <section>
                <h3>Overview</h3>
                <DetailsList
                  items={[
                    ["Agent ID", <code>{agent.id}</code>],
                    [
                      "Administrative state",
                      <StatusIndicator
                        domain={
                          agent.administrativeStatus === "Enabled"
                            ? "configuration"
                            : "security"
                        }
                        status={agent.administrativeStatus}
                        variant="badge"
                      />,
                    ],
                    [
                      "Enrollment",
                      <StatusIndicator
                        domain="enrollment"
                        status={agent.enrollment}
                        variant="badge"
                      />,
                    ],
                  ]}
                />
              </section>
              <section>
                <h3>Connectivity and readiness</h3>
                <DetailsList
                  items={[
                    ["Connectivity", <AgentConnectivity agent={agent} />],
                    ["Last authenticated heartbeat", <AgentLastSeen timestamp={agent.lastHeartbeat} />],
                    [
                      "Readiness",
                      <StatusIndicator
                        domain="readiness"
                        status={agentReadiness(agent)}
                        variant="badge"
                      />,
                    ],
                  ]}
                />
                {agentReadinessExplanation(agent) && <p className="agent-muted">{agentReadinessExplanation(agent)}</p>}
              </section>
              <section>
                <h3>Platform and version</h3>
                <DetailsList
                  items={[
                    [
                      "Platform",
                      agent.architecture
                        ? "Linux " + agent.architecture
                        : "Not reported",
                    ],
                    ["Hostname", agent.hostname || "Not reported"],
                    ["Agent version", agent.version || "Not reported"],
                  ]}
                />
              </section>
              {sync && (
                <section>
                  <h3>Synchronization and delivery</h3>
                  <DetailsList items={[
                    ["Configuration", syncStatus],
                    ["Desired revision", <code title={sync.desiredRevision}>{sync.desiredRevision.slice(0, 12)}</code>],
                    ["Applied revision", sync.appliedRevision && <code title={sync.appliedRevision}>{sync.appliedRevision.slice(0, 12)}</code>],
                    ["Last report", syncTime(sync.reportedAtMs)],
                    ["Last successful acknowledgment", syncTime(sync.acknowledgedAtMs)],
                    ["Authorization expires", syncTime(sync.authorizedUntilMs)],
                    ["Monitors in desired snapshot", sync.synchronizedChecks],
                    ["Pending results", sync.pendingResults],
                    ["Oldest pending result", syncTime(sync.oldestPending)],
                    ["Last delivery", syncTime(sync.lastDelivery)],
                    ["SQLite storage", sync.storageBytes ? `${(sync.storageBytes / 1024).toFixed(0)} KiB` : undefined],
                    ["Result gaps", sync.dataGaps],
                  ]} />
                  {sync.error && <Alert tone="warning" title="Configuration could not be applied">{sync.error === "AgentConfigurationOutsideDeploymentPolicy"
                    ? "The Agent deployment policy did not permit the snapshot. Review the deployment boundary and the assigned destinations."
                    : "The Agent rejected the configuration snapshot. Check its persistent storage and local diagnostics."}</Alert>}
                  {sync.storageError && <Alert tone="warning" title="Result storage is constrained">Check pending deliveries and the Agent’s persistent storage before resuming work.</Alert>}
                </section>
              )}
              <section>
                <h3>Configuration</h3>
                <AgentRuntimeSettings key={agent.id} agent={agent} editable={permissions.manage && available} />
              </section>
              <section>
                <h3>Network access</h3>
                <DetailsList items={[
                  ["Deployment policy revision", agent.policyRevision],
                  ["Desired Network Policies revision", sync?.desiredNetworkRevision],
                  ["Applied Network Policies revision", sync?.appliedNetworkRevision],
                  ["Authorization", agent.deploymentCeiling ? "Synchronized Network Policies" : "Installed deployment definitions"],
                  ["Deployment domains", agent.deploymentCeiling?.domains?.map(({ value }) => value).join(", ")],
                  ["Deployment networks", agent.deploymentCeiling?.networks?.join(", ")],
                  ["Deployment ports", agent.deploymentCeiling?.ports],
                  ["Deployment protocols", agent.deploymentCeiling?.protocols?.join(", ")],
                  ["Additional credentialless capabilities", [agent.httpSupported && "HTTP / HTTPS", agent.dnsSupported && "DNS"].filter(Boolean).join(", ") || "None reported"],
                ]} />
                <a href="/network">Evaluate Network Policies</a>
              </section>
              <section>
                <h3>Monitors</h3>
                {monitors.loading && <LoadingState label="Loading assigned monitors" />}
                {monitors.error && <p role="alert">{monitors.error}</p>}
                {monitors.data?.length === 0 && <p>No assigned monitors.</p>}
                {monitors.data?.map((monitor) => <DetailsList key={monitor.id} items={[
                  ["Monitor", <a href={`/health/monitors/${encodeURIComponent(monitor.id)}`}>{monitor.name}</a>],
                  ["Environment", environment(monitor.environmentId)],
                  ["Synchronization", monitor.status],
                  ["Reason", executionReason(monitor.reasonCode)],
                  ["Desired revision", monitor.desiredRevision], ["Applied revision", monitor.appliedRevision || undefined],
                  ["Last acknowledgment", syncTime(monitor.appliedAtMs)],
                ]} />)}
                <a href={`/execution-queue?agent=${encodeURIComponent(agent.id)}`}>View Agent execution requests</a>
              </section>
              <section>
                <h3>Identity &amp; security</h3>
                <DetailsList
                  items={[
                    [
                      "Authentication",
                      !agent.registeredAt && !agent.certificate
                        ? "No credential issued"
                        : agent.identityMode === "Managed" ||
                            agent.identityMode === "External"
                          ? "Mutual TLS"
                          : "Individual Agent token",
                    ],
                    [
                      "Certificate management",
                      agent.identityMode === "Managed"
                        ? "Alauda Managed"
                        : agent.identityMode === "External"
                          ? "Externally Managed"
                          : agent.registeredAt
                            ? "Legacy"
                            : undefined,
                    ],
                    [
                      "Certificate status",
                      <AgentCertificateStatus agent={agent} />,
                    ],
                    [
                      "Last successful renewal",
                      agent.renewedAt
                        ? certificateDate(agent.renewedAt)
                        : undefined,
                    ],
                    ["Latest renewal outcome", agent.renewalOutcome],
                  ]}
                />
                {agent.certificate && (
                  <>
                    <CertificateMetadata certificate={agent.certificate} />
                    <Button
                      size="sm"
                      variant="secondary"
                      loading={downloading}
                      onClick={() => void download()}
                    >
                      Download public certificate
                    </Button>
                    {downloadError && <DialogFeedback title="Download failed" message={downloadError} />}
                  </>
                )}
                <DetailsList
                  items={[
                    [
                      "Local executor",
                      agent.executorId ? (
                        <code>{agent.executorId}</code>
                      ) : (
                        "Not reported"
                      ),
                    ],
                    [
                      "Local policy revision",
                      agent.policyRevision ? (
                        <code>{agent.policyRevision}</code>
                      ) : (
                        "Not reported"
                      ),
                    ],
                  ]}
                />
                <p className="agent-muted">
                  Agent execution uses its local policy and supports
                  credentialless checks.
                </p>
                <div className="agent-identity-actions">
                  {agentActions(agent, permissions, available)
                    .filter(
                      ({ action }) =>
                        action !== "enable" && action !== "disable",
                    )
                    .map((item) => (
                      <Button
                        size="sm"
                        key={item.action}
                        onClick={() => onAction(item.action, agent)}
                        disabled={item.disabled}
                        variant={item.destructive ? "danger" : "secondary"}
                      >
                        {item.label}
                      </Button>
                    ))}
                </div>
              </section>
              <section>
                <h3>Assigned health checks</h3>
                <DetailsList
                  items={[
                    [
                      "Assigned checks",
                      agent.assignedChecks?.length
                        ? agent.assignedChecks.map((id) => <div key={id}><code>{id}</code></div>)
                        : agent.assignedCheck ? <code>{agent.assignedCheck}</code> : "None",
                    ],
                    ["Additional capabilities", [agent.dnsSupported && "DNS", agent.httpSupported && "HTTP and HTTPS"].filter(Boolean).join(", ") || "None reported"],
                    [
                      "Local check",
                      agent.localCheck ? (
                        <code>{agent.localCheck}</code>
                      ) : (
                        "Not reported"
                      ),
                    ],
                  ]}
                />
              </section>
              <section>
                <h3>Registration and last communication</h3>
                <DetailsList
                  items={[
                    ["Registered", exactTime(agent.registeredAt)],
                    ["Last heartbeat", exactTime(agent.lastHeartbeat)],
                    ...(agent.enrollment === "Pending"
                      ? [
                          [
                            "Enrollment expires",
                            exactTime(agent.enrollmentExpires),
                          ] as [string, string],
                        ]
                      : []),
                  ]}
                />
              </section>
              <section>
                <h3>Recent execution results</h3>
                {history.error && (
                  <Alert tone="warning" title="Execution history unavailable">
                    {history.error}
                  </Alert>
                )}
                {history.loading && !history.data && (
                  <LoadingState label="Loading execution history" />
                )}
                {history.data?.length === 0 && (
                  <p className="agent-muted">No execution results.</p>
                )}
                {history.data?.length ? (
                  <ul className="agent-detail-events">
                    {history.data.map((run) => (
                      <li key={run.id}>
                        <strong>{run.state}</strong>
                        <span>
                          {new Date(run.issued).toLocaleString()} /{" "}
                          {run.freshness}
                        </span>
                        <span>
                          {run.evidence?.diagnosticCode ?? "Awaiting evidence"}
                        </span>
                      </li>
                    ))}
                  </ul>
                ) : null}
              </section>
              {permissions.audit && (
                <section>
                  <details>
                    <summary>Administrative audit</summary>
                    {audit.error && (
                      <Alert tone="warning" title="Audit history unavailable">
                        {audit.error}
                      </Alert>
                    )}
                    {audit.loading && !audit.data && (
                      <LoadingState label="Loading administrative audit" />
                    )}
                    {audit.data?.length === 0 && (
                      <p className="agent-muted">No audit events.</p>
                    )}
                    {audit.data?.length ? (
                      <ul className="agent-detail-events">
                        {audit.data.map((event, index) => (
                          <li key={event.time + event.action + index}>
                            <strong>{event.action}</strong>
                            <span>
                              {new Date(event.time).toLocaleString()} /{" "}
                              {event.actor}
                            </span>
                            <span>{event.outcome}</span>
                          </li>
                        ))}
                      </ul>
                    ) : null}
                  </details>
                </section>
              )}
            </>
          )}
        </DialogBody>
        <DialogFooter>
          <Button onClick={close} variant="secondary">
            Close
          </Button>
          {agent &&
            !error &&
            agentActions(agent, permissions, available)
              .filter(
                ({ action }) => action === "enable" || action === "disable",
              )
              .map((action) => (
                <Button
                  key={action.action}
                  onClick={() => onAction(action.action, agent)}
                  disabled={action.disabled}
                  variant={action.destructive ? "danger" : "secondary"}
                >
                  {action.label}
                </Button>
              ))}
        </DialogFooter>
      </DrawerContent>
    </Drawer>
  );
}
