import { useEffect, useState } from "react";
import { Activity, Plus } from "lucide-react";
import { DiagnosticStatus, HealthDiagnosticDetails, HealthExecutionStatus, diagnosticFromMetadata } from "./HealthDiagnostics";
import {
  HealthCheck,
  HealthResult,
  HealthStateView,
  ServiceInstance,
  Endpoint,
  AvailabilitySummary,
  listHealthResults,
  listHealthObservations,
  testHealthCheck,
  updateHealthCheck,
  type HealthPreview,
  type HealthObservation,
} from "../api";
import { displayObservedAvailability } from "../lib/observed-availability";
import { formatTimestamp, pluralize } from "../utils/format";
import { formatEndpointLabel } from "../lib/endpoint-form";
import {
  DialogFeedback,
  Alert,
  Button,
  DefinitionList,
  DialogBody,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Drawer,
  DrawerContent,
  EmptyState,
  Inline,
  ResourceList,
  ResourceRow,
  Section,
  Skeleton,
  Stat,
  StatGroup,
  StatusIndicator,
  HealthStatus,
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
} from "./ui";

type Props = {
  serviceKey?: string;
  environmentKey?: string;
  checks: HealthCheck[];
  checksLoading?: boolean;
  checksError?: string;
  states: HealthStateView[];
  instances: ServiceInstance[];
  endpoints: Endpoint[];
  availability: {
    availability24h?: AvailabilitySummary;
    availability7d?: AvailabilitySummary;
    availability30d?: AvailabilitySummary;
  };
  availabilityState?: "loading" | "ready" | "error";
  onRetryAvailability?: () => void;
  error: string;
  saving: boolean;
  onRun: (id: string) => Promise<void>;
  onSaved: () => Promise<void>;
  onConfigure?: (instance: ServiceInstance) => void;
  onEdit: (check: HealthCheck) => void;
  onDelete: (check: HealthCheck) => void;
  onInstances: () => void;
  onResults: (checkId?: string) => void;
  onChecks?: () => void;
  showAvailability?: boolean;
  status: string;
};

function checkInterval(seconds: number) {
  const units = [[86_400, "day"], [3600, "hour"], [60, "minute"], [1, "second"]] as const;
  const unit = units.find(([size]) => seconds >= size && seconds % size === 0);
  return unit ? pluralize(seconds / unit[0], unit[1]) : pluralize(seconds, "second");
}

function checkType(check: HealthCheck) {
  return check.type.replace("HEALTH_CHECK_TYPE_", "");
}
function resultObservation(result: HealthResult) {
  const diagnostics = diagnosticFromMetadata(result.metadata);
  return (
    result.errorMessage ||
    result.errorType ||
    (typeof (diagnostics?.durationMs ?? result.latencyMs) === "number"
      ? `${diagnostics?.durationMs ?? result.latencyMs} ms`
      : "Duration not recorded")
  );
}

function ReportedHealth({
  serviceKey,
  environmentKey,
  endpoints,
}: Pick<Props, "serviceKey" | "environmentKey" | "endpoints">) {
  const [items, setItems] = useState<HealthObservation[]>();
  const [error, setError] = useState(false);
  const [retry, setRetry] = useState(0);
  const [allReports,setAllReports] = useState(false);
  const [reportPage,setReportPage]=useState(0);
  const [now,setNow] = useState(Date.now);
  useEffect(()=>{const timer=setInterval(()=>setNow(Date.now()),5000);return()=>clearInterval(timer);},[]);
  useEffect(() => {
    if (!serviceKey) return;
    const request = new AbortController();
    setItems(undefined);
    setAllReports(false);
    setReportPage(0);
    setError(false);
    listHealthObservations(serviceKey, environmentKey, request.signal)
      .then((response) => {
        if (!request.signal.aborted) setItems(response.items ?? []);
      })
      .catch(() => {
        if (!request.signal.aborted) setError(true);
      });
    return () => request.abort();
  }, [serviceKey, environmentKey, retry]);
  if (!serviceKey) return null;
  const groupKey = (item: HealthObservation) =>
    JSON.stringify([item.environment, item.name,item.targetInstanceId,item.targetEndpointId]);
  const statuses = new Map<string, Set<string>>();
  for (const item of items ?? []) {
    if (item.status === "Unknown" || Date.parse(item.expiresAt) <= now)
      continue;
    const key = groupKey(item);
    const group = statuses.get(key) ?? new Set<string>();
    group.add(item.status);
    statuses.set(key, group);
  }
  const unique = new Set<string>();
  const recent = (items ?? []).filter(item => {
    if (unique.has(item.reporterService)) return false;
    unique.add(item.reporterService);
    return true;
  }).slice(0,5);
  return (
    <Section title="Reported by consumers">
      {error ? (
        <Alert tone="danger" title="Reported observations unavailable">
          <Button size="sm" onClick={() => setRetry((value) => value + 1)}>
            Retry
          </Button>
        </Alert>
      ) : !items ? (
        <Skeleton className="h-12" />
      ) : items.length ? (
        <ResourceList label="Reported observations">
          {(allReports ? items.slice(reportPage*10,reportPage*10+10) : recent).map((item, index) => (
            <ResourceRow
              key={`${item.environment}/${item.reporterService}/${item.reporterInstance}/${item.name}/${item.observedAt}/${index}`}
              title={item.name}
              description={
                <>
                  <span>
                    {item.reporterService} / {item.reporterInstance} →{" "}
                    {item.targetService} · {item.environment}
                  </span>
                  <span>
                    {item.reasonCode} · {item.durationMs} ms ·{" "}
                    {formatTimestamp(item.observedAt)}
                  </span>
                  {item.diagnosticMessage && <span>{item.diagnosticMessage}</span>}
                  <span>{item.evidenceSource || "Application"} {"\u00b7"} {item.verificationLevel || "Verification level unavailable"} {"\u00b7"} Expires {formatTimestamp(item.expiresAt)}</span>
                  {item.targetInstanceId && (
                    <span>
                      Instance {item.targetInstanceId}
                      {item.targetEndpointId && (
                        <> / endpoint {endpoints.find(({id}) => id === item.targetEndpointId)?.name ?? item.targetEndpointId}</>
                      )}
                    </span>
                  )}
                  {(statuses.get(groupKey(item))?.size ?? 0) > 1 && (
                    <span>Conflicting reports in this environment.</span>
                  )}
                </>
              }
              status={
                Date.parse(item.expiresAt)<=now
                  ? <StatusIndicator domain="evidence" status="Stale" />
                  : <HealthStatus status={item.operationalHealth || item.status} />
              }
            />
          ))}
          {items.length>recent.length&&<Button size="sm" onClick={()=>{setAllReports(value=>!value);setReportPage(0);}}>{allReports?"Show recent consumers":"View all reports"}</Button>}
          {allReports && items.length>10 && <div className="flex gap-2">
            <Button size="sm" disabled={reportPage===0} onClick={()=>setReportPage(p=>p-1)}>Previous reports</Button>
            <Button size="sm" disabled={(reportPage+1)*10>=items.length} onClick={()=>setReportPage(p=>p+1)}>Next reports</Button>
          </div>}
        </ResourceList>
      ) : (
        <EmptyState
          variant="inline"
          text="No observations reported for this service."
        />
      )}
    </Section>
  );
}

export function ServiceHealthView(props: Props) {
  const { onConfigure } = props;
  const [firstInstance] = props.instances;
  const [selection, setSelection] = useState("");

  const [results, setResults] = useState<HealthResult[]>([]);
  const [loading, setLoading] = useState(false);
  const [resultsError, setResultsError] = useState("");
  const [refresh, setRefresh] = useState(0);
  const [running, setRunning] = useState("");
  const [drawerBusy, setDrawerBusy] = useState(false);
  const [drawerError, setDrawerError] = useState("");
  const [preview, setPreview] = useState<HealthPreview>();
  const checkIds = JSON.stringify(props.checks.map((check) => check.id).sort());
  useEffect(() => {
    let active = true;
    const ids = JSON.parse(checkIds) as string[];
    setResults([]);
    setResultsError("");
    setLoading(ids.length > 0);
    Promise.all(ids.map((id) => listHealthResults(id)))
      .then((pages) => {
        if (!active) return;
        const allowed = new Set(ids);
        const unique = new Map(
          pages
            .flat()
            .filter((result) => allowed.has(result.healthCheckId))
            .map((result) => [result.id, result]),
        );
        setResults(
          [...unique.values()].sort(
            (a, b) =>
              (Date.parse(b.timestamp ?? "") || 0) -
              (Date.parse(a.timestamp ?? "") || 0),
          ),
        );
      })
      .catch((error) => {
        if (active)
          setResultsError(
            error instanceof Error
              ? error.message
              : "Unable to load health results",
          );
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [checkIds, refresh]);

  const selected = props.checks.find((check) => check.id === selection);
  function selectCheck(id: string) {
    setPreview(undefined);
    setDrawerError("");
    setSelection(id);
  }
  async function test(check: HealthCheck) {
    setDrawerBusy(true);
    setDrawerError("");
    setPreview(undefined);
    try {
      const metadata = { ...check.metadata };
      delete metadata.policyScope;
      setPreview(
        await testHealthCheck({
          checkId: check.id,
          instanceId: check.instanceId,
          endpointId: check.endpointId ?? "",
          directTarget: check.directTarget,
          executionEnvironmentId: check.executionEnvironmentId,
          type: check.type,
          timeoutSeconds: check.timeoutSeconds,
          metadata,
        }),
      );
    } catch (error) {
      setDrawerError(
        error instanceof Error ? error.message : "Unable to test the check.",
      );
    } finally {
      setDrawerBusy(false);
    }
  }
  async function toggle(check: HealthCheck) {
    setDrawerBusy(true);
    setDrawerError("");
    try {
      await updateHealthCheck({
        id: check.id,
        enabled: !check.enabled,
        description: check.description ?? "",
        intervalSeconds: check.intervalSeconds,
        timeoutSeconds: check.timeoutSeconds,
        failuresBeforeUnhealthy: check.failuresBeforeUnhealthy,
        successesBeforeHealthy: check.successesBeforeHealthy,
      });
      await props.onSaved();
    } catch (error) {
      setDrawerError(
        error instanceof Error ? error.message : "Unable to update the check.",
      );
    } finally {
      setDrawerBusy(false);
    }
  }
  const stateFor = (instance: ServiceInstance) =>
    props.states.find((state) => state.instanceId === instance.id)
      ?.currentState;
  const healthy = props.instances.filter(
    (instance) => stateFor(instance) === "HEALTH_STATE_HEALTHY",
  ).length;
  const unhealthy = props.instances.filter(
    (instance) => stateFor(instance) === "HEALTH_STATE_UNHEALTHY",
  ).length;
  const degraded = props.instances.filter(
    (instance) => stateFor(instance) === "HEALTH_STATE_DEGRADED",
  ).length;
  const disabled = props.instances.filter(
    (instance) => stateFor(instance) === "HEALTH_STATE_DISABLED",
  ).length;
  const unknown =
    props.instances.length - healthy - unhealthy - degraded - disabled;
  const overall = props.status;
  const latest = results[0];
  const latestDiagnostic = diagnosticFromMetadata(latest?.metadata);
  const lastLatency = latestDiagnostic ? latestDiagnostic.networkLatencyMs : undefined;
  const lastSuccess = results.find((result) => result.success);
  const monitored = props.instances.filter((instance) =>
    props.states.some(
      (state) => state.instanceId === instance.id && state.monitored,
    ),
  ).length;
  const windows: Array<[string, AvailabilitySummary | undefined]> = [
    ["24 hours", props.availability.availability24h],
    ["7 days", props.availability.availability7d],
    ["30 days", props.availability.availability30d],
  ];
  function target(check: HealthCheck) {
    const instance = props.instances.find(
      (instance) => instance.id === check.instanceId,
    );
    const endpoint = props.endpoints.find(
      (endpoint) => endpoint.id === check.endpointId,
    );
    return instance
      ? `${instance.name} · ${instance.address}${endpoint ? ` · ${formatEndpointLabel(endpoint)}` : instance.port ? `:${instance.port}` : ""}`
      : "Target not available in this scope";
  }
  async function run(check: HealthCheck) {
    setRunning(check.id);
    try {
      await props.onRun(check.id);
      setRefresh((value) => value + 1);
    } finally {
      setRunning("");
    }
  }
  function historyContent(items: HealthResult[]) {
    return (
      <ResourceList label="Health results">
        {items.map((result) => {
          const check = props.checks.find(
            (check) => check.id === result.healthCheckId,
          );
          return (
            <ResourceRow
              key={result.id}
              title={formatTimestamp(result.timestamp)}
              description={
                <>
                  <span>
                    {check?.name || "Health check"} ·{" "}
                    {props.instances.find(
                      (instance) => instance.id === result.instanceId,
                    )?.name || "Instance unavailable"}
                  </span>
                  <span>{resultObservation(result)}</span>
                </>
              }
              status={
                <HealthExecutionStatus result={result} />
              }
            />
          );
        })}
      </ResourceList>
    );
  }
  return (
    <div className="service-section-new">
      <Section title="Current status" divider={false}>
        <StatGroup label="Current health">
          <Stat
            label="Effective health"
            value={<HealthStatus status={overall} />}
          />
          <Stat
            label="Active checks"
            value={props.checks.filter((check) => check.enabled).length}
          />
          <Stat
            label="Last checked"
            value={
              latest?.timestamp
                ? formatTimestamp(latest.timestamp)
                : "No results"
            }
          />
          <Stat
            label="Last successful check"
            value={
              lastSuccess?.timestamp
                ? formatTimestamp(lastSuccess.timestamp)
                : "No results"
            }
          />
          <Stat
            label="Last latency"
            value={lastLatency == null ? "—" : lastLatency + " ms"}
          />
          <Stat label="Instances" value={props.instances.length} />
          <Stat label="Monitored" value={monitored} />
          <Stat label="Healthy" value={healthy} />
          <Stat label="Unhealthy" value={unhealthy} />
          <Stat label="Unknown" value={unknown} />
          {degraded > 0 ? <Stat label="Degraded" value={degraded} /> : null}
          {disabled > 0 ? <Stat label="Disabled" value={disabled} /> : null}
        </StatGroup>
      </Section>
      {props.showAvailability !== false ? (
        <Section title="Availability">
          {props.availabilityState === "loading" ? (
            <Skeleton aria-label="Loading availability" />
          ) : props.availabilityState === "error" ? (
            <Alert tone="danger" title="Unable to load availability">
              <Button size="sm" onClick={props.onRetryAvailability}>Retry</Button>
            </Alert>
          ) : (
            <StatGroup label="Availability windows" columns={3}>
              {windows.map(([label, summary]) => {
                const result = displayObservedAvailability(summary);
                const detail = [result.value === "N/A" && "Insufficient monitoring data", result.coverageLabel]
                  .filter(Boolean).join(" \u00b7 ");
                return <Stat key={label} label={label} value={result.value} detail={detail || undefined} />;
              })}
            </StatGroup>
          )}
        </Section>
      ) : null}
      <Section
        title="Health checks"
        action={
          firstInstance && onConfigure ? (
            <Button
              size="sm"
              variant="primary"
              onClick={() => onConfigure(firstInstance)}
            >
              <Plus size={16} aria-hidden="true" />
              Create health check
            </Button>
          ) : !firstInstance && !props.checks.length ? (
            <Button size="sm" variant="link" onClick={props.onInstances}>
              Go to Instances
            </Button>
          ) : null
        }
      >
        {props.checksLoading ? <Skeleton className="h-16" aria-label="Loading health checks" /> : props.checksError ?
          <Alert title="Health checks unavailable" tone="danger">{props.checksError}</Alert> : props.checks.length ? (
          <>
            <Table aria-label="Health checks" className="min-w-[48rem]">
              <TableHeader>
                <TableRow>
                  <TableHead className="min-w-40">Name</TableHead>
                  <TableHead>Type</TableHead>
                  <TableHead>Verification level</TableHead>
                  <TableHead>Scope</TableHead>
                  <TableHead>Source</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead numeric>Latency</TableHead>
                  <TableHead>Last checked</TableHead>
                  <TableHead>Actions</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {props.checks.slice(0, 5).map((check) => {
                  const endpoint = props.endpoints.find(({ id }) => id === check.endpointId);
                  const latest = results.find(
                    (result) => result.healthCheckId === check.id,
                  );
                  const diagnostic = diagnosticFromMetadata(latest?.metadata);
                  const expired = latest?.metadata?.expiresAt
                    ? Date.parse(latest.metadata.expiresAt) < Date.now()
                    : false;
                  const status = !check.enabled
                    ? "disabled"
                    : expired
                      ? "unknown"
                      : (latest?.metadata?.status ??
                        (latest
                          ? latest.success
                            ? "healthy"
                            : "unhealthy"
                          : "pending"));
                  return (
                    <TableRow key={check.id}>
                      <TableCell>
                        <Button
                          variant="link"
                          onClick={() => selectCheck(check.id)}
                        >
                          {check.name}
                        </Button>
                        <div
                          className="text-xs text-[var(--text-muted)]"
                          title={target(check)}
                        >
                          {props.instances.find(
                            (instance) => instance.id === check.instanceId,
                          )?.name || "Instance unavailable"}
                          {endpoint && <div>{formatEndpointLabel(endpoint)}</div>}
                        </div>
                      </TableCell>
                      <TableCell className="whitespace-nowrap">{checkType(check)}</TableCell>
                      <TableCell>
                        {diagnostic?.evidence?.verificationLevel ?? diagnostic?.verificationLevel ?? latest?.metadata?.verificationLevel ?? "—"}
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        {check.metadata?.policyScope
                          ? "Inherited from " +
                            check.metadata.policyScope.toLowerCase()
                          : "Instance"}
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        {latest?.metadata?.executionSource ?? "Not measured"}
                      </TableCell>
                      <TableCell>
                        {check.enabled && !expired && diagnostic?.evidence && diagnostic.evidence.verificationObjective !== "Legacy" ? <>
                          <StatusIndicator domain="evidence" status={diagnostic.evidence.checkOutcome}/>
                          <small className="block text-[var(--text-muted)]">Operational health {"\u00b7"} {diagnostic.evidence.operationalHealth}</small>
                        </> : check.enabled && !expired && diagnostic && diagnostic.executionStatus !== "Passed"
                          ? <DiagnosticStatus diagnostic={diagnostic} />
                          : <HealthStatus status={status} />}
                      </TableCell>
                      <TableCell numeric>
                        {diagnostic?.networkLatencyMs == null
                          ? "—"
                          : diagnostic.networkLatencyMs + " ms"}
                      </TableCell>
                      <TableCell>
                        {latest?.timestamp
                          ? formatTimestamp(latest.timestamp)
                          : "—"}
                      </TableCell>
                      <TableCell>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={!!running || !check.enabled}
                          onClick={() => void run(check)}
                        >
                          {running === check.id ? "Running" : "Run check"}
                        </Button>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
            {props.checks.length > 5 && props.onChecks ? (
              <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 text-xs text-[var(--text-muted)]">
                Showing 5 of {props.checks.length} checks.
                <Button size="sm" variant="link" onClick={props.onChecks}>
                  View all {props.checks.length} checks
                </Button>
              </div>
            ) : null}
          </>
        ) : (
          <EmptyState
            variant="section"
            icon={Activity}
            title="No health checks configured"
            description="Create a health check to monitor this service's health and availability."
          />
        )}
      </Section>
      <ReportedHealth
        serviceKey={props.serviceKey}
        environmentKey={props.environmentKey}
        endpoints={props.endpoints}
      />
      {props.checks.length > 0 ? (
        <Section
          title="Recent results"
          action={
            <Button size="sm" variant="link" onClick={() => props.onResults()}>
              View all results
            </Button>
          }
        >
          {loading ? (
            <Skeleton className="h-12" />
          ) : resultsError ? (
            <Alert tone="danger" title="Health results unavailable">
              <span>{resultsError}</span>
              <Button
                size="sm"
                onClick={() => setRefresh((value) => value + 1)}
              >
                Retry
              </Button>
            </Alert>
          ) : results.length ? (
            historyContent(results.slice(0, 5))
          ) : (
            <EmptyState
              variant="section"
              title="No health results yet"
              description="Run a check manually or wait for the next scheduled execution."
            />
          )}
        </Section>
      ) : null}
      <Drawer
        open={!!selected}
        onOpenChange={(open) => {
          if (!open) {
            selectCheck("");
          }
        }}
      >
        <DrawerContent size="lg" density="compact">
          <DialogHeader>
            <DialogTitle>{selected?.name || "Result history"}</DialogTitle>
            <DialogDescription>
              {selected
                ? target(selected)
                : "Latest recorded executions in the current service scope."}
            </DialogDescription>
          </DialogHeader>
          <DialogBody className="max-h-none">
            {props.error ? <DialogFeedback title="Health check operation failed" message={props.error} /> : null}
            {drawerError ? <DialogFeedback title="Health check operation failed" message={drawerError} /> : null}
            {preview && (
              <Alert tone="info" title="Test result">
                <HealthStatus status={preview.status} />{" "}
                {preview.diagnostics && <DiagnosticStatus diagnostic={preview.diagnostics} />}
                {preview.message && <p>{preview.message}</p>}
                <HealthDiagnosticDetails diagnostic={preview.diagnostics} />
              </Alert>
            )}
            {selected ? (
              <div className="alauda-detail-stack">
                <Section title="Configuration" divider={false}>
                  <DefinitionList>
                    <dt>Type</dt>
                    <dd>{checkType(selected)}</dd>
                    <dt>State</dt>
                    <dd>
                      <StatusIndicator
                        domain="configuration"
                        status={selected.enabled ? "enabled" : "disabled"}
                      />
                    </dd>
                    <dt>Path</dt>
                    <dd>{selected.metadata?.path || "Not specified"}</dd>
                    <dt>Expected status</dt>
                    <dd>
                      {selected.metadata?.expectedStatus || "Not specified"}
                    </dd>
                    <dt>Interval</dt>
                    <dd>{checkInterval(selected.intervalSeconds)}</dd>
                    <dt>Timeout</dt>
                    <dd>{selected.timeoutSeconds}s</dd>
                    <dt>Failure threshold</dt>
                    <dd>{selected.failuresBeforeUnhealthy}</dd>
                    <dt>Recovery threshold</dt>
                    <dd>{selected.successesBeforeHealthy}</dd>
                  </DefinitionList>
                </Section>
                <Section title="Current state">
                  <DefinitionList>
                    <dt>Status</dt>
                    <dd>
                      <HealthStatus
                        status={
                          props.states.find(
                            (state) => state.instanceId === selected.instanceId,
                          )?.currentState || "unknown"
                        }
                      />
                    </dd>
                    <dt>Consecutive failures</dt>
                    <dd>
                      {props.states.find(
                        (state) => state.instanceId === selected.instanceId,
                      )?.consecutiveFailures ?? "Not available"}
                    </dd>
                    <dt>Consecutive successes</dt>
                    <dd>
                      {props.states.find(
                        (state) => state.instanceId === selected.instanceId,
                      )?.consecutiveSuccesses ?? "Not available"}
                    </dd>
                  </DefinitionList>
                </Section>
                <Section
                  title="Recent executions"
                  action={
                    <Button
                      size="sm"
                      variant="link"
                      onClick={() => props.onResults(selected.id)}
                    >
                      View all results
                    </Button>
                  }
                >
                  {results.filter(
                    (result) => result.healthCheckId === selected.id,
                  ).length ? (
                    historyContent(
                      results
                        .filter(
                          (result) => result.healthCheckId === selected.id,
                        )
                        .slice(0, 3),
                    )
                  ) : (
                    <EmptyState
                      variant="inline"
                      text="No executions recorded."
                    />
                  )}
                </Section>
              </div>
            ) : null}
          </DialogBody>
          <DialogFooter>
            {selected ? (
              <Inline>
                <Button
                  disabled={drawerBusy || !!running}
                  onClick={() => void test(selected)}
                >
                  Test check
                </Button>
                <Button
                  disabled={!!running || drawerBusy || !selected.enabled}
                  onClick={() => {
                    void run(selected);
                  }}
                >
                  Run check
                </Button>
                <Button
                  disabled={drawerBusy}
                  onClick={() => {
                    setSelection("");
                    props.onEdit(selected);
                  }}
                >
                  Edit check
                </Button>
                <Button
                  disabled={drawerBusy || !!running}
                  onClick={() => void toggle(selected)}
                >
                  {selected.enabled ? "Disable check" : "Enable check"}
                </Button>
                <Button
                  variant="danger"
                  disabled={props.saving || drawerBusy}
                  onClick={() => props.onDelete(selected)}
                >
                  Delete check
                </Button>
              </Inline>
            ) : null}
            <Button
              onClick={() => {
                setSelection("");
              }}
            >
              Done
            </Button>
          </DialogFooter>
        </DrawerContent>
      </Drawer>
    </div>
  );
}
