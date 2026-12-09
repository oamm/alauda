import { Activity, Bell, Boxes, CircleCheck, Server, TriangleAlert } from "lucide-react";
import type { EventRecord, Service, ServiceMonitoringState } from "../api";
import { displayObservedAvailability } from "../lib/observed-availability";
import { formatActivityTimestamp, formatEventType, formatTimestamp } from "../utils/format";
import type { OperationalWorkspaceProps } from "./OperationalWorkspace";
import { ServiceCategoryIcon, ServiceIdentity } from "./ServiceCategoryIcon";
import { Alert, Button, Card, EmptyState, HealthStatus, SectionHeader, Skeleton, StatusIndicator } from "./ui";
import "./dashboard.css";

const states = ["Healthy", "Degraded", "Unhealthy", "Unknown", "Not monitored", "Disabled"] as const;
type State = ServiceMonitoringState["state"];
type Counts = Record<State, number>;

const colors: Record<State, string> = {
  Healthy: "var(--chart-healthy)",
  Degraded: "var(--chart-degraded)",
  Unhealthy: "var(--chart-unhealthy)",
  Unknown: "var(--text-muted)",
  "Not monitored": "var(--border-strong)",
  Disabled: "var(--border-control)",
};

function emptyCounts(): Counts {
  return { Healthy: 0, Degraded: 0, Unhealthy: 0, Unknown: 0, "Not monitored": 0, Disabled: 0 };
}

function summary(counts: Counts, positiveOnly = false) {
  return states.filter((state) => !positiveOnly || counts[state] > 0)
    .map((state) => `${counts[state]} ${state.toLowerCase()}`)
    .join(", ");
}

function distribution(services: Service[]) {
  const totals = emptyCounts();
  const categories = new Map<string, { category: Service["category"]; counts: Counts; total: number }>();
  let monitored = 0;
  for (const service of services) {
    const state = service.monitoring?.state ?? service.healthStatus ?? "Unknown";
    const key = service.category?.id ?? "";
    const category = categories.get(key) ?? { category: service.category, counts: emptyCounts(), total: 0 };
    totals[state]++;
    category.counts[state]++;
    category.total++;
    categories.set(key, category);
    if (service.monitoring?.monitored) monitored++;
  }
  return { totals, monitored, categories: Array.from(categories.values()).sort(
    (left, right) => (left.category?.name ?? "Uncategorized").localeCompare(right.category?.name ?? "Uncategorized"),
  ) };
}

function HealthDistribution({ counts, total, onFilter }: {
  counts: Counts;
  total: number;
  onFilter?: OperationalWorkspaceProps["onDashboardServices"];
}) {
  if (!total) return <EmptyState variant="section" icon={Activity} title="No registered services" description="Service health will appear as services are registered in this scope." />;
  let boundary = 0;
  const stops = states.filter((state) => counts[state] > 0).map((state) => {
    const start = boundary;
    boundary += counts[state] / total * 100;
    return `${colors[state]} ${start}% ${boundary}%`;
  });
  return <div className="dashboard-distribution">
    <div className="dashboard-donut" style={{ background: `conic-gradient(${stops.join(",")})` }}>
      <span><strong>{total}</strong> Services</span>
    </div>
    <ul className="dashboard-health-legend">
      {states.map((state) => {
        const count = counts[state];
        const canFilter = count > 0 && onFilter && ["Healthy", "Degraded", "Unhealthy"].includes(state);
        return <li key={state}>
          {canFilter ? <Button variant="link" onClick={() => onFilter(undefined, state.toLowerCase())}>
            <HealthStatus status={state} />
          </Button> : <HealthStatus status={state} />}
          <strong>{count}</strong>
        </li>;
      })}
    </ul>
  </div>;
}

function eventDescription(event: EventRecord) {
  if (event.type === "health.changed" && event.metadata?.health_state) {
    const label = (state: string) => state.replace(/^HEALTH_STATE_/, "").toLowerCase().replace(/^./, (first) => first.toUpperCase());
    const previous = event.metadata.previous_health_state;
    const current = label(event.metadata.health_state);
    return previous ? `Health changed from ${label(previous)} to ${current}` : `Health changed to ${current}`;
  }
  return event.message || formatEventType(event.type);
}

export function Dashboard({
  loading, services, instances, incidents, events, availability, alertPolicies, dashboardErrors = {},
  canViewAlerts = true, onViewChange, onSelectedIncident, onSelectService, onDashboardServices,
}: OperationalWorkspaceProps) {
  const serviceByID = new Map(services.map((service) => [service.id, service]));
  const open = incidents.filter((incident) => incident.state === "INCIDENT_STATE_OPEN");
  const { totals, monitored, categories } = distribution(services);
  const hasMonitoring = services.every((service) => service.monitoring);
  const coverage = hasMonitoring && services.length ? `${(monitored / services.length * 100).toFixed(1)}%` : "N/A";
  const observation = displayObservedAvailability(availability.availability24h);
  const timing = observation.coverageLabel?.replace("monitoring coverage", "temporal coverage");
  const toServices = () => onDashboardServices ? onDashboardServices() : onViewChange("services");
  const metrics = [
    { label: "Services", value: services.length, icon: Boxes, action: toServices, target: "/services" },
    { label: "Instances", value: instances.length, icon: Server },
    { label: "Open incidents", value: dashboardErrors.incidents ? undefined : open.length, icon: TriangleAlert, action: () => onViewChange("incidents"), target: "/incidents" },
    { label: "Alert policies", value: dashboardErrors.policies || !canViewAlerts ? undefined : alertPolicies.length, icon: Bell, action: canViewAlerts ? () => onViewChange("alerts") : undefined, target: "/alerts" },
  ];
  return <div className="dashboard" aria-busy={loading || undefined}>
    <div className="dashboard-metrics" role="group" aria-label="Global metrics">
      {metrics.map(({ label, value, icon: Icon, action, target }) => <Card className="dashboard-metric" key={label}>
        <div>
          {action ? <Button variant="link" asChild><a href={target} onClick={(event) => {
            if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault();
            action();
          }}>{label}</a></Button> : <span>{label}</span>}
          {loading ? <Skeleton className="h-6 w-10" /> : <strong>{value ?? "N/A"}</strong>}
        </div>
        <span className="dashboard-metric-icon"><Icon size={18} aria-hidden="true" /></span>
      </Card>)}
    </div>

    <div className="dashboard-grid">
      <Card className="dashboard-card" aria-label="Service health">
        <SectionHeader title="Service health" />
        {loading ? <Skeleton className="h-28" /> : dashboardErrors.health ?
          <Alert tone="warning" title="Current health is unavailable" /> :
          <HealthDistribution counts={totals} total={services.length} onFilter={onDashboardServices} />}
      </Card>
      <Card className="dashboard-card">
        <SectionHeader title="Monitoring overview" />
        {loading ? <Skeleton className="h-28" /> : <>
          <dl className="dashboard-coverage">
            <div>
              <dt>24-hour observed availability</dt>
              <dd>{observation.value}</dd>
              <dd className="dashboard-coverage-note">{timing ?? (dashboardErrors.availability ? "Availability unavailable" : "Insufficient observations")}</dd>
            </div>
            <div>
              <dt>Service monitoring coverage</dt>
              <dd>{coverage}</dd>
              <dd className="dashboard-coverage-note">{hasMonitoring ? `${monitored} of ${services.length} services monitored` : "Monitoring status unavailable"}</dd>
            </div>
          </dl>
        </>}
      </Card>
    </div>

    <Card className="dashboard-card">
      <SectionHeader title="Health by category" />
      {loading ? <Skeleton className="h-20" /> : dashboardErrors.health ?
        <p className="dashboard-muted">Category counts require current health data.</p> : !categories.length ?
        <p className="dashboard-muted">No services in this scope.</p> :
        <ul className="dashboard-categories">
          {categories.map(({ category, counts, total }) => <li key={category?.id ?? ""}>
            <span className="dashboard-category">
              {category && <ServiceCategoryIcon category={category} />}
              {category && onDashboardServices ?
                <Button variant="link" onClick={() => onDashboardServices(category.id)}>{category.name}</Button> :
                category?.name ?? "Uncategorized"}
            </span>
            <div className="dashboard-category-distribution">
              <div className="dashboard-segments" aria-hidden="true">
                {states.filter((state) => counts[state] > 0).map((state) => <span key={state}
                  style={{ flexGrow: counts[state], backgroundColor: colors[state] }} />)}
              </div>
              <small>{summary(counts, true)}</small>
            </div>
            <strong>{total}<span className="sr-only"> services</span></strong>
          </li>)}
        </ul>}
    </Card>

    <div className="dashboard-grid">
      <Card className="dashboard-card">
        <SectionHeader title="Active incidents" action={<Button variant="link" onClick={() => onViewChange("incidents")}>View incidents</Button>} />
        {loading ? <Skeleton className="h-16" /> : dashboardErrors.incidents ?
          <Alert tone="warning" title="Incident data is unavailable" /> : !open.length ?
          <EmptyState variant="section" icon={CircleCheck} title="No active incidents" description="No open incidents have been recorded in this scope." /> :
          <ul className="dashboard-list">
            {open.slice(0, 5).map((incident) => <li key={incident.id}>
              <div>
                <Button variant="link" onClick={() => {
                  onSelectedIncident(incident.id);
                  onViewChange("incidents");
                }}>{incident.reason || "Open incident"}</Button>
                <ServiceIdentity service={serviceByID.get(incident.serviceId)} fallback={incident.serviceId || incident.instanceId} />
              </div>
              <div className="dashboard-row-meta">
                {incident.metadata?.severity && <StatusIndicator domain="severity" status={incident.metadata.severity} />}
                <StatusIndicator domain="incident" status="open" />
                <time dateTime={incident.openedAt} title={formatTimestamp(incident.openedAt)}>{formatActivityTimestamp(incident.openedAt)}</time>
              </div>
            </li>)}
          </ul>}
      </Card>
      <Card className="dashboard-card">
        <SectionHeader title="Recent activity" action={<Button variant="link" onClick={() => onViewChange("events")}>View events</Button>} />
        {loading ? <Skeleton className="h-16" /> : dashboardErrors.events ?
          <Alert tone="warning" title="Recent activity is unavailable" /> : !events.length ?
          <EmptyState variant="section" icon={Activity} title="No recent activity" description="Registry events will appear here as they are recorded." /> :
          <ul className="dashboard-list">
            {events.slice(0, 6).map((event) => {
              const service = serviceByID.get(event.serviceId || (event.resourceType === "service" ? event.resourceId : ""));
              return <li key={event.id}>
                <div>
                  {service ? <Button variant="link" onClick={() => onSelectService(service.id)}>{service.displayName || service.name}</Button> :
                    <strong>{formatEventType(event.type)}</strong>}
                  <span>{eventDescription(event)}</span>
                </div>
                <time dateTime={event.timestamp} title={formatTimestamp(event.timestamp)}>{formatActivityTimestamp(event.timestamp)}</time>
              </li>;
            })}
          </ul>}
      </Card>
    </div>
  </div>;
}
