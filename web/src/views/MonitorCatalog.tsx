import { useState } from "react";
import { Activity } from "lucide-react";
import { listHealthProviders, queryHealthChecks } from "../api";
import { ServiceIdentityPicker } from "../components/ServiceCategoryPicker";
import {
  Alert,
  Button,
  EmptyState,
  FilterBar,
  FormField,
  HealthStatus,
  Pagination,
  SearchInput,
  SelectList,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Workspace,
  resolveStatus,
} from "../components/ui";
import { formatTimestamp } from "../utils/format";
import {
  MonitorActions,
  MonitorChoice,
  TypeIcon,
  currentState,
  monitorAddress,
  monitorStates,
  monitorType,
  useMonitorData,
  type MonitorOperations,
} from "./monitor-ui";
import type { HealthWorkspaceProps } from "./HealthWorkspace";

function timeSince(timestamp?: string) {
  if (!timestamp) return "Not run";
  const seconds = Math.floor((Date.now() - Date.parse(timestamp)) / 1_000);
  if (!Number.isFinite(seconds) || seconds < 0 || seconds >= 86_400)
    return formatTimestamp(timestamp);
  return seconds < 60
    ? "Just now"
    : seconds < 3_600
      ? Math.floor(seconds / 60) + " min ago"
      : Math.floor(seconds / 3_600) + " h ago";
}

const filterNames = [
  "search",
  "monitorStatus",
  "type",
  "targetSource",
  "executionSource",
  "serviceId",
  "enabled",
  "instanceId",
  "endpointId",
  "page",
  "pageSize",
];
export function MonitorCatalog({
  props,
  ops,
}: {
  props: HealthWorkspaceProps;
  ops: MonitorOperations;
}) {
  const [filterText, setFilters] = useState(() => window.location.search);
  const [retry, setRetry] = useState(0);
  const filters = new URLSearchParams(filterText);
  const value = (key: string) => filters.get(key) ?? "";
  const page = Number(value("page")) || 1;
  const query = new URLSearchParams();
  for (const key of filterNames) if (value(key)) query.set(key, value(key));
  if (props.selectedEnvironmentId)
    query.set("environmentId", props.selectedEnvironmentId);
  query.set("summary", "true");
  const result = useMonitorData(
    query.toString(),
    (signal) => queryHealthChecks(query, signal),
    props.refreshVersion + retry,
  );
  const providers = useMonitorData("providers", listHealthProviders, 0);
  const data = result.data;
  const summary = data?.summary;
  const total =
    summary &&
    monitorStates.reduce((sum, state) => sum + (summary[state] ?? 0), 0);
  const filtered = filterNames.some(
    (key) => key !== "page" && key !== "pageSize" && Boolean(value(key)),
  );
  function set(key: string, nextValue: string) {
    const next = new URLSearchParams(filterText);
    if (key !== "page") next.delete("page");
    if (nextValue) next.set(key, nextValue);
    else next.delete(key);
    if (key === "targetSource" && nextValue === "direct") {
      for (const field of ["serviceId", "instanceId", "endpointId"])
        next.delete(field);
    }
    if (key === "serviceId") {
      next.delete("instanceId");
      next.delete("endpointId");
    }
    window.history.replaceState(
      {},
      "",
      window.location.pathname + (next.size ? "?" + next : ""),
    );
    setFilters(next.toString());
  }
  const groups = new Map<string, { value: string; label: string }[]>();
  for (const provider of providers.data?.providers ?? []) {
    const entries = groups.get(provider.category) ?? [];
    entries.push({ value: provider.type, label: provider.name });
    groups.set(provider.category, entries);
  }
  const existing = new Set(
    [...props.healthChecks.map(({ type }) => type), value("type")].filter(
      Boolean,
    ),
  );
  for (const entries of groups.values())
    for (const entry of entries) existing.delete(entry.value);
  if (existing.size)
    groups.set(
      "Configured types",
      [...existing].map((type) => ({ value: type, label: monitorType(type) })),
    );
  return (
    <Workspace className="monitor-catalog">
      <div
        className="monitor-summary"
        aria-label="Monitor status summary"
        role="group"
      >
        <div>
          <span>Total monitors</span>
          <strong>{total ?? "—"}</strong>
        </div>
        {monitorStates.map((state) => (
          <button
            type="button"
            key={state}
            aria-pressed={value("monitorStatus") === state}
            onClick={() =>
              set(
                "monitorStatus",
                value("monitorStatus") === state ? "" : state,
              )
            }
          >
            <HealthStatus status={state} />
            <strong>{summary?.[state] ?? "—"}</strong>
          </button>
        ))}
      </div>
      <FilterBar
        compact
        persistentDisclosure
        collapseAfter={4}
        activeAdvanced={
          ["executionSource", "serviceId", "enabled"].filter((key) =>
            value(key),
          ).length
        }
      >
        <FormField label="Search">
          <SearchInput
            aria-label="Search monitors"
            placeholder="Search monitors"
            maxLength={128}
            value={value("search")}
            onChange={(event) => set("search", event.target.value)}
          />
        </FormField>
        <MonitorChoice
          label="Status"
          value={value("monitorStatus")}
          onChange={(next) => set("monitorStatus", next)}
          options={[
            ["", "All monitor states"],
            ...monitorStates.map((state): [string, string] => [
              state,
              resolveStatus("health", state).label,
            ]),
          ]}
        />
        <FormField label="Monitor type">
          <SelectList
            value={value("type")}
            onChange={(next) => set("type", next)}
            searchLabel="Search monitor types"
            placeholder="All types"
            groups={[
              {
                label: "Monitor types",
                options: [{ value: "", label: "All types" }],
              },
              ...[...groups].map(([label, options]) => ({ label, options })),
            ]}
          />
        </FormField>
        <MonitorChoice
          label="Association"
          value={value("targetSource")}
          onChange={(next) => set("targetSource", next)}
          options={[
            ["", "All associations"],
            ["registered", "Associated"],
            ["direct", "Standalone"],
          ]}
        />
        <MonitorChoice
          label="Execution source"
          value={value("executionSource")}
          onChange={(next) => set("executionSource", next)}
          options={[
            ["", "All sources"],
            ["Core", "Core"],
            ["Agent", "Agent"],
          ]}
        />
        {value("targetSource") !== "direct" && (
          <FormField label="Service">
            <ServiceIdentityPicker
              services={props.services}
              value={value("serviceId")}
              onChange={(next) => set("serviceId", next)}
            />
          </FormField>
        )}
        <MonitorChoice
          label="Configuration"
          value={value("enabled")}
          onChange={(next) => set("enabled", next)}
          options={[
            ["", "All configurations"],
            ["true", "Enabled"],
            ["false", "Disabled"],
          ]}
        />
      </FilterBar>
      {(value("instanceId") || value("endpointId")) && (
        <div className="px-4 py-2 text-sm">
          Filtered by {value("endpointId") ? "endpoint" : "instance"}{" "}
          <Button
            variant="link"
            onClick={() => set("serviceId", value("serviceId"))}
          >
            Clear target filter
          </Button>
        </div>
      )}
      {result.error ? (
        <Alert tone="danger" title="Monitors unavailable">
          {result.error}{" "}
          <Button variant="link" onClick={() => setRetry((count) => count + 1)}>
            Retry
          </Button>
        </Alert>
      ) : !data && result.loading ? (
        <div
          className="grid gap-2 p-4"
          role="status"
          aria-label="Loading monitors"
        >
          {[0, 1, 2].map((item) => (
            <Skeleton key={item} className="h-11" />
          ))}
        </div>
      ) : !data?.items.length ? (
        <EmptyState
          variant="section"
          icon={Activity}
          title={
            filtered ? "No matching monitors" : "No health checks configured"
          }
          description={
            filtered
              ? "Try changing the selected filters."
              : "Create a health check to monitor a registered service or an independent target."
          }
          action={
            page > 1 ? (
              <Button variant="secondary" onClick={() => set("page", "")}>
                Back to first page
              </Button>
            ) : undefined
          }
        />
      ) : (
        <div aria-busy={result.loading || undefined}>
          <Table aria-label="Monitors" className="monitor-table">
            <TableHeader>
              <TableRow>
                <TableHead>Monitor / Target</TableHead>
                <TableHead className="monitor-table-metadata">Type</TableHead>
                <TableHead className="monitor-table-metadata">
                  Environment
                </TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="monitor-table-metadata">Synchronization</TableHead>
                <TableHead className="monitor-table-metadata" numeric>
                  Latency
                </TableHead>
                <TableHead className="monitor-table-metadata">
                  Last check
                </TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.items.map((item) => (
                <TableRow key={item.id}>
                  <TableCell>
                    <div className="monitor-identity">
                      <TypeIcon type={item.type} />
                      <div>
                        <Button
                          className="monitor-name"
                          variant="link"
                          onClick={() => ops.open(item.id)}
                        >
                          {item.name}
                        </Button>
                        <div className="monitor-secondary monitor-address">
                          {monitorAddress(item)}
                        </div>
                        <small>
                          {item.targetSource === "direct"
                            ? "Standalone"
                            : ["Associated", item.service, item.instance]
                                .filter(Boolean)
                                .join(" · ")}
                        </small>
                        <div className="monitor-secondary monitor-mobile-metadata">
                          {[
                            monitorType(item.type),
                            item.executionSource,
                            item.executionSource === "Agent" ? item.synchronization : undefined,
                            item.environment,
                            timeSince(item.latestResultAt),
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                          {item.latestNetworkLatencyMs != null &&
                            " · " + item.latestNetworkLatencyMs + " ms"}
                        </div>
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className="monitor-table-metadata">
                    {monitorType(item.type)}
                    <div className="monitor-secondary">
                      {item.executionSource}
                    </div>
                  </TableCell>
                  <TableCell className="monitor-table-metadata">
                    {item.environment}
                  </TableCell>
                  <TableCell>
                    <HealthStatus status={currentState(item)} />
                  </TableCell>
                  <TableCell className="monitor-table-metadata">{item.executionSource === "Agent" ? item.synchronization ?? "Pending" : "—"}</TableCell>
                  <TableCell className="monitor-table-metadata" numeric>
                    {item.latestNetworkLatencyMs == null
                      ? "—"
                      : item.latestNetworkLatencyMs + " ms"}
                  </TableCell>
                  <TableCell className="monitor-table-metadata">
                    <time
                      dateTime={item.latestResultAt}
                      title={
                        item.latestResultAt &&
                        formatTimestamp(item.latestResultAt)
                      }
                    >
                      {timeSince(item.latestResultAt)}
                    </time>
                  </TableCell>
                  <TableCell>
                    <MonitorActions item={item} ops={ops} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          <Pagination
            mode="cursor"
            range={`${(data.page - 1) * data.pageSize + 1}–${Math.min(data.page * data.pageSize, data.total)} of ${data.total} monitors`}
            canPrevious={page > 1}
            canNext={page * data.pageSize < data.total}
            disabled={result.loading}
            onPrevious={() => set("page", String(page - 1))}
            onNext={() => set("page", String(page + 1))}
            pageSizeControl={
              <MonitorChoice
                label="Rows per page"
                value={value("pageSize") || "25"}
                onChange={(next) => set("pageSize", next)}
                options={[
                  ["25", "25"],
                  ["50", "50"],
                  ["100", "100"],
                ]}
              />
            }
          />
        </div>
      )}
    </Workspace>
  );
}
