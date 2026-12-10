import { Fragment, useState } from "react";
import { Activity, ArrowLeft } from "lucide-react";
import {
  getAvailability,
  getHealthCheck,
  queryHealthChecks,
  queryHealthResults,
  restRequest,
  type HealthCheckRecord,
  type HealthResultRecord,
} from "../api";
import { useRegisteredCredentialBinding } from "../components/HealthCredentials";
import { executionReason } from "../components/ExecutionQueue";
import { MonitorNetworkAuthorization } from "../components/NetworkSecurity";
import {
  HealthExecutionStatus,
  diagnosticFromMetadata,
} from "../components/HealthDiagnostics";
import { ResultDetail } from "../components/HealthResultDetail";
import {
  Alert,
  Button,
  DefinitionList,
  EmptyState,
  HealthStatus,
  Skeleton,
  Stat,
  StatGroup,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Workspace,
} from "../components/ui";
import { tlsLabels } from "../components/health-transport";
import { healthOperationLabels } from "../lib/health-check-form";
import { timeZoneName, readTimeZone } from "../lib/time-range";
import { displayObservedAvailability } from "../lib/observed-availability";
import { formatTimestamp } from "../utils/format";
import {
  MonitorActions,
  TypeIcon,
  canRun,
  currentState,
  monitorAddress,
  monitorType,
  useMonitorData,
  type MonitorOperations,
} from "./monitor-ui";
import type { HealthWorkspaceProps } from "./HealthWorkspace";

const observationStates = [
  "healthy",
  "degraded",
  "unhealthy",
  "unknown",
  "missing",
] as const;
const observationLabels = {
  healthy: "Healthy",
  degraded: "Degraded",
  unhealthy: "Unhealthy",
  unknown: "Unknown",
  missing: "No observation",
};
type Observation = (typeof observationStates)[number];
type Bucket = { startUtc: string; endUtc: string; status: string };
const statusObservation: Record<string, Observation> = {
  Operational: "healthy",
  Degraded: "degraded",
  Unavailable: "unhealthy",
  Unknown: "unknown",
  "No data": "missing",
};

export function MonitorDetail({
  props,
  ops,
}: {
  props: HealthWorkspaceProps;
  ops: MonitorOperations;
}) {
  const query = new URLSearchParams({ checkId: props.monitorId || "" });
  if (props.selectedEnvironmentId)
    query.set("environmentId", props.selectedEnvironmentId);
  const state = useMonitorData(
    query.toString(),
    (signal) => queryHealthChecks(query, signal),
    props.refreshVersion,
  );
  const item = state.data?.items[0];
  return (
    <>
      <Button variant="ghost" className="monitor-back" onClick={props.onBack}>
        <ArrowLeft size={16} /> Back to monitors
      </Button>
      {state.error ? (
        <Alert tone="danger" title="Monitor unavailable">
          {state.error}
        </Alert>
      ) : !item ? (
        state.loading ? (
          <div role="status" aria-label="Loading monitor">
            <Skeleton className="h-24" />
          </div>
        ) : (
          <EmptyState
            variant="section"
            icon={Activity}
            title="Monitor unavailable"
            description="Select a monitor in this environment."
          />
        )
      ) : (
        <MonitorOverview
          key={query.toString()}
          props={props}
          item={item}
          ops={ops}
        />
      )}
    </>
  );
}

function MonitorOverview({
  props,
  item,
  ops,
}: {
  props: HealthWorkspaceProps;
  item: HealthCheckRecord;
  ops: MonitorOperations;
}) {
  const [selectedResult, selectResult] = useState<HealthResultRecord>();
  const scope = {
    checkId: item.id,
    ...(item.environmentId ? { environmentId: item.environmentId } : {}),
  };
  const availability = useMonitorData(
    item.id,
    (signal) =>
      getAvailability(
        {
          healthCheckId: item.id,
          environmentId: item.environmentId || undefined,
        },
        signal,
      ),
    props.refreshVersion,
  );
  const observed = displayObservedAvailability(
    availability.data?.availability24h,
  );
  const config = useMonitorData(
    item.id,
    () => getHealthCheck(item.id),
    props.refreshVersion,
  );
  const metadata = config.data?.metadata;
  const hasBinding = metadata?.authenticationMode === "ExternalSecretProvider";
  const credential = useRegisteredCredentialBinding(
    props.canReadCredentialBindings && hasBinding ? item.id : "",
    props.refreshVersion,
  );
  const binding = credential.data?.binding;
  const credentials = [
    {
      id: binding?.usernameId,
      group: binding?.usernameGroupId,
      label: "Username reference",
    },
    {
      id: binding?.credentialId,
      group: binding?.groupId,
      label: "Credential reference",
    },
  ].flatMap(({ id, group, label }) => {
    if (!id) return [];
    const choice = credential.data?.choices?.find(
      (entry) => entry.id === id && (entry.groupId || "") === (group || ""),
    );
    return [
      {
        label,
        value: choice
          ? [choice.groupName, choice.name].filter(Boolean).join(" / ")
          : "Configured reference unavailable",
      },
    ];
  });
  const recent = useMonitorData(
    item.id,
    (signal) =>
      queryHealthResults(
        new URLSearchParams({ ...scope, pageSize: "5" }),
        signal,
      ),
    props.refreshVersion,
  );
  const history = useMonitorData(
    item.id,
    (signal) =>
      restRequest<{ items: { checkId: string; days: Bucket[] }[] }>(
        "/api/v1/health/service-status?" +
          new URLSearchParams({ ...scope, layout: "all", range: "24h" }),
        { signal },
      ),
    props.refreshVersion,
  );
  const direct = item.targetSource === "direct";
  const lastCheck = item.latestResultAt
    ? formatTimestamp(item.latestResultAt)
    : "Not run";
  const source = item.executionSource ?? "Unknown";
  const op = metadata?.operation ?? "";
  const lifecycle = currentState(item);
  return (
    <>
      <header className="monitor-detail-header">
        <div className="monitor-detail-identity">
          <TypeIcon type={item.type} />
          <div>
            <div className="monitor-detail-title">
              <h2>{item.name}</h2>
              <HealthStatus status={lifecycle} />
            </div>
            <p>
              {[
                monitorType(item.type),
                source,
                item.environment || "All environments",
                item.enabled ? "Enabled" : "Disabled",
              ].join(" · ")}
            </p>
          </div>
        </div>
        <div className="monitor-detail-actions">
          {canRun(item, ops) && (
            <Button
              variant="primary"
              disabled={Boolean(ops.busy)}
              onClick={() => ops.run(item)}
            >
              Run now
            </Button>
          )}
          {ops.canWrite && (
            <Button
              variant="secondary"
              disabled={Boolean(ops.busy)}
              onClick={() => ops.edit(item)}
            >
              Edit
            </Button>
          )}
          <MonitorActions item={item} ops={ops} detail />
        </div>
      </header>
      <StatGroup label="Monitor observations" columns={4}>
        <Stat
          label="24-hour observed availability"
          value={
            availability.loading && !availability.data ? "…" : observed.value
          }
        />
        <Stat
          label="Last network latency"
          value={
            item.latestNetworkLatencyMs != null
              ? item.latestNetworkLatencyMs + " ms"
              : "—"
          }
        />
        <Stat label="Check interval" value={item.intervalSeconds + " s"} />
        <Stat label="Most recent execution" value={lastCheck} />
      </StatGroup>
      <Workspace className="monitor-detail-section">
        <h3>Availability history</h3>
        {availability.error && (
          <Alert
            tone="danger"
            title="Observed availability could not be loaded"
          />
        )}
        {observed.coverageLabel && (
          <p className="monitor-secondary">
            {observed.coverageLabel} in the last 24 hours
          </p>
        )}
        {history.error ? (
          <Alert
            tone="danger"
            title="Execution observations could not be loaded"
          >
            {history.error}
          </Alert>
        ) : !history.data ? (
          <div role="status" aria-label="Loading observations">
            <Skeleton className="h-10" />
          </div>
        ) : (
          <ObservationTimeline
            buckets={
              history.data.items.find(({ checkId }) => checkId === item.id)
                ?.days ?? []
            }
          />
        )}
      </Workspace>
      <div className="monitor-detail-columns">
        <Workspace className="monitor-detail-section">
          <h3>Configuration</h3>
          <DefinitionList>
            {[
              { label: "Type", value: monitorType(item.type) },
              ...(op
                ? [
                    {
                      label: "Operation",
                      value:
                        healthOperationLabels[
                          op as keyof typeof healthOperationLabels
                        ] ?? op,
                    },
                  ]
                : []),
              { label: "Execution source", value: source },
              ...(item.agentName
                ? [{ label: "Agent", value: item.agentName }]
                : []),
              ...(item.executionSource === "Agent" ? [
                { label: "Synchronization", value: item.synchronization ?? "Pending" },
                { label: "Desired revision", value: item.desiredRevision ?? "Unavailable" },
                { label: "Applied revision", value: item.appliedRevision || "Awaiting acknowledgment" },
                { label: "Applied at", value: item.appliedAtMs ? new Date(item.appliedAtMs).toLocaleString() : "Awaiting acknowledgment" },
                ...(item.synchronizationReason ? [{ label: "Synchronization reason", value: executionReason(item.synchronizationReason) }] : []),
              ] : []),
              { label: "Timeout", value: item.timeoutSeconds + " s" },
              ...(metadata?.tlsMode
                ? [
                    {
                      label: "TLS",
                      value: tlsLabels[metadata.tlsMode] ?? metadata.tlsMode,
                    },
                  ]
                : []),
              ...(lifecycle === "pending" || lifecycle === "disabled"
                ? [
                    {
                      label: "Effective health",
                      value: <HealthStatus status="unknown" />,
                    },
                  ]
                : []),
              ...(metadata?.authenticationMode
                ? [
                    {
                      label: "Authentication",
                      value: hasBinding
                        ? "Registered credential references"
                        : metadata.authenticationMode,
                    },
                  ]
                : []),
              ...credentials,
            ].map(({ label, value }) => (
              <Fragment key={label}>
                <dt>{label}</dt>
                <dd>{value}</dd>
              </Fragment>
            ))}
          </DefinitionList>
          {item.synchronizationReason && (
            <MonitorNetworkAuthorization checkId={item.id} reason={item.synchronizationReason} />
          )}
          {config.error && (
            <p className="monitor-secondary">
              Additional configuration is unavailable.
            </p>
          )}
        </Workspace>
        <Workspace className="monitor-detail-section">
          <h3>Target and association</h3>
          <DefinitionList>
            {[
              {
                label: "Destination",
                value: monitorAddress(item) || "Unavailable",
              },
              ...(item.path
                ? [{ label: "Path", value: item.path.split(/[?#]/, 1)[0] }]
                : []),
              {
                label: "Environment",
                value: item.environment || "All environments",
              },
              {
                label: "Association",
                value: direct ? "Standalone" : "Registered infrastructure",
              },
              ...(!direct && item.service
                ? [
                    {
                      label: "Service",
                      value: (
                        <Button
                          variant="ghost"
                          onClick={() =>
                            props.onServiceHealth(
                              item.serviceId,
                              item.environmentId,
                            )
                          }
                        >
                          {item.service}
                        </Button>
                      ),
                    },
                  ]
                : []),
              ...(!direct && item.instance
                ? [
                    {
                      label: "Instance",
                      value:
                        props.onServiceInstances && item.serviceId ? (
                          <Button
                            variant="ghost"
                            onClick={() =>
                              props.onServiceInstances?.(
                                item.serviceId,
                                item.environmentId,
                              )
                            }
                          >
                            {item.instance}
                          </Button>
                        ) : (
                          item.instance
                        ),
                    },
                  ]
                : []),
              ...(!direct && item.endpoint
                ? [{ label: "Endpoint", value: item.endpoint }]
                : []),
            ].map(({ label, value }) => (
              <Fragment key={label}>
                <dt>{label}</dt>
                <dd>{value}</dd>
              </Fragment>
            ))}
          </DefinitionList>
        </Workspace>
      </div>
      <Workspace className="monitor-detail-section">
        <header>
          <h3>Recent execution results</h3>
          <Button variant="secondary" onClick={() => props.onResults(item.id)}>
            View all results
          </Button>
        </header>
        {recent.error ? (
          <Alert tone="danger" title="Recent results could not be loaded">
            {recent.error}
          </Alert>
        ) : !recent.data ? (
          <div role="status" aria-label="Loading recent results">
            <Skeleton className="h-12" />
          </div>
        ) : recent.data.results.length ? (
          <Table aria-label="Recent executions" className="monitor-executions">
            <TableHeader>
              <TableRow>
                <TableHead>Timestamp</TableHead>
                <TableHead>Outcome</TableHead>
                <TableHead className="monitor-table-metadata" numeric>
                  Latency
                </TableHead>
                <TableHead className="monitor-table-metadata">Source</TableHead>
                <TableHead>
                  <span className="sr-only">Details</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {recent.data.results.map((result) => {
                const latency = diagnosticFromMetadata(
                  result.metadata,
                )?.networkLatencyMs;
                return (
                  <TableRow key={result.id}>
                    <TableCell>
                      {formatTimestamp(result.timestamp)}
                      <div className="monitor-secondary monitor-mobile-metadata">
                        {result.executionSource}
                        {latency != null && " · " + latency + " ms"}
                      </div>
                    </TableCell>
                    <TableCell>
                      <HealthExecutionStatus result={result} />
                    </TableCell>
                    <TableCell className="monitor-table-metadata" numeric>
                      {latency != null ? latency + " ms" : "—"}
                    </TableCell>
                    <TableCell className="monitor-table-metadata">
                      {result.executionSource ?? "—"}
                    </TableCell>
                    <TableCell>
                      <Button
                        variant="ghost"
                        onClick={() => selectResult(result)}
                      >
                        Details
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        ) : (
          <EmptyState
            variant="section"
            icon={Activity}
            title="No executions recorded"
            description="Execution results appear after a check runs."
          />
        )}
      </Workspace>
      <ResultDetail
        result={selectedResult}
        displayZone={timeZoneName(readTimeZone(null))}
        onClose={() => selectResult(undefined)}
        onService={props.onServiceHealth}
      />
    </>
  );
}

function ObservationTimeline({ buckets }: { buckets: Bucket[] }) {
  return (
    <div className="monitor-observations">
      {buckets.length > 0 && (
        <div
          className="monitor-observation-strip"
          role="group"
          aria-label="Hourly execution observations"
        >
          {buckets.map((bucket) => {
            const state = statusObservation[bucket.status] ?? "unknown";
            const label =
              formatTimestamp(bucket.startUtc) +
              " · " +
              observationLabels[state];
            return (
              <span
                key={bucket.startUtc}
                className={"observation-" + state}
                title={label}
                role="img"
                aria-label={label}
              />
            );
          })}
        </div>
      )}
      {buckets.length > 0 && (
        <div className="monitor-observation-window">
          <span>{formatTimestamp(buckets[0].startUtc)}</span>
          <span>Now</span>
        </div>
      )}
      {buckets.some(({ status }) => status !== "No data") ? (
        <ul className="monitor-observation-legend">
          {observationStates.map((state) => (
            <li key={state}>
              <span className={"observation-" + state} />
              {observationLabels[state]}
            </li>
          ))}
        </ul>
      ) : (
        <p className="monitor-secondary">
          No execution observations in this window.
        </p>
      )}
    </div>
  );
}
