import { Plus } from "lucide-react";
import { useEffect, useState } from "react";
import type {
  HealthCheck,
  HealthCheckRecord,
  HealthStateView,
  ServiceInstance,
  Service,
  ServiceDeployment,
  Environment,
  Endpoint,
} from "../api";
import { getHealthCheck, listHealthResults, queryHealthChecks } from "../api";
import { healthOverviewRows } from "../lib/health-overview";
import { formatTimestamp, pluralize } from "../utils/format";
import { HealthCheckDialog } from "../components/HealthCheckForm";
import { DiagnosticStatus, HealthExecutionStatus } from "../components/HealthDiagnostics";
import { ServiceIdentity } from "../components/ServiceCategoryIcon";
import { ServiceIdentityPicker } from "../components/ServiceCategoryPicker";
import {
  ActionMenu,
  Alert,
  Button,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogBody,
  Select,
  SearchInput,
  FormField,
  FilterBar,
  ContextualAction,
  StatGroup,
  Stat,
  Tabs,
  TabsList,
  TabsTrigger,
  TabsContent,
  ResourceList,
  ResourceRow,
  StatusIndicator,
  HealthStatus,
  resolveStatus,
  EmptyState,
  Pagination,
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
  Workspace,
  Skeleton,
  Drawer,
  DrawerContent,
  DefinitionList,
  Section,
  Inline,
} from "../components/ui";

type Props = {
  view?: "overview" | "checks";
  onViewChange?: (view: "overview" | "checks") => void;
  instances: ServiceInstance[];
  healthStates: HealthStateView[];
  healthChecks: HealthCheck[];
  endpoints: Endpoint[];
  services: Service[];
  environments: Environment[];
  deployments: ServiceDeployment[];
  selectedEnvironmentId: string;
  error: string;
  loading?: boolean;
  healthStatusFilter: string;
  setHealthStatusFilter: (value: string) => void;
  onRun: (id: string) => Promise<void>;
  onDelete: (check: HealthCheck) => void;
  onSaved: () => Promise<void>;
  onResults: (checkId?: string) => void;
  onServiceHealth: (serviceId: string, environmentId: string) => void;
  onInstanceResults: (
    instanceId: string,
    serviceId: string,
    environmentId: string,
  ) => void;
};
function typeName(value: string) {
  return value.replace("HEALTH_CHECK_TYPE_", "");
}
function targetLabel(item: HealthCheckRecord) {
  if (item.targetSource === "direct") {
    const host = item.port && item.address.includes(":") ? `[${item.address}]` : item.address;
    return `${host}${item.port ? `:${item.port}` : ""}${item.path || ""}`;
  }
  return `${item.service} · ${item.environment} · ${item.instance} · ${item.endpoint} :${item.port}`;
}

export function HealthWorkspace(props: Props) {
  const [localView, setLocalView] = useState<"overview" | "checks">(
    new URLSearchParams(window.location.search).has("serviceId")
      ? "checks"
      : "overview",
  );
  const tab = props.view ?? localView;
  const [editor, setEditor] = useState<HealthCheck | "new">();
  const [editorInstance, setEditorInstance] = useState<string>();
  const [service, setService] = useState("");
  const [environment, setEnvironment] = useState("");
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(25);
  const [resultFilter, setResultFilter] = useState("");
  const [enabledFilter, setEnabledFilter] = useState("");
  const [targetSource, setTargetSource] = useState("");
  const [catalog, setCatalog] = useState<{
    items: HealthCheckRecord[];
    total: number;
    page: number;
    pageSize: number;
  }>({ items: [], total: 0, page: 1, pageSize: 25 });
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [catalogError, setCatalogError] = useState("");
  const [standaloneCount, setStandaloneCount] = useState(0);
  const [selected, setSelected] = useState<HealthCheckRecord>();
  const [running, setRunning] = useState("");
  const [runError, setRunError] = useState("");
  const scopedFilters = new URLSearchParams(window.location.search);
  const scopedService = scopedFilters.get("serviceId") || "";
  const scopedInstance = scopedFilters.get("instanceId") || "";
  const scopedEndpoint = scopedFilters.get("endpointId") || "";
  useEffect(() => {
    setService(scopedService);
    setEnvironment("");
    setPage(1);
  }, [scopedService, props.selectedEnvironmentId]);
  useEffect(() => {
    if (tab === "overview" && (targetSource === "registered" || service)) return;
    const controller = new AbortController();
    const params = new URLSearchParams();
    if (search.trim()) params.set("search", search.trim());
    if (service) params.set("serviceId", service);
    if (tab === "checks" && scopedInstance) params.set("instanceId", scopedInstance);
    if (tab === "checks" && scopedEndpoint) params.set("endpointId", scopedEndpoint);
    const environmentId = props.selectedEnvironmentId || environment;
    if (environmentId) params.set("environmentId", environmentId);
    if (enabledFilter) params.set("enabled", enabledFilter);
    if (resultFilter) params.set("latestStatus", resultFilter);
    if (tab === "overview") {
      params.set("targetSource", "direct");
      if (props.healthStatusFilter === "disabled") params.set("enabled", "false");
      else if (props.healthStatusFilter !== "all") params.set("latestStatus", props.healthStatusFilter);
    } else if (targetSource) {
      params.set("targetSource", targetSource);
    }
    params.set("page", String(tab === "overview" ? 1 : page));
    params.set("pageSize", String(tab === "overview" ? 25 : pageSize));
    setCatalogLoading(true);
    setCatalogError("");
    queryHealthChecks(params, controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) {
          setCatalog({ ...value, items: value.items ?? [] });
          if (tab === "overview") setStandaloneCount(value.total);
        }
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setCatalogError(
            error instanceof Error
              ? error.message
              : "Health checks unavailable",
          );
      })
      .finally(() => {
        if (!controller.signal.aborted) setCatalogLoading(false);
      });
    return () => controller.abort();
  }, [
    tab,
    search,
    service,
    environment,
    props.selectedEnvironmentId,
    enabledFilter,
    resultFilter,
    targetSource,
    page,
    pageSize,
    scopedInstance,
    scopedEndpoint,
    props.healthChecks,
    props.healthStatusFilter,
  ]);
  const allRows = healthOverviewRows(props);
  const scope = allRows.filter(
    (row) =>
      (!service || row.service?.id === service) &&
      (!props.selectedEnvironmentId ||
        row.environment?.id === props.selectedEnvironmentId) &&
      [
        row.instance.name,
        row.instance.address,
        row.service?.displayName,
        row.service?.name,
        row.environment?.name,
      ]
        .join(" ")
        .toLowerCase()
        .includes(search.trim().toLowerCase()),
  );
  const targets = scope.filter(
    (row) =>
      props.healthStatusFilter === "all" ||
      row.status === props.healthStatusFilter,
  );
  const showDirectOverview = targetSource !== "registered" && !service;
  const directOverview = showDirectOverview ? catalog.items.filter((item) => item.targetSource === "direct") : [];
  const overviewPageCount = Math.max(1, Math.ceil(targets.length / 25));
  const visibleOverview = targets.slice((page - 1) * 25, page * 25);
  const configure = (instanceId?: string) => {
    setEditorInstance(instanceId);
    setEditor("new");
  };
  async function run(id: string) {
    setRunning(id);
    setRunError("");
    try {
      await props.onRun(id);
      setSelected(undefined);
    } catch (error) {
      setRunError(
        error instanceof Error ? error.message : "Check could not run.",
      );
    } finally {
      setRunning("");
    }
  }
  async function openEdit(item: HealthCheckRecord) {
    try {
      const check = props.healthChecks.find((value) => value.id === item.id) ?? await getHealthCheck(item.id);
      setSelected(undefined);
      setEditor(check);
    } catch (error) {
      setRunError(error instanceof Error ? error.message : "Health check is unavailable.");
    }
  }
  function openChecks() {
    const next = new URLSearchParams(window.location.search);
    if (service) next.set("serviceId", service);
    else next.delete("serviceId");
    window.history.pushState(
      {},
      "",
      `/health/checks${next.size ? `?${next}` : ""}`,
    );
  }
  const instanceLink = (row: (typeof allRows)[number]) => (
    <Button
      variant="link"
      className="max-w-full whitespace-normal break-all text-left"
      disabled={!row.service}
      onClick={() =>
        row.service &&
        props.onServiceHealth(row.service.id, row.environment?.id || "")
      }
    >
      {row.instance.name}
    </Button>
  );
  const overviewActions = (row: (typeof allRows)[number]) => (
    <ActionMenu
      label={`Actions for ${row.instance.name}`}
      items={[
        {
          label: "View service health",
          disabled: !row.service,
          onSelect: () =>
            row.service &&
            props.onServiceHealth(row.service.id, row.environment?.id || ""),
        },
        {
          label: "View results",
          onSelect: () =>
            props.onInstanceResults(
              row.instance.id,
              row.service?.id || "",
              row.environment?.id || "",
            ),
        },
        ...(row.checks.length
          ? row.enabledChecks.length === 1
            ? [
                {
                  label: "Run check",
                  disabled: !!running || !row.instance.enabled,
                  onSelect: () => void run(row.enabledChecks[0].id),
                },
              ]
            : []
          : [
              {
                label: "Configure monitoring",
                onSelect: () => configure(row.instance.id),
              },
            ]),
      ]}
    />
  );
  return (
    <div className="grid min-w-0 gap-4">
      <ContextualAction label="Create health check" icon={Plus} onClick={() => configure()} />
      <Tabs
        value={tab}
        onValueChange={(value) => {
          const nextView = value === "checks" ? "checks" : "overview";
          setLocalView(nextView);
          props.onViewChange?.(nextView);
          if (nextView === "checks") openChecks();
        }}
      >
        <div className="flex flex-wrap items-center gap-1">
          <TabsList aria-label="Health views">
            <TabsTrigger value="overview">Overview</TabsTrigger>
            <TabsTrigger value="checks">Checks</TabsTrigger>
          </TabsList>
          <Button variant="ghost" onClick={() => props.onResults()}>
            Results
          </Button>
        </div>
        <TabsContent value="overview">
          {props.error || runError ? (
            <Alert tone="danger" title="Health data unavailable">
              {props.error || runError}
            </Alert>
          ) : null}
          <Workspace>
            <div className="p-3">
              <StatGroup label="Global health" columns={5}>
                <Stat label="Instances" value={scope.length} />
                <Stat
                  label="Healthy"
                  value={scope.filter((row) => row.status === "healthy").length}
                />
                <Stat
                  label="Unhealthy"
                  value={
                    scope.filter((row) => row.status === "unhealthy").length
                  }
                />
                <Stat
                  label="Degraded"
                  value={
                    scope.filter((row) => row.status === "degraded").length
                  }
                />
                <Stat
                  label="Unknown"
                  value={scope.filter((row) => row.status === "unknown").length}
                />
                <Stat
                  label="Disabled"
                  value={
                    scope.filter((row) => row.status === "disabled").length
                  }
                />
                <Stat
                  label="Checks"
                  value={scope.reduce(
                    (total, row) => total + row.checks.length,
                    showDirectOverview ? standaloneCount : 0,
                  )}
                />
                <Stat label="Standalone checks" value={showDirectOverview ? standaloneCount : 0} />
              </StatGroup>
            </div>
            <FilterBar compact>
              <FormField label="Target source">
                <Select value={targetSource} onChange={(event) => {
                  setTargetSource(event.target.value);
                  if (event.target.value === "direct") setService("");
                  setPage(1);
                }}>
                  <option value="">All checks</option>
                  <option value="registered">Registered</option>
                  <option value="direct">Standalone</option>
                </Select>
              </FormField>
              <FormField label="Status">
                <Select
                  value={props.healthStatusFilter}
                  onChange={(e) => {
                    props.setHealthStatusFilter(e.target.value);
                    setPage(1);
                  }}
                >
                  {[
                    "all",
                    "healthy",
                    "degraded",
                    "unhealthy",
                    "unknown",
                    "disabled",
                  ].map((s) => (
                    <option key={s} value={s}>
                      {s === "all"
                        ? "All statuses"
                        : s.charAt(0).toUpperCase() + s.slice(1)}
                    </option>
                  ))}
                </Select>
              </FormField>
              {targetSource !== "direct" && <FormField label="Service">
                <ServiceIdentityPicker services={props.services} value={service}
                  onChange={(id) => {
                    setService(id);
                    setPage(1);
                  }}
                />
              </FormField>}
              <FormField label="Search">
                <SearchInput
                  value={search}
                  placeholder="Search checks and targets"
                  onChange={(e) => {
                    setSearch(e.target.value);
                    setPage(1);
                  }}
                />
              </FormField>
            </FilterBar>
            {targetSource === "direct" ? null : props.loading ? (
              <Skeleton className="m-3 h-20" />
            ) : !visibleOverview.length ? (
              <EmptyState
                title="No health targets"
                description={
                  allRows.length
                    ? "No instances match the selected filters."
                    : "No registered instances are available in this scope."
                }
                action={
                  allRows.length ? (
                    <Button
                      variant="ghost"
                      onClick={() => {
                        setService("");
                        setEnvironment("");
                        setSearch("");
                        props.setHealthStatusFilter("all");
                        setPage(1);
                      }}
                    >
                      Reset filters
                    </Button>
                  ) : undefined
                }
              />
            ) : (
              <>
                <div className="hidden lg:block">
                  <Table aria-label="Instance health">
                    <TableHeader>
                      <TableRow>
                        <TableHead>Instance / Address</TableHead>
                        <TableHead>Service</TableHead>
                        <TableHead>Environment</TableHead>
                        <TableHead>Monitoring</TableHead>
                        <TableHead>Status</TableHead>
                        <TableHead>
                          <span className="sr-only">Actions</span>
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {visibleOverview.map((row) => (
                        <TableRow key={row.instance.id}>
                          <TableCell>
                            {instanceLink(row)}
                            <div className="break-all text-xs text-[var(--text-muted)]">
                              {row.instance.address}
                            </div>
                          </TableCell>
                          <TableCell>
                            <ServiceIdentity service={row.service} fallback="Service unavailable" />
                          </TableCell>
                          <TableCell>
                            {row.environment?.name || "Environment unavailable"}
                          </TableCell>
                          <TableCell>
                            <span>
                              {pluralize(row.checks.length, "health check")}
                            </span>
                            <div className="text-xs text-[var(--text-muted)]">
                              {row.reason}
                            </div>
                          </TableCell>
                          <TableCell>
                            <HealthStatus status={row.status} />
                          </TableCell>
                          <TableCell>{overviewActions(row)}</TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
                <div className="lg:hidden">
                  <ResourceList label="Instance health">
                    {visibleOverview.map((row) => (
                      <ResourceRow
                        key={row.instance.id}
                        title={instanceLink(row)}
                        description={
                          <>
                            <span>
                              <ServiceIdentity service={row.service} fallback="Service unavailable" />{" "}
                              ·{" "}
                              {row.environment?.name ||
                                "Environment unavailable"}
                            </span>
                            <span className="break-all">
                              {row.instance.address}
                            </span>
                            <span>
                              {pluralize(row.checks.length, "health check")} ·{" "}
                              {row.reason}
                            </span>
                          </>
                        }
                        status={<HealthStatus status={row.status} />}
                        action={overviewActions(row)}
                      />
                    ))}
                  </ResourceList>
                </div>
              </>
            )}
            {targetSource !== "direct" && targets.length > 25 ? (
              <Pagination
                page={Math.min(page, overviewPageCount)}
                pageCount={overviewPageCount}
                onPageChange={setPage}
              />
            ) : null}
            {showDirectOverview && (targetSource === "direct" || directOverview.length > 0) && (
              <div className="border-t p-3">
                <div className="flex items-center justify-between gap-2">
                  <h2 className="text-sm font-semibold">Standalone checks</h2>
                  <Button variant="ghost" onClick={() => {
                    setTargetSource("direct");
                    setLocalView("checks");
                    props.onViewChange?.("checks");
                    openChecks();
                  }}>View all checks</Button>
                </div>
                {catalogError && <Alert tone="danger" title="Health checks unavailable">{catalogError}</Alert>}
                {catalogLoading && directOverview.length === 0 && <Skeleton className="h-12" />}
                {!catalogLoading && !catalogError && directOverview.length === 0 && <EmptyState title="No standalone checks" description="No direct targets match the current filters." />}
                <ResourceList label="Standalone checks">
                  {directOverview.map((item) => (
                    <ResourceRow
                      key={item.id}
                      title={<Button variant="link" onClick={() => void openEdit(item)}>{item.name}</Button>}
                      description={`${targetLabel(item)} · ${typeName(item.type)} · ${item.executionSource ?? "Core"}`}
                      status={<LatestCheckStatus item={item} />}
                      action={<ActionMenu label={`Actions for ${item.name}`} items={[
                        { label: "Run check", disabled: !item.enabled || !!running, onSelect: () => void run(item.id) },
                        { label: "View results", onSelect: () => props.onResults(item.id) },
                        { label: "Edit", onSelect: () => void openEdit(item) },
                      ]} />}
                    />
                  ))}
                </ResourceList>
              </div>
            )}
          </Workspace>
        </TabsContent>
        <TabsContent value="checks">
          <CheckCatalog
            items={catalog.items}
            total={catalog.total}
            page={page}
            pageSize={pageSize}
            loading={catalogLoading}
            error={catalogError}
            search={search}
            service={service}
            environment={environment}
            scopedEnvironment={props.selectedEnvironmentId}
            enabled={enabledFilter}
            result={resultFilter}
            targetSource={targetSource}
            services={props.services}
            environments={props.environments}
            selected={selected}
            running={running}
            onSearch={(value) => {
              setSearch(value);
              setPage(1);
            }}
            onService={(value) => {
              setService(value);
              setPage(1);
            }}
            onEnvironment={(value) => {
              setEnvironment(value);
              setPage(1);
            }}
            onEnabled={(value) => {
              setEnabledFilter(value);
              setPage(1);
            }}
            onResult={(value) => {
              setResultFilter(value);
              setPage(1);
            }}
            onTargetSource={(value) => {
              setTargetSource(value);
              if (value === "direct") setService("");
              setPage(1);
            }}
            onPage={setPage}
            onPageSize={(value) => {
              setPageSize(value);
              setPage(1);
            }}
            onSelect={setSelected}
            onRun={run}
            onEdit={openEdit}
            onDelete={props.onDelete}
            onResults={props.onResults}
          />
        </TabsContent>
      </Tabs>
      {editor ? (
            <HealthCheckDialog
              key={
                editor === "new"
                  ? `new-${editorInstance || "global"}`
                  : editor.id
              }
              instances={props.instances}
              endpoints={props.endpoints}
              services={props.services}
              environments={props.environments}
              deployments={props.deployments}
              serviceId={
                editorInstance
                  ? allRows.find((row) => row.instance.id === editorInstance)
                      ?.service?.id
                  : scopedService || undefined
              }
              instanceId={editorInstance}
              environmentId={
                editorInstance
                  ? allRows.find((row) => row.instance.id === editorInstance)
                      ?.environment?.id
                  : environment || props.selectedEnvironmentId
              }
              check={editor === "new" ? undefined : editor}
              onSaved={async () => {
                setEditor(undefined);
                await props.onSaved();
              }}
              onCancel={() => setEditor(undefined)}
            />
      ) : null}
    </div>
  );
}

function LatestCheckStatus({ item }: { item: HealthCheckRecord }) {
  if (item.targetSource === "direct") {
    return <HealthStatus status={item.enabled ? item.latestStatus : "disabled"} />;
  }
  if (item.latestEvidence && item.latestEvidence.verificationObjective !== "Legacy")
    return <StatusIndicator domain="evidence" status={item.latestEvidence.checkOutcome} />;
  if (item.latestReasonCode && item.latestStatus !== "healthy" && item.latestStatus !== "degraded") {
    return <DiagnosticStatus diagnostic={{ reasonCode: item.latestReasonCode, executionStatus: item.latestStatus === "unknown" ? "Unknown" : "Failed", message: item.latestError }} />;
  }
  return <StatusIndicator domain="execution" status={item.latestStatus} />;
}

function CheckCatalog(props: {
  items: HealthCheckRecord[];
  total: number;
  page: number;
  pageSize: number;
  loading: boolean;
  error: string;
  search: string;
  service: string;
  environment: string;
  scopedEnvironment: string;
  enabled: string;
  result: string;
  targetSource: string;
  services: Service[];
  environments: Environment[];
  selected?: HealthCheckRecord;
  running: string;
  onSearch: (value: string) => void;
  onService: (value: string) => void;
  onEnvironment: (value: string) => void;
  onEnabled: (value: string) => void;
  onResult: (value: string) => void;
  onTargetSource: (value: string) => void;
  onPage: (value: number) => void;
  onPageSize: (value: number) => void;
  onSelect: (value?: HealthCheckRecord) => void;
  onRun: (id: string) => Promise<void>;
  onEdit: (item: HealthCheckRecord) => void;
  onDelete: (check: HealthCheck) => void;
  onResults: (id?: string) => void;
}) {
  const pageCount = Math.max(1, Math.ceil(props.total / props.pageSize));
  const first = props.total ? (props.page - 1) * props.pageSize + 1 : 0;
  const last = Math.min(props.total, props.page * props.pageSize);
  const itemActions = (item: HealthCheckRecord) => (
    <ActionMenu
      label={`Actions for ${item.name}`}
      items={[
        { label: "View details", onSelect: () => props.onSelect(item) },
        {
          label: "Run check",
          disabled: !!props.running,
          onSelect: () => void props.onRun(item.id),
        },
        { label: "Edit", onSelect: () => props.onEdit(item) },
        {
          label: item.enabled ? "Disable" : "Enable",
          onSelect: () => props.onEdit(item),
        },
        { label: "Delete", onSelect: () => props.onDelete(item) },
      ]}
    />
  );
  return (
    <Workspace>
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--border)] px-4 py-3">
        <div>
          <h2 className="m-0 text-sm font-semibold">
            Health checks{" "}
            <span className="font-normal text-[var(--text-muted)]">
              {props.total} checks
            </span>
          </h2>
          {props.service ? (
            <p className="m-0 mt-1 text-xs text-[var(--text-muted)]">
              Filtered by:{" "}
              {props.services.find((s) => s.id === props.service)
                ?.displayName || "Service"}
            </p>
          ) : null}
        </div>
      </div>
      <FilterBar
        collapseAfter={4}
        activeAdvanced={
          [props.environment, props.result].filter(Boolean).length
        }
      >
        <FormField label="Search">
          <SearchInput
            value={props.search}
            placeholder="Search checks, targets, address"
            onChange={(e) => props.onSearch(e.target.value)}
          />
        </FormField>
        <FormField label="Status">
          <Select
            value={props.enabled}
            onChange={(e) => props.onEnabled(e.target.value)}
          >
            <option value="">All statuses</option>
            <option value="true">Enabled</option>
            <option value="false">Disabled</option>
          </Select>
        </FormField>
        <FormField label="Result">
          <Select
            value={props.result}
            onChange={(e) => props.onResult(e.target.value)}
          >
            <option value="">All results</option>
            {["healthy", "unhealthy", "degraded", "unknown"].map((value) => (
              <option key={value} value={value}>
                {resolveStatus("execution", value).label}
              </option>
            ))}
          </Select>
        </FormField>
        <FormField label="Target source">
          <Select value={props.targetSource} onChange={(e) => props.onTargetSource(e.target.value)}>
            <option value="">All checks</option>
            <option value="registered">Registered</option>
            <option value="direct">Standalone</option>
          </Select>
        </FormField>
        {props.targetSource !== "direct" && (
          <FormField label="Service">
            <ServiceIdentityPicker services={props.services} value={props.service} onChange={props.onService} />
          </FormField>
        )}
        {!props.scopedEnvironment ? (
          <FormField label="Environment">
            <Select
              value={props.environment}
              onChange={(e) => props.onEnvironment(e.target.value)}
            >
              <option value="">All environments</option>
              {props.environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
          </FormField>
        ) : null}
      </FilterBar>
      {props.error ? (
        <Alert tone="danger" title="Health checks unavailable">
          {props.error}
        </Alert>
      ) : null}
      {props.loading ? (
        <div className="grid gap-px px-4 py-2">
          {[1, 2, 3, 4, 5].map((row) => (
            <Skeleton key={row} className="h-12" />
          ))}
        </div>
      ) : !props.items.length ? (
        <EmptyState
          title={
            props.total
              ? "No health checks found"
              : "No health checks configured"
          }
          description={
            props.total
              ? "Try changing the selected filters."
              : "Create a Health Check to monitor a Service Instance or Endpoint."
          }
        />
      ) : (
        <>
          <div className="hidden min-w-0 lg:block">
            <Table aria-label="Health check catalog">
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Target</TableHead>
                  <TableHead>Interval</TableHead>
                  <TableHead>Last result</TableHead>
                  <TableHead>Last run</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {props.items.map((item) => (
                  <TableRow key={item.id}>
                    <TableCell>
                      <Button
                        variant="link"
                        className="text-left"
                        onClick={() => props.onSelect(item)}
                      >
                        {item.name}
                      </Button>
                      <div className="text-xs text-[var(--text-muted)]">
                        {[typeName(item.type), item.targetSource === "direct" ? "Standalone" : "", item.executionSource].filter(Boolean).join(" · ")}
                      </div>
                    </TableCell>
                    <TableCell>{targetLabel(item)}</TableCell>
                    <TableCell>{item.intervalSeconds}s</TableCell>
                    <TableCell>
                      <LatestCheckStatus item={item} />
                    </TableCell>
                    <TableCell>
                      {item.latestResultAt
                        ? formatTimestamp(item.latestResultAt)
                        : "Not run"}
                    </TableCell>
                    <TableCell>
                      <StatusIndicator domain="configuration"
                        status={item.enabled ? "enabled" : "disabled"}
                      />
                    </TableCell>
                    <TableCell>{itemActions(item)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          <div className="lg:hidden">
            <ResourceList label="Health check catalog">
              {props.items.map((item) => (
                <ResourceRow
                  key={item.id}
                  title={
                    <Button variant="link" onClick={() => props.onSelect(item)}>
                      {item.name}
                    </Button>
                  }
                  description={
                    <>
                      <span>{targetLabel(item)}</span>
                      <span>{[item.targetSource === "direct" ? "Standalone" : "Registered", item.executionSource].filter(Boolean).join(" · ")}</span>
                      <span>
                        {item.intervalSeconds}s ·{" "}
                        {item.latestResultAt
                          ? formatTimestamp(item.latestResultAt)
                          : "Not run"}
                      </span>
                      <span>Last result: <LatestCheckStatus item={item} /></span>
                    </>
                  }
                  status={
                    <StatusIndicator domain="configuration"
                      status={item.enabled ? "enabled" : "disabled"}
                    />
                  }
                  action={itemActions(item)}
                />
              ))}
            </ResourceList>
          </div>
        </>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-[var(--border)] px-4 py-2 text-xs text-[var(--text-muted)]">
        <span>
          {first}–{last} of {props.total}
        </span>
        <label className="flex items-center gap-2">
          Rows
          <Select
            value={String(props.pageSize)}
            onChange={(e) => props.onPageSize(Number(e.target.value))}
          >
            <option value="25">25</option>
            <option value="50">50</option>
            <option value="100">100</option>
          </Select>
        </label>
        <Pagination
          page={props.page}
          pageCount={pageCount}
          onPageChange={props.onPage}
        />
      </div>
      <CheckDetail
        item={props.selected}
        running={props.running}
        onClose={() => props.onSelect(undefined)}
        onRun={props.onRun}
        onEdit={props.onEdit}
        onDelete={props.onDelete}
        onResults={props.onResults}
      />
    </Workspace>
  );
}

function CheckDetail(props: {
  item?: HealthCheckRecord;
  running: string;
  onClose: () => void;
  onRun: (id: string) => Promise<void>;
  onEdit: (item: HealthCheckRecord) => void;
  onDelete: (check: HealthCheck) => void;
  onResults: (id?: string) => void;
}) {
  const item = props.item;
  const [recent, setRecent] = useState<
    Awaited<ReturnType<typeof listHealthResults>>
  >([]);
  const [recentLoading, setRecentLoading] = useState(false);
  useEffect(() => {
    if (!item) {
      setRecent([]);
      return;
    }
    let active = true;
    setRecentLoading(true);
    listHealthResults(item.id)
      .then((value) => {
        if (active) setRecent(value.slice(0, 5));
      })
      .catch(() => {
        if (active) setRecent([]);
      })
      .finally(() => {
        if (active) setRecentLoading(false);
      });
    return () => {
      active = false;
    };
  }, [item?.id]);
  if (!item) return null;
  return (
    <Drawer open onOpenChange={(open) => !open && props.onClose()}>
      <DrawerContent size="lg" density="compact">
        <DialogHeader>
          <div className="alauda-detail-dialog-heading">
            <div>
              <DialogTitle>{item.name}</DialogTitle>
              <DialogDescription>
                Health check configuration and latest execution.
              </DialogDescription>
              <p className="mt-1 text-xs text-[var(--text-muted)]">
                {typeName(item.type)} · every {item.intervalSeconds}s
              </p>
              <p className="mt-1 text-xs text-[var(--text-muted)]">
                {targetLabel(item)}
              </p>
            </div>
            <StatusIndicator domain="configuration" variant="badge"
              status={item.enabled ? "enabled" : "disabled"}
            />
          </div>
        </DialogHeader>
        <DialogBody>
          <div className="alauda-detail-stack">
            <Section title="Latest result" divider={false}>
              <Inline>
                <LatestCheckStatus item={item} />
                {item.latestResultAt ? (
                  <span className="text-xs text-[var(--text-muted)]">
                    {formatTimestamp(item.latestResultAt)}
                  </span>
                ) : (
                  <span className="text-xs text-[var(--text-muted)]">
                    Not run
                  </span>
                )}
              </Inline>
              {item.latestError ? (
                <p className="mt-2 text-sm text-[var(--danger)]">
                  {item.latestError}
                </p>
              ) : null}
            </Section>
            <Section title="Target">
              <DefinitionList>
                <dt>Service</dt>
                <dd>{item.service}</dd>
                <dt>Environment</dt>
                <dd>{item.environment}</dd>
                <dt>Instance</dt>
                <dd>{item.instance}</dd>
                <dt>Address</dt>
                <dd>{item.address}</dd>
                <dt>Endpoint</dt>
                <dd>{item.endpoint}</dd>
                <dt>kind / port</dt>
                <dd>
                  {item.kind || "Instance address"} :{item.port}
                </dd>
                <dt>Path</dt>
                <dd>{item.path || "Not specified"}</dd>
              </DefinitionList>
            </Section>
            <Section title="Configuration">
              <DefinitionList>
                <dt>Type</dt>
                <dd>{typeName(item.type)}</dd>
                <dt>Interval</dt>
                <dd>{item.intervalSeconds}s</dd>
                <dt>Timeout</dt>
                <dd>{item.timeoutSeconds}s</dd>
                <dt>Expected status</dt>
                <dd>{item.expectedStatus || "Not specified"}</dd>
              </DefinitionList>
            </Section>
            <Section
              title="Recent executions"
              action={
                <Button
                  size="sm"
                  variant="link"
                  onClick={() => props.onResults(item.id)}
                >
                  View all results
                </Button>
              }
            >
              {recentLoading ? (
                <Skeleton className="h-10" />
              ) : recent.length ? (
                <ResourceList label="Recent executions">
                  {recent.map((result) => (
                    <ResourceRow
                      key={result.id}
                      title={formatTimestamp(result.timestamp)}
                      description={
                        result.errorMessage ||
                        result.errorType ||
                        (result.latencyMs == null
                          ? "Duration not recorded"
                          : `${result.latencyMs} ms`)
                      }
                      status={
                        <HealthExecutionStatus result={result} />
                      }
                    />
                  ))}
                </ResourceList>
              ) : (
                <p className="text-xs text-[var(--text-muted)]">
                  No executions recorded.
                </p>
              )}
            </Section>
          </div>
        </DialogBody>
        <div className="flex flex-wrap justify-end gap-2 border-t border-[var(--border)] p-4">
          <Button
            disabled={!!props.running}
            onClick={() => void props.onRun(item.id)}
          >
            Run check
          </Button>
          <Button variant="secondary" onClick={() => props.onEdit(item)}>
            Edit
          </Button>
          <Button variant="ghost" onClick={() => props.onEdit(item)}>
            {item.enabled ? "Disable" : "Enable"}
          </Button>
          <Button variant="ghost" onClick={() => props.onDelete(item)}>
            Delete
          </Button>
        </div>
      </DrawerContent>
    </Drawer>
  );
}
