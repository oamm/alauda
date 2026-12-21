import { useEffect, useRef, useState } from "react";
import type { Environment } from "../api";
import { AdminTable, Choice, DetailsList, errorText, send, settingsURL, useAdminData, useAdminPage } from "./AdministrationUI";
import { agentsURL } from "./agent-inventory";
import { Alert, Button, Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle, FormField, Input, LoadingState } from "./ui";

export type MonitorSynchronization = {
  id: string;
  name: string;
  environmentId: string;
  protocol: string;
  desiredRevision: string;
  appliedRevision: string;
  appliedAtMs?: number;
  status: "Pending" | "Synchronized" | "Outdated" | "Failed" | "Not applicable";
  reasonCode?: string;
};

export function executionReason(reason?: string) {
  if (!reason) return undefined;
  return ({
    AgentConfigurationChanged: "The monitor or its authorization changed. Wait for the current revision to synchronize.",
    AgentDeploymentRestriction: "The Agent deployment policy prohibits this operation or destination.",
    AgentNetworkPolicyDenied: "Core Network Policies did not authorize this request.",
    ExplicitDenyRule: "A matching Core Deny rule blocks the assigned destination.",
    NoMatchingAllowRule: "Core has no active Allow rule for this Agent, environment and destination.",
    ProtectedDestination: "Alauda’s mandatory destination protections denied the operation.",
    AgentEnvironmentUnauthorized: "The Agent is no longer authorized for this environment.",
    AgentOperationUnsupported: "The Agent does not support this operation.",
    AgentExecutionRequestExpired: "The request expired before Core received a result.",
    AgentResultStorageUnavailable: "The Agent could not reserve durable result storage.",
  } as Record<string, string>)[reason] ?? reason;
}

export function requestMonitorExecution(agent: string, monitor: MonitorSynchronization, signal?: AbortSignal) {
  return send<{ id: string }>(agentsURL + "/" + encodeURIComponent(agent) + "/test", "POST", {
    healthCheckId: monitor.id,
    requiredRevision: monitor.desiredRevision,
    idempotencyKey: crypto.randomUUID(),
  }, signal);
}

type ExecutionRequest = {
  id: string;
  operation: string;
  agentId: string;
  environmentId: string;
  healthCheckId: string;
  resourceName: string;
  requiredRevision: string;
  requestedBy: string;
  createdAtMs: number;
  expiresAtMs: number;
  claimedAtMs?: number;
  startedAtMs?: number;
  finishedAtMs?: number;
  status: string;
  attemptCount: number;
  reasonCode?: string;
  policyRevision: string;
  deploymentPolicyRevision: string;
  result?: { checkOutcome: string; durationMs?: number; dnsStatus?: string; addressValidation?: string;
    reachability?: string; tlsValidation?: string; protocolAvailability?: string };
};

export const executionRequestsURL = settingsURL + "/execution-requests";
const url = executionRequestsURL;
const states = ["Pending", "Claimed", "Running", "Completed", "Failed", "Rejected", "Expired", "Cancelled"];
const date = (value?: number) => value ? new Date(value).toLocaleString() : undefined;

export function ExecutionQueue({ environments }: { environments: Environment[] }) {
  const [params] = useState(() => new URLSearchParams(window.location.search));
  const [selected, setSelected] = useState(params.get("requestId") ?? "");
  const [agent, setAgent] = useState(params.get("agent") ?? "");
  const [environment, setEnvironment] = useState("");
  const [status, setStatus] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [search, setSearch] = useState("");
  const [appliedSearch, setAppliedSearch] = useState("");
  const [revision, refresh] = useState(0);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const page = useAdminPage<ExecutionRequest, {counts?: Record<string, number>}>(url, { agent, environment, status, search: appliedSearch,
    from: from ? String(new Date(from + "T00:00:00").getTime()) : "",
    to: to ? String(new Date(to + "T23:59:59.999").getTime()) : "",
  }, revision, true);
  const detail = useAdminData<ExecutionRequest>(selected ? url + "/" + encodeURIComponent(selected) : "", revision, true);
  const agents = useAdminData<{ agents: {id: string; name: string}[] }>(agentsURL + "?pageSize=100");
  const envName = (id: string) => environments.find((item) => item.id === id)?.name ?? id;
  const agentName = (id: string) => agents.data?.agents?.find((item) => item.id === id)?.name ?? id;
  const loading = useRef(false);
  loading.current = page.loading || detail.loading;
  useEffect(() => {
    const refreshVisible = () => {
      if (document.hidden || loading.current) return;
      loading.current = true;
      refresh((value) => value + 1);
    };
    const timer = window.setInterval(refreshVisible, 20_000);
    document.addEventListener("visibilitychange", refreshVisible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refreshVisible);
    };
  }, []);
  async function cancel() {
    if (!detail.data || busy) return;
    setBusy(true);
    setFailure("");
    try {
      await send<void>(url + "/" + encodeURIComponent(detail.data.id) + "/cancel", "POST", {});
      refresh((value) => value + 1);
    } catch (err) {
      setFailure(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  const request = detail.data;
  function show(id: string) {
    setFailure("");
    setSelected(id);
  }
  return <section className="admin-workspace" aria-labelledby="execution-queue-title">
    <h1 id="execution-queue-title">Execution Queue</h1>
    <p>Monitor asynchronous execution requests across your infrastructure.</p>
    {page.data?.counts && <div aria-label="Execution request counts" className="flex flex-wrap gap-2">
      {["Pending", "Running", "Completed", "Failed", "Rejected", "Expired"].map((name) => (
        <Button key={name} size="sm" variant="secondary" aria-pressed={status === name}
          onClick={() => setStatus(status === name ? "" : name)}>{name} {page.data?.counts?.[name] ?? 0}</Button>
      ))}
    </div>}
    <div className="admin-filters">
      <form onSubmit={(event) => { event.preventDefault(); setAppliedSearch(search.trim()); }}>
        <FormField label="Request ID or monitor"><Input value={search} maxLength={128} onChange={(event) => setSearch(event.target.value)} /></FormField>
        <Button type="submit" size="sm">Search</Button>
      </form>
      <Choice label="Agent" value={agent} set={setAgent} choices={[
        {value: "", label: "All agents"},
        ...(agents.data?.agents ?? []).map(({id, name}) => ({value: id, label: name})),
        ...(agent && !agents.data?.agents?.some(({id}) => id === agent) ? [{value: agent, label: agent}] : []),
      ]} />
      <Choice label="Environment" value={environment} set={setEnvironment} choices={[
        {value: "", label: "All environments"}, ...environments.map(({id, name}) => ({value: id, label: name})),
      ]} />
      <Choice label="Status" value={status} set={setStatus} choices={[
        {value: "", label: "All statuses"}, ...states.map((name) => ({value: name, label: name})),
      ]} />
      <FormField label="From"><Input type="date" value={from} onChange={(event) => setFrom(event.target.value)} /></FormField>
      <FormField label="Through"><Input type="date" value={to} onChange={(event) => setTo(event.target.value)} /></FormField>
    </div>
    <AdminTable label="Execution requests" columns={["Request", "Monitor", "Agent", "Environment", "Status", "Requested", "Duration", "Actions"]}
      loading={page.loading && !page.data} error={page.error} empty="No execution requests match these filters."
      rows={(page.data?.items ?? []).map((item) => [
        <code title={item.id}>{item.id.slice(0, 8)}</code>,
        <a href={`/health/monitors/${encodeURIComponent(item.healthCheckId)}`}>{item.resourceName}</a>,
        <a href={`/agents?agentId=${encodeURIComponent(item.agentId)}`}>{agentName(item.agentId)}</a>,
        envName(item.environmentId), item.status, date(item.createdAtMs),
        item.result?.durationMs == null ? "—" : `${item.result.durationMs} ms`,
        <Button size="sm" variant="ghost" onClick={() => show(item.id)}>View request</Button>,
      ])}
    />
    {page.pagination}
    <Dialog open={Boolean(selected)} onOpenChange={(open) => !open && show("")}>
      <DialogContent>
        <DialogHeader><DialogTitle>Execution request</DialogTitle></DialogHeader>
        <DialogBody>
          {detail.error && <Alert tone="danger" title="Request unavailable">{detail.error}</Alert>}
          {!request && detail.loading && <LoadingState label="Loading request" />}
          {request && <DetailsList items={[
            ["Request ID", <code>{request.id}</code>],
            ["Operation", "Health check execution"],
            ["Monitor", <a href={`/health/monitors/${encodeURIComponent(request.healthCheckId)}`}>{request.resourceName}</a>],
            ["Requested executor", agentName(request.agentId)],
            ["Reported executor", request.result && (request.result.dnsStatus || request.result.durationMs != null)
              ? agentName(request.agentId) : "No runtime evidence"],
            ["Environment", envName(request.environmentId)],
            ["Required revision", request.requiredRevision], ["Requested by", request.requestedBy],
            ["Core policy revision", request.policyRevision], ["Deployment policy revision", request.deploymentPolicyRevision],
            ["Status", request.status], ["Requested", date(request.createdAtMs)], ["Claimed", date(request.claimedAtMs)],
            ["Started", date(request.startedAtMs)], ["Finished", date(request.finishedAtMs)], ["Expires", date(request.expiresAtMs)],
            ["Attempts", request.attemptCount], ["Outcome", request.result?.checkOutcome],
            ["DNS", request.result?.dnsStatus || "Not executed"], ["Address validation", request.result?.addressValidation || "Not executed"],
            ["Connectivity", request.result?.reachability], ["TLS", request.result?.tlsValidation],
            ["Protocol validation", request.result?.protocolAvailability], ["Reason", executionReason(request.reasonCode)],
          ]} />}
          {failure && <Alert tone="danger" title="Cancellation unavailable">{failure}</Alert>}
        </DialogBody>
        <DialogFooter>
          {request?.status === "Pending" && <Button disabled={busy} onClick={() => void cancel()}>Cancel request</Button>}
          <Button variant="ghost" onClick={() => show("")}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </section>;
}
