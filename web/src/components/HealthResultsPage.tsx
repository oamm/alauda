import { useEffect, useRef, useState } from "react";
import { HealthExecutionStatus, diagnosticFromMetadata } from "./HealthDiagnostics";
import { ResultDetail, TargetSummary, duration, typeName } from "./HealthResultDetail";
import { ArrowLeft, ArrowRight } from "lucide-react";
import {
  listHealthProviders,
  queryHealthResults,
  type HealthResultRecord,
  type Service,
  type Environment,
  type ServiceInstance,
  type Endpoint,
  type HealthCheck,
  type ServiceDeployment,
} from "../api";
import { formatDateTime } from "../lib/date-format";
import {
  absoluteFields,
  readTimeRange,
  readTimeZone,
  resolveTimeRange,
  timeZoneName,
  timeZonePreference,
  type TimeRange,
  type TimeZone,
} from "../lib/time-range";
import { TimeRangePicker } from "./ui/time-range-picker";
import {
  ContextualAction,
  FilterBar,
  FormField,
  Input,
  SearchInput,
  Select,
  Button,
  IconButton,
  EmptyState,
  Alert,
  Skeleton,
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
  StatusIndicator,
  resolveStatus,
  FilterChip,
  ResourceList,
  ResourceRow,
  Pagination,
} from "./ui";

function relativeTime(value: string) {
  const delta = Math.round((Date.now() - Date.parse(value)) / 60000);
  return delta >= 0 && delta < 60 ? `${Math.max(1, delta)} min ago` : "";
}

type Props = {
  services: Service[];
  environments: Environment[];
  instances: ServiceInstance[];
  endpoints: Endpoint[];
  checks: HealthCheck[];
  deployments: ServiceDeployment[];
  environmentId?: string;
  refreshRevision?: number;
  onBack: () => void;
  onService?: (id: string, environmentId: string) => void;
  onInstance?: (id: string, serviceId: string, environmentId: string) => void;
  onCheck?: (id: string) => void;
};

export function HealthResultsPage(props: Props) {
  const [search, setSearch] = useState(window.location.search);
  const [data, setData] = useState<{
    results: HealthResultRecord[];
    nextPageToken: string;
  }>({ results: [], nextPageToken: "" });
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [loadedScope, setLoadedScope] = useState("");
  const [selection, setSelection] = useState<HealthResultRecord>();
  const [retry, setRetry] = useState(0);
  const [providerTypes, setProviderTypes] = useState<string[]>([]);
  const anchor = useRef<{
    key: string;
    refresh: number;
    retry: number;
    now: Date;
  }>();
  const refresh = props.refreshRevision ?? 0;
  const environmentId = props.environmentId ?? "";
  const requestScope = environmentId + "|" + search;
  const params = new URLSearchParams(search);
  const backToMonitor = typeof window.history.state?.returnTo === "string";
  const range = readTimeRange(params);
  const zone = readTimeZone(params.get("timeZone"));
  const displayZone = timeZoneName(zone);
  const get = (key: string) =>
    params.get(key) ?? (key === "environmentId" ? environmentId : "");
  const checkTypes = [...new Set([
    get("type"),
    ...providerTypes,
    ...props.checks.map(({ type }) => type),
    ...data.results.map(({ type }) => type),
    // Older execution records can retain these retired provider types.
    "HEALTH_CHECK_TYPE_GRPC", "HEALTH_CHECK_TYPE_UDP", "HEALTH_CHECK_TYPE_HEARTBEAT",
  ].filter(Boolean))].sort();
  useEffect(() => {
    const pop = () => setSearch(window.location.search);
    window.addEventListener("popstate", pop);
    return () => window.removeEventListener("popstate", pop);
  }, []);
  function go(next: URLSearchParams) {
    if (next.toString() === params.toString()) return;
    window.history.pushState(
      window.history.state,
      "",
      `/health/results${next.size ? `?${next}` : ""}`,
    );
    setSearch(window.location.search);
  }
  function update(key: string, value: string) {
    const next = new URLSearchParams(search);
    if (value || (key === "environmentId" && environmentId))
      next.set(key, value);
    else next.delete(key);
    next.delete("pageToken");
    if (key === "serviceId" || key === "environmentId") {
      next.delete("instanceId");
      next.delete("endpointId");
      next.delete("checkId");
    }
    if (key === "instanceId") {
      next.delete("endpointId");
      next.delete("checkId");
    }
    if (key === "endpointId") next.delete("checkId");
    go(next);
  }
  function clearAll() {
    go(new URLSearchParams());
  }
  function updateRange(value: TimeRange, timeZone: TimeZone) {
    localStorage.setItem(timeZonePreference, timeZone);
    const next = new URLSearchParams(search);
    for (const field of [...absoluteFields, "timeRange", "pageToken"])
      next.delete(field);
    if (value.type === "relative") next.set("timeRange", value.preset);
    if (value.type === "absolute") {
      for (const field of absoluteFields)
        if (value[field]) next.set(field, value[field]);
    }
    next.set("timeZone", timeZone);
    go(next);
  }
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    const query = new URLSearchParams(search);
    if (!query.has("environmentId") && environmentId)
      query.set("environmentId", environmentId);
    const activeRange = readTimeRange(query);
    const activeZone = timeZoneName(readTimeZone(query.get("timeZone")));
    const pageScope = new URLSearchParams(query);
    pageScope.delete("pageToken");
    pageScope.delete("pageSize");
    pageScope.sort();
    const key = pageScope.toString();
    if (
      !anchor.current ||
      anchor.current.key !== key ||
      anchor.current.refresh !== refresh ||
      anchor.current.retry !== retry
    ) {
      anchor.current = { key, refresh, retry, now: new Date() };
    }
    try {
      const bounds = resolveTimeRange(
        activeRange,
        activeZone,
        anchor.current.now,
      );
      for (const field of absoluteFields) {
        const value = bounds[field];
        if (value) query.set(field, value);
        else query.delete(field);
      }
    } catch (failure) {
      setError(
        failure instanceof Error ? failure.message : "Enter valid dates.",
      );
      setLoading(false);
      return;
    }
    query.delete("timeRange");
    query.delete("timeZone");
    queryHealthResults(query, controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) {
          setData(value);
          setLoadedScope(requestScope);
        }
      })
      .catch((e) => {
        if (!controller.signal.aborted)
          setError(e instanceof Error ? e.message : "Unable to load results");
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [search, retry, refresh, environmentId, requestScope]);
  useEffect(() => {
    const controller = new AbortController();
    listHealthProviders(controller.signal).then(({ providers }) => {
      if (!controller.signal.aborted && Array.isArray(providers)) {
        setProviderTypes(providers.map(({ type }) => type));
      }
    }).catch(() => {
      // Existing checks and returned history still provide filter choices.
    });
    return () => controller.abort();
  }, []);
  const scopedInstances = props.instances.filter((instance) => {
    const deployment = props.deployments.find(
      (value) => value.id === instance.deploymentId,
    );
    return (
      (!get("serviceId") || deployment?.serviceId === get("serviceId")) &&
      (!get("environmentId") ||
        deployment?.environmentId === get("environmentId"))
    );
  });
  const scopedEndpoints = props.endpoints.filter(
    (endpoint) =>
      scopedInstances.some((instance) => instance.id === endpoint.instanceId) &&
      (!get("instanceId") || endpoint.instanceId === get("instanceId")),
  );
  const scopedChecks = props.checks.filter(
    (check) =>
      check.directTarget ? !get("serviceId") && !get("instanceId") && !get("endpointId") &&
        (!get("environmentId") || check.directTarget.environmentId === get("environmentId")) :
      scopedInstances.some((instance) => instance.id === check.instanceId) &&
      (!get("instanceId") || check.instanceId === get("instanceId")) &&
      (!get("endpointId") || check.endpointId === get("endpointId")),
  );
  const advancedKeys = [
    "environmentId",
    "instanceId",
    "endpointId",
    "port",
    "type",
    "checkId",
    "sort",
    "outcome",
    "executionSource",
  ].filter((key) => params.get(key));
  const token = Number(get("pageToken") || 0);
  const size = Number(get("pageSize") || 25);
  const first = data.results.length ? token + 1 : 0;
  const last = token + data.results.length;
  const hasNext = !!data.nextPageToken;
  function select(
    key: string,
    label: string,
    items: { id: string; name: string }[],
  ) {
    return (
      <FormField label={label}>
        <Select value={get(key)} onChange={(e) => update(key, e.target.value)}>
          <option value="">
            {key === "serviceId"
              ? "All services"
              : key === "status"
                ? "All results"
                : "All"}
          </option>
          {items.map((item) => (
            <option key={item.id} value={item.id}>
              {item.name}
            </option>
          ))}
        </Select>
      </FormField>
    );
  }
  const chips: Array<[string, string, string]> = [];
  const chip = (key: string, label: string, value: string) => {
    if (value) chips.push([key, label, value]);
  };
  chip(
    "serviceId",
    "Service",
    props.services.find((item) => item.id === get("serviceId"))?.displayName ||
      props.services.find((item) => item.id === get("serviceId"))?.name ||
      get("serviceId"),
  );
  const explicitEnvironment = params.get("environmentId");
  if (explicitEnvironment) {
    chip("environmentId", "Environment", props.environments.find((item) => item.id === explicitEnvironment)?.name || explicitEnvironment);
  }
  chip(
    "instanceId",
    "Instance",
    props.instances.find((item) => item.id === get("instanceId"))?.name ||
      get("instanceId"),
  );
  chip(
    "endpointId",
    "Endpoint",
    props.endpoints.find((item) => item.id === get("endpointId"))?.name ||
      get("endpointId"),
  );
  chip("port", "Port", get("port"));
  chip("type", "Type", typeName(get("type")));
  chip(
    "checkId",
    "Monitor",
    props.checks.find((item) => item.id === get("checkId"))?.name ||
      get("checkId"),
  );
  chip("status", "Result", get("status"));
  chip("executionSource", "Source", get("executionSource"));
  chip("search", "Search", get("search"));
  return (
    <div className="grid min-w-0 gap-4">
      {(backToMonitor || params.get("serviceId")) && <ContextualAction
        label={backToMonitor ? "Back to monitor" : "Back to service health"}
        icon={ArrowLeft}
        variant="ghost"
        onClick={props.onBack}
      />}
      <div className="health-results-surface" aria-busy={loading || undefined}>
        <FilterBar
          collapseAfter={4}
          persistentDisclosure
          compact
          activeAdvanced={advancedKeys.length}
        >
          <TimeRangePicker
            value={range}
            zone={zone}
            onChange={updateRange}
            allowAllTime
            allowOpenEnded
          />
          {select(
            "serviceId",
            "Service",
            props.services.map((s) => ({
              id: s.id,
              name: s.displayName || s.name,
            })),
          )}
          {select("status", "Result", [
            {
              id: "healthy",
              name: resolveStatus("execution", "healthy").label,
            },
            {
              id: "unhealthy",
              name: resolveStatus("execution", "unhealthy").label,
            },
            { id: "degraded", name: "Degraded" },
            { id: "unknown", name: "Unknown" },
          ])}
          <FormField label="Search">
            <SearchInput
              value={get("search")}
              placeholder="Search targets, checks, failures"
              onChange={(e) => update("search", e.target.value)}
            />
          </FormField>
          {select("environmentId", "Environment", props.environments)}
          {select("instanceId", "Instance", scopedInstances)}
          {select("endpointId", "Endpoint", scopedEndpoints)}
          <FormField label="Port">
            <Input
              type="number"
              min={1}
              max={65535}
              value={get("port")}
              onChange={(e) => update("port", e.target.value)}
            />
          </FormField>
          {select(
            "type",
            "Monitor type",
            checkTypes.map((type) => ({
              id: type,
              name: typeName(type),
            })),
          )}
          {select("checkId", "Monitor", scopedChecks.some(({ id }) => id === get("checkId")) || !get("checkId") ? scopedChecks :
            [{ id: get("checkId"), name: data.results.find((row) => row.checkId === get("checkId"))?.check || "Selected monitor" }, ...scopedChecks])}
          {select("executionSource", "Execution source", [{ id: "Core", name: "Core" }, { id: "Agent", name: "Agent" }])}
          <FormField label="Order">
            <Select
              value={get("sort") || "newest"}
              onChange={(e) => update("sort", e.target.value)}
            >
              <option value="newest">Newest first</option>
              <option value="oldest">Oldest first</option>
            </Select>
          </FormField>
          <FormField label="Check outcome">
            <Select value={get("outcome")} onChange={event=>update("outcome",event.target.value)}>
              <option value="">Any outcome</option>
              {["Passed","Failed","Unknown","Blocked","NotExecuted"].map(value=>
                <option value={value} key={value}>{resolveStatus("evidence",value).label}</option>)}
            </Select>
          </FormField>
        </FilterBar>
        {chips.length || range.type !== "all" ? (
          <div
            className="flex flex-wrap items-center gap-2 text-xs"
            aria-label="Active filters"
          >
            {chips.map(([key, label, value]) => (
              <FilterChip
                key={key}
                label={label}
                value={value}
                onRemove={() => update(key, "")}
              />
            ))}
            <Button size="sm" variant="ghost" onClick={clearAll}>
              Clear all
            </Button>
          </div>
        ) : null}
        {loading && loadedScope !== requestScope ? (
          <>
            <TableSkeleton />
            <div className="sr-only" role="status">
              Loading health results
            </div>
          </>
        ) : error ? (
          <Alert tone="danger" title={error || "Unable to load health results"}>
            <Button size="sm" onClick={() => setRetry((value) => value + 1)}>
              Retry
            </Button>
          </Alert>
        ) : !data.results.length ? (
          <EmptyState
            title="No health results found"
            description={
              params.size
                ? "Try changing the selected filters or date range."
                : "No health checks have produced results yet. Run a Health Check or wait for scheduled execution."
            }
          />
        ) : (
          <>
            <CheckOutcomeSummary results={data.results} />
            <div className="hidden min-w-0 md:block">
              <Table
                aria-label="Health result history"
                className="health-results-table"
              >
                <colgroup>
                  <col className="health-col-timestamp" />
                  <col className="health-col-target" />
                  <col className="health-col-check" />
                  <col className="health-col-result" />
                  <col className="health-col-duration" />
                  <col className="health-col-action" />
                </colgroup>
                <TableHeader>
                  <TableRow>
                    <TableHead>{zone === "utc" ? "Timestamp (UTC)" : "Timestamp"}</TableHead>
                    <TableHead>Monitor / Target</TableHead>
                    <TableHead>Source</TableHead>
                    <TableHead>Result</TableHead>
                    <TableHead numeric>Duration</TableHead>
                    <TableHead>
                      <span className="sr-only">Open details</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {data.results.map((result) => (
                    <TableRow key={result.id}>
                      <TableCell>
                        <div className="font-medium">
                          {formatDateTime(result.timestamp, displayZone, true)}
                        </div>
                        {relativeTime(result.timestamp) ? (
                          <div className="text-xs text-[var(--text-muted)]">
                            {relativeTime(result.timestamp)}
                          </div>
                        ) : null}
                      </TableCell>
                      <TableCell>
                        <div className="font-medium">{result.check}</div>
                        <TargetSummary result={result} />
                      </TableCell>
                      <TableCell>{result.executionSource || diagnosticFromMetadata(result.metadata)?.executionSource.type || "—"}</TableCell>
                      <TableCell>
                        <HealthExecutionStatus result={result} />
                      </TableCell>
                      <TableCell numeric>
                        <span
                          className={
                            result.latencyMs == null
                              ? "text-[var(--text-muted)]"
                              : undefined
                          }
                          title={
                            result.latencyMs == null
                              ? "Duration not recorded"
                              : undefined
                          }
                        >
                          {duration(result.latencyMs)}
                          {result.latencyMs == null ? (
                            <span className="sr-only">Not recorded</span>
                          ) : null}
                        </span>
                      </TableCell>
                      <TableCell>
                        <IconButton
                          label="View health result details"
                          title="View details"
                          variant="ghost"
                          onClick={() => setSelection(result)}
                        >
                          <ArrowRight size={15} />
                        </IconButton>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <div className="md:hidden">
              <ResourceList label="Health result history">
                {data.results.map((result) => (
                  <ResourceRow
                    key={result.id}
                    title={
                      <Button
                        variant="link"
                        onClick={() => setSelection(result)}
                      >
                        {result.check}
                      </Button>
                    }
                    description={
                      <>
                        <span className="font-medium">
                          {formatDateTime(result.timestamp, displayZone, true)}
                        </span>
                        {relativeTime(result.timestamp) ? (
                          <span className="text-[var(--text-muted)]">
                            {relativeTime(result.timestamp)}
                          </span>
                        ) : null}
                        <TargetSummary result={result} />
                        <span>
                          {[typeName(result.type), result.executionSource || diagnosticFromMetadata(result.metadata)?.executionSource.type].filter(Boolean).join(" · ")}
                        </span>
                        <span
                          className={
                            result.latencyMs == null
                              ? "text-[var(--text-muted)]"
                              : undefined
                          }
                          title={
                            result.latencyMs == null
                              ? "Duration not recorded"
                              : undefined
                          }
                        >
                          {duration(result.latencyMs)}
                          {result.latencyMs == null ? (
                            <span className="sr-only">Not recorded</span>
                          ) : null}
                        </span>
                      </>
                    }
                    status={
                      <HealthExecutionStatus result={result} />
                    }
                    action={
                      <IconButton
                        label="View health result details"
                        title="View details"
                        variant="ghost"
                        onClick={() => setSelection(result)}
                      >
                        <ArrowRight size={15} />
                      </IconButton>
                    }
                  />
                ))}
              </ResourceList>
            </div>
          </>
        )}
        <Pagination
          mode="cursor"
          page={Math.floor(token / size) + 1}
          range={`${first}–${last}${hasNext ? "+" : ""}`}
          canPrevious={!!token}
          canNext={hasNext}
          disabled={loading}
          pageSizeControl={
            <label className="flex items-center gap-2 whitespace-nowrap text-xs text-[var(--text-muted)]">
              Rows per page
              <Select
                aria-label="Rows per page"
                value={String(size)}
                onChange={(e) => update("pageSize", e.target.value)}
                className="w-[76px]"
              >
                <option value="25">25</option>
                <option value="50">50</option>
                <option value="100">100</option>
              </Select>
            </label>
          }
          onPrevious={() => {
            const next = new URLSearchParams(search);
            const previous = Math.max(0, token - size);
            if (previous) next.set("pageToken", String(previous));
            else next.delete("pageToken");
            go(next);
          }}
          onNext={() => {
            const next = new URLSearchParams(search);
            next.set("pageToken", data.nextPageToken);
            go(next);
          }}
        />
      </div>
      <ResultDetail
        result={selection}
        displayZone={displayZone}
        onClose={() => setSelection(undefined)}
        onService={props.onService}
        onInstance={props.onInstance}
        onCheck={props.onCheck}
      />
    </div>
  );
}

function TableSkeleton() {
  return (
    <div
      className="health-results-skeleton"
      aria-label="Loading health results"
    >
      <div className="health-results-skeleton-head">
        <Skeleton className="h-4 w-24" />
        <Skeleton className="h-4 w-32" />
      </div>
      {[1, 2, 3, 4, 5].map((row) => (
        <div className="health-results-skeleton-row" key={row}>
          <Skeleton className="h-4 w-28" />
          <Skeleton className="h-4 w-40" />
          <Skeleton className="h-4 w-20" />
          <Skeleton className="h-4 w-16" />
        </div>
      ))}
    </div>
  );
}


function CheckOutcomeSummary({results}:{results:HealthResultRecord[]}){
  const counts=new Map<string,number>();
  for(const result of results){
    const evidence=diagnosticFromMetadata(result.metadata)?.evidence;
    if(evidence)counts.set(evidence.checkOutcome,1+(counts.get(evidence.checkOutcome)??0));
  }
  if(!counts.size)return null;
  const options=[
    ["Passed","var(--success-indicator)"],["Failed","var(--danger-indicator)"],
    ["Unknown","var(--text-muted)"],["Blocked","var(--warning-indicator)"],["NotExecuted","var(--border)"],
  ];
  const measured=[...counts.values()].reduce((sum,count)=>sum+count,0);
  return <section aria-label="Check outcomes on this page" className="health-outcomes">
    <span>Check outcomes on this page</span>
    <div aria-hidden="true" className="health-outcomes-bar">
      {options.filter(([status])=>counts.has(status)).map(([status,color])=>
        <span key={status} style={{backgroundColor:color,flex:counts.get(status)}}/>)}
    </div>
    <ul>{options.map(([status])=><li key={status}><StatusIndicator domain="evidence" status={status}/> {counts.get(status)??0}</li>)}
      {measured<results.length&&<li>Evidence unavailable {"\u00b7"} {results.length-measured}</li>}</ul>
  </section>;
}
