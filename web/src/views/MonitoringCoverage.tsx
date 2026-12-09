import { useState } from "react";
import { Server } from "lucide-react";
import type { Environment, Service, ServiceInstance } from "../api";
import { InstanceEnvironmentTags } from "../components/InstanceEnvironments";
import { ServiceIdentity } from "../components/ServiceCategoryIcon";
import { ServiceIdentityPicker } from "../components/ServiceCategoryPicker";
import {
  ActionMenu,
  Alert,
  EmptyState,
  FilterBar,
  FormField,
  Pagination,
  SearchInput,
  Skeleton,
  Stat,
  StatGroup,
  StatusIndicator,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Workspace,
} from "../components/ui";
import { MonitorChoice } from "./monitor-ui";
import type { HealthWorkspaceProps } from "./HealthWorkspace";

const coverageStates = [
  "Not monitored",
  "Monitored",
  "Monitoring disabled",
  "No applicable target",
  "Coverage unavailable",
] as const;
type Row = {
  instance: ServiceInstance;
  service?: Service;
  environment?: Environment;
  environmentIds: string[];
  configured: number;
  active?: number;
  state: (typeof coverageStates)[number];
};

export function monitoringCoverageRows(
  props: Pick<
    HealthWorkspaceProps,
    | "healthStates"
    | "healthChecks"
    | "instances"
    | "deployments"
    | "services"
    | "environments"
    | "selectedEnvironmentId"
  >,
): Row[] {
  const states = new Map(
    props.healthStates.map((item) => [item.instanceId, item]),
  );
  const checks = new Map<string, { configured: number; enabled: number }>();
  for (const check of props.healthChecks) {
    if (!check.instanceId || check.directTarget) continue;
    if (props.selectedEnvironmentId && check.executionEnvironmentId &&
        check.executionEnvironmentId !== props.selectedEnvironmentId) continue;
    const count = checks.get(check.instanceId) ?? { configured: 0, enabled: 0 };
    count.configured++;
    if (check.enabled) count.enabled++;
    checks.set(check.instanceId, count);
  }
  const deployments = new Map(props.deployments.map((item) => [item.id, item]));
  const services = new Map(props.services.map((item) => [item.id, item]));
  const environments = new Map(
    props.environments.map((item) => [item.id, item]),
  );
  return props.instances.flatMap((instance): Row[] => {
    const deployment = deployments.get(instance.deploymentId);
    const memberships = instance.environmentIds ?? (deployment ? [deployment.environmentId] : []);
    if (
      props.selectedEnvironmentId &&
      !memberships.includes(props.selectedEnvironmentId)
    )
      return [];
    const serviceId = instance.serviceId ?? deployment?.serviceId;
    const service = serviceId ? services.get(serviceId) : undefined;
    const environment =
      environments.get(props.selectedEnvironmentId || (memberships.length === 1 ? memberships[0] : ""));
    const effectiveDeployment = environment
      ? props.deployments.find((item) => item.serviceId === serviceId && item.environmentId === environment.id)
      : undefined;
    const fallback = checks.get(instance.id);
    const source = states.get(instance.id);
    const configured = source?.configuredChecks ?? fallback?.configured ?? 0;
    const active =
      source?.activeChecks ??
      (source?.monitored ? fallback?.enabled : source ? 0 : undefined);
    const disabled =
      !instance.enabled ||
      effectiveDeployment?.healthEnabled === false ||
      environment?.enabled === false ||
      (source?.enabledChecks ?? fallback?.enabled) === 0;
    const state = !configured
      ? "Not monitored"
      : disabled
        ? "Monitoring disabled"
        : active === undefined
          ? "Coverage unavailable"
          : active > 0
            ? "Monitored"
            : "No applicable target";
    return [
      {
        instance,
        service,
        environment,
        environmentIds: memberships,
        configured,
        active: disabled ? 0 : active,
        state,
      },
    ];
  });
}

export function MonitoringCoverage({
  props,
  onConfigure,
}: {
  props: HealthWorkspaceProps;
  onConfigure: (row: Row) => void;
}) {
  const [filters, setFilters] = useState({
    search: "",
    state: "",
    category: "",
    service: "",
  });
  const [page, setPage] = useState(1);
  function patch(value: Partial<typeof filters>) {
    setFilters((current) => ({ ...current, ...value }));
    setPage(1);
  }
  const rows = monitoringCoverageRows(props);
  const counts = new Map<string, number>();
  for (const row of rows)
    counts.set(row.state, (counts.get(row.state) ?? 0) + 1);
  const active = counts.get("Monitored") ?? 0;
  const incomplete = counts.has("Coverage unavailable");
  const search = filters.search.trim().toLowerCase();
  const visible = rows
    .filter(
      ({ service, instance, state, environmentIds }) =>
        (!filters.state || state === filters.state) &&
        (!filters.category ||
          (service?.category?.id ?? service?.categoryId ?? "uncategorized") ===
            filters.category) &&
        (!filters.service || service?.id === filters.service) &&
        [
          service?.name,
          service?.displayName,
          instance.name,
          instance.address,
          ...environmentIds.map((id) => props.environments.find((environment) => environment.id === id)?.name),
        ]
          .join(" ")
          .toLowerCase()
          .includes(search),
    )
    .sort(
      (a, b) =>
        Number(a.state === "Monitored") - Number(b.state === "Monitored") ||
        a.instance.name.localeCompare(b.instance.name),
    );
  const pages = Math.max(1, Math.ceil(visible.length / 25));
  const position = Math.min(page, pages);
  if (props.coverageError)
    return (
      <Alert tone="danger" title="Coverage unavailable">
        {props.coverageError}
      </Alert>
    );
  if (props.loading)
    return (
      <div role="status" aria-label="Loading coverage">
        <Skeleton className="h-24" />
      </div>
    );
  return (
    <>
      <StatGroup label="Instance coverage" columns={5}>
        <Stat label="Registered instances" value={rows.length} />
        <Stat label="Actively monitored" value={incomplete ? "N/A" : active} />
        <Stat label="Not monitored" value={counts.get("Not monitored") ?? 0} />
        <Stat
          label="Monitoring disabled"
          value={counts.get("Monitoring disabled") ?? 0}
        />
        <Stat
          label="Instance coverage"
          value={
            rows.length && !incomplete
              ? ((active / rows.length) * 100).toFixed(1) + "%"
              : "N/A"
          }
        />
      </StatGroup>
      <Workspace>
        <FilterBar compact>
          <FormField label="Search">
            <SearchInput
              aria-label="Search coverage"
              placeholder="Search services or instances"
              value={filters.search}
              onChange={(event) => patch({ search: event.target.value })}
            />
          </FormField>
          <MonitorChoice
            label="Coverage"
            value={filters.state}
            onChange={(state) => patch({ state })}
            options={[
              ["", "All coverage states"],
              ...coverageStates.map((state): [string, string] => [
                state,
                state,
              ]),
            ]}
          />
          <MonitorChoice
            label="Category"
            value={filters.category}
            onChange={(category) => patch({ category })}
            options={[
              ["", "All categories"],
              ["uncategorized", "Uncategorized"],
              ...props.categories.map(({ id, name }): [string, string] => [
                id,
                name,
              ]),
            ]}
          />
          <FormField label="Service">
            <ServiceIdentityPicker
              services={props.services}
              value={filters.service}
              onChange={(service) => patch({ service })}
            />
          </FormField>
        </FilterBar>
        {!visible.length ? (
          <EmptyState
            variant="section"
            icon={Server}
            title={
              rows.length ? "No matching instances" : "No registered instances"
            }
            description={
              rows.length
                ? "Try changing the selected filters."
                : "Registered instances in this scope will appear here."
            }
          />
        ) : (
          <Table aria-label="Monitoring coverage" className="coverage-table">
            <TableHeader>
              <TableRow>
                <TableHead>Service / Instance</TableHead>
                <TableHead className="monitor-table-metadata">
                  Environments
                </TableHead>
                <TableHead className="monitor-table-metadata" numeric>
                  Configured checks
                </TableHead>
                <TableHead className="monitor-table-metadata" numeric>
                  Active checks
                </TableHead>
                <TableHead>Coverage</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {visible.slice((position - 1) * 25, position * 25).map((row) => (
                <TableRow key={row.instance.id}>
                  <TableCell>
                    <ServiceIdentity
                      service={row.service}
                      fallback="Service unavailable"
                    />
                    <div className="monitor-secondary">{row.instance.name}</div>
                    <div className="monitor-secondary monitor-mobile-metadata">
                      {row.environment?.name}
                      {row.environment?.name && " · "}
                      {row.active ?? (row.configured ? "Unavailable" : 0)}{" "}
                      active of {row.configured} checks
                    </div>
                  </TableCell>
                  <TableCell className="monitor-table-metadata">
                    {row.environmentIds.length > 0
                      ? <InstanceEnvironmentTags ids={row.environmentIds} environments={props.environments} />
                      : "—"}
                  </TableCell>
                  <TableCell className="monitor-table-metadata" numeric>
                    {row.configured}
                  </TableCell>
                  <TableCell className="monitor-table-metadata" numeric>
                    {row.active ?? (row.configured ? "—" : 0)}
                  </TableCell>
                  <TableCell>
                    <StatusIndicator
                      domain={
                        row.state === "Monitoring disabled"
                          ? "configuration"
                          : "monitoring"
                      }
                      status={
                        row.state === "Monitored"
                          ? "configured"
                          : row.state === "Not monitored"
                            ? "not configured"
                            : row.state === "Monitoring disabled"
                              ? "disabled"
                              : "unknown"
                      }
                      label={row.state}
                    />
                  </TableCell>
                  <TableCell>
                    <ActionMenu
                      label={`Actions for ${row.instance.name}`}
                      items={[
                        ...(props.canWrite &&
                        row.instance.enabled &&
                        row.environment?.enabled !== false
                          ? [
                              {
                                label: "Add health check",
                                onSelect: () => onConfigure(row),
                              },
                            ]
                          : []),
                        ...(row.configured
                          ? [
                              {
                                label: "View associated monitors",
                                onSelect: () =>
                                  props.onAssociatedMonitors(
                                    row.instance.id,
                                    row.service?.id,
                                  ),
                              },
                            ]
                          : []),
                        ...(row.service
                          ? [
                              {
                                label: "View service",
                                onSelect: () =>
                                  props.onServiceHealth(
                                    row.service!.id,
                                    row.environment?.id ?? "",
                                  ),
                              },
                            ]
                          : []),
                      ]}
                    />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {pages > 1 && (
          <Pagination
            page={position}
            pageCount={pages}
            onPageChange={setPage}
          />
        )}
      </Workspace>
    </>
  );
}
