import { useEffect, useState, type ReactNode } from "react";
import {
  Activity,
  Boxes,
  TriangleAlert,
  ArrowRight,
  Clock,
  Info,
  Layers,
  Plug,
  Server,
  Network,
  Radar,
  Users,
} from "lucide-react";
import {
  getServiceMonitoringOverview,
  listConsumerRelationships,
  listEvents,
  listIncidents,
  type Incident,
  type ConsumerInsights,
  type ConsumerRelationshipPage,
  type AvailabilitySummary,
  type EventRecord,
  type Service,
  type ServiceMonitoringOverview,
} from "../api";
import {
  discoveryActivityLabels,
  discoveryRelativeTime,
} from "../lib/discovery-insights";
import { displayObservedAvailability } from "../lib/observed-availability";
import { formatEventType, formatTimestamp, pluralize } from "../utils/format";
import {
  Alert,
  Button,
  EmptyState,
  HealthStatus,
  IconButton,
  Skeleton,
  StatusIndicator,
  Tooltip,
} from "./ui";
import {
  AvailabilityTimeline,
  CheckDurationChart,
} from "./ServiceCockpitCharts";
import {
  RelationshipIdentity,
  type RelationshipDirection,
} from "./RelationshipIdentity";
import { identificationCoverage } from "./ConsumerRelationships";
import "./service-cockpit.css";

type Resource<T> = { data?: T; error?: boolean };
type InformationDomain =
  "discovery" | "relationships" | "identification" | "infrastructure";

function CompactCard({
  title,
  action,
  domain,
  className,
  children,
}: {
  title: string;
  action?: ReactNode;
  domain?: InformationDomain;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section
      className={className ? "cockpit-card " + className : "cockpit-card"}
      data-domain={domain}
      aria-label={title}
    >
      <header>
        <h3>{title}</h3>
        {action}
      </header>
      {children}
    </section>
  );
}

function MetricCard({
  title,
  icon,
  value,
  domain,
  children,
}: {
  title: string;
  icon: ReactNode;
  domain: InformationDomain;
  value: ReactNode;
  children: ReactNode;
}) {
  return (
    <CompactCard
      title={title}
      domain={domain}
      className="cockpit-metric"
      action={
        <span className="cockpit-metric-icon" aria-hidden="true">
          {icon}
        </span>
      }
    >
      <div className="cockpit-value">{value}</div>
      {children && <div className="cockpit-meta">{children}</div>}
    </CompactCard>
  );
}

function ArrowLink({
  children,
  onClick,
}: {
  children: ReactNode;
  onClick: () => void;
}) {
  return (
    <Button size="sm" variant="link" className="cockpit-link" onClick={onClick}>
      {children}
      <ArrowRight size={14} aria-hidden="true" />
    </Button>
  );
}

function RankedServices({
  page,
  direction,
  now,
  onAll,
  onTopology,
  onNavigate,
  serviceHref,
  error,
  onRetry,
  available,
}: {
  page?: ConsumerRelationshipPage;
  direction: RelationshipDirection;
  now: number;
  onAll: () => void;
  onTopology?: () => void;
  onNavigate: (id: string) => void;
  serviceHref?: (id: string) => string;
  error?: boolean;
  onRetry: () => void;
  available: boolean;
}) {
  const incoming = direction === "consumers";
  const items = page?.items.slice(0, 5) ?? [];
  const counts = items.map((item) => BigInt(item.discoveryCount));
  const maximum = counts.reduce(
    (highest, count) => (count > highest ? count : highest),
    0n,
  );
  return (
    <CompactCard
      title={incoming ? "Top 5 consumers" : "Discovered services"}
      className="cockpit-ranking-card"
      domain="relationships"
      action={
        <div className="cockpit-card-actions">
          <ArrowLink onClick={onAll}>
            {page && page.pagination.total > 5
              ? "View all " + page.pagination.total.toLocaleString()
              : "Relationships"}
          </ArrowLink>
          {onTopology && (
            <Button
              size="sm"
              variant="link"
              className="cockpit-link"
              onClick={onTopology}
            >
              <Network size={16} aria-hidden="true" /> View topology
            </Button>
          )}
        </div>
      }
    >
      {error ? (
        <Alert tone="danger" title="Unable to load relationships">
          <Button size="sm" onClick={onRetry}>
            Retry
          </Button>
        </Alert>
      ) : !page && available ? (
        <Skeleton className="cockpit-skeleton" aria-label="Loading rankings" />
      ) : items.length ? (
        <ol className="cockpit-ranked" data-ranked={incoming || undefined}>
          {items.map((item, index) => (
            <li
              key={JSON.stringify([
                item.serviceId,
                item.consumerName,
                item.consumerNamespace,
              ])}
            >
              {incoming && (
                <span className="cockpit-rank" aria-hidden="true">
                  {index + 1}
                </span>
              )}
              <div className="cockpit-ranked-body">
                <RelationshipIdentity
                  item={item}
                  direction={direction}
                  onNavigate={onNavigate}
                  serviceHref={serviceHref}
                />
                <small>
                  {incoming && (
                    <span
                      className="cockpit-classification"
                      data-external={item.consumerType === "EXTERNAL"}
                    >
                      {item.consumerType === "REGISTERED"
                        ? "Registered"
                        : "External"}
                    </span>
                  )}
                  {item.lastDiscoveredAt && (
                    <time
                      title={formatTimestamp(item.lastDiscoveredAt)}
                      dateTime={item.lastDiscoveredAt}
                    >
                      {discoveryRelativeTime(item.lastDiscoveredAt, now, true)}
                    </time>
                  )}
                </small>
              </div>
              {maximum > 0n && (
                <progress
                  aria-label={
                    (item.displayName ||
                      (incoming ? item.consumerName : item.serviceName)) +
                    " relative discovery count"
                  }
                  value={Number((counts[index] * 10000n) / maximum)}
                  max={10000}
                />
              )}
              <strong className="cockpit-ranked-count">
                {counts[index].toLocaleString()}
              </strong>
            </li>
          ))}
        </ol>
      ) : (
        <EmptyState
          variant="inline"
          text={
            incoming
              ? "No consumers discovered yet."
              : "No discovered services recorded."
          }
        />
      )}
    </CompactCard>
  );
}

function ConsumerIdentificationChart({
  insights,
}: {
  insights?: ConsumerInsights;
}) {
  const percent = insights && identificationCoverage(insights);
  const values = insights
    ? [
        ["Identified", insights.identifiedDiscoveryCount],
        ["Unidentified", insights.unidentifiedDiscoveryCount],
        ["Unattributed", insights.unattributedDiscoveryCount],
      ]
    : [];
  const total = values.reduce((count, [, value]) => count + BigInt(value), 0n);
  const roundedToFull =
    percent === 100 && BigInt(insights?.identifiedDiscoveryCount ?? 0) < total;
  const percentLabel =
    percent === undefined
      ? "No data"
      : roundedToFull
        ? ">99.9%"
        : percent.toLocaleString() + "%";
  const hint =
    "Identified discoveries divided by identified, unidentified, and unattributed discoveries in this scope. Historical unclassified discoveries are excluded.";
  const label =
    total === 0n
      ? "No discovery data"
      : values
          .map(
            ([name, value]) =>
              `${BigInt(value).toLocaleString()} ${name.toLowerCase()}${total ? ` (${(Number((BigInt(value) * 10000n) / total) / 100).toLocaleString()}%)` : ""}`,
          )
          .join(", ");
  return (
    <CompactCard
      title="Consumer identification"
      domain="identification"
      action={
        <IconButton
          label="About identification coverage"
          title={hint}
          variant="ghost"
        >
          <Info size={14} />
        </IconButton>
      }
    >
      <div className="cockpit-donut-layout">
        <Tooltip label={label}>
          <div
            className="cockpit-donut"
            tabIndex={0}
            role="img"
            aria-label={label}
          >
            <svg viewBox="0 0 96 96" aria-hidden="true">
              <circle cx="48" cy="48" r="41" />
              {percent !== undefined && (
                <circle
                  className="cockpit-donut-value"
                  cx="48"
                  cy="48"
                  r="41"
                  pathLength="100"
                  strokeDasharray={`${percent} 100`}
                />
              )}
            </svg>
            <strong data-empty={percent === undefined}>{percentLabel}</strong>
          </div>
        </Tooltip>
        {total === 0n ? (
          <p className="cockpit-meta">No attribution recorded.</p>
        ) : (
          <ul>
            {values
              .filter(
                ([name, value]) => name !== "Unattributed" || value !== "0",
              )
              .map(([name, value]) => (
                <li key={name} data-identified={name === "Identified"}>
                  <span className="cockpit-donut-key" aria-hidden="true" />
                  <span>{name}</span>
                  <strong>{BigInt(value).toLocaleString()}</strong>
                </li>
              ))}
          </ul>
        )}
      </div>
      {insights && insights.historicalUnclassifiedDiscoveryCount !== "0" && (
        <p className="cockpit-meta">
          {BigInt(
            insights.historicalUnclassifiedDiscoveryCount,
          ).toLocaleString()}{" "}
          historical unclassified
        </p>
      )}
    </CompactCard>
  );
}

type Availability = {
  availability24h?: AvailabilitySummary;
  availability7d?: AvailabilitySummary;
  availability30d?: AvailabilitySummary;
};

function CoverageTrack({
  label,
  observed,
  coverage,
}: {
  label: string;
  observed: number;
  coverage: number;
}) {
  const available = (coverage * observed) / 100;
  const description = `${label}: ${available.toFixed(2)}% covered and available, ${(coverage - available).toFixed(2)}% covered and disrupted, ${(100 - coverage).toFixed(2)}% without observations`;
  return (
    <Tooltip label={description}>
      <span
        className="cockpit-availability-track"
        role="img"
        aria-label={description}
        tabIndex={0}
      >
        <i style={{ width: `${available}%` }} />
        <i style={{ width: `${coverage - available}%` }} />
      </span>
    </Tooltip>
  );
}

function AvailabilityCard({
  availability,
  monitoring,
  onHealth,
  state,
  onRetry,
}: {
  availability: Availability;
  monitoring?: ServiceMonitoringOverview;
  onHealth: () => void;
  state: "loading" | "ready" | "error";
  onRetry?: () => void;
}) {
  const windows = [
    { label: "24 hours", data: availability.availability24h },
    { label: "7 days", data: availability.availability7d },
    { label: "30 days", data: availability.availability30d },
  ].map(({ label, data }) => ({
    label,
    data,
    ...displayObservedAvailability(data),
  }));
  const hasGaps = windows.some(({ value }) => value === "N/A");
  const coverage = windows[0].data?.monitoringCoveragePercent;
  const sharedCoverage =
    coverage !== undefined &&
    windows.every(({ data }) => data?.monitoringCoveragePercent === coverage)
      ? windows[0].coverageLabel
      : undefined;
  const timeline = monitoring?.timeline?.some(
    (bucket) =>
      bucket.healthySeconds + bucket.degradedSeconds + bucket.unhealthySeconds >
      0,
  )
    ? monitoring.timeline
    : undefined;
  return (
    <CompactCard
      title="Availability"
      action={<ArrowLink onClick={onHealth}>View health</ArrowLink>}
    >
      {state === "loading" ? (
        <Skeleton
          className="cockpit-skeleton"
          aria-label="Loading availability"
        />
      ) : state === "error" ? (
        <Alert tone="danger" title="Unable to load availability">
          {onRetry && (
            <Button size="sm" onClick={onRetry}>
              Retry
            </Button>
          )}
        </Alert>
      ) : (
        <>
          <dl className="cockpit-availability">
            {windows.map(({ label, value, sample, coverageLabel }, index) => (
              <div key={label}>
                <dt>{label}</dt>
                {index === 0 && timeline ? (
                  <dd className="cockpit-availability-visual">
                    <AvailabilityTimeline timeline={timeline} />
                  </dd>
                ) : sample ? (
                  <dd className="cockpit-availability-visual">
                    <CoverageTrack label={label} {...sample} />
                  </dd>
                ) : null}
                <dd
                  className="cockpit-availability-value"
                  data-missing={value === "N/A"}
                >
                  {value}
                </dd>
                {!sharedCoverage && coverageLabel && (
                  <dd className="cockpit-meta cockpit-availability-coverage">
                    {coverageLabel}
                  </dd>
                )}
              </div>
            ))}
          </dl>
          {(hasGaps || sharedCoverage) && (
            <p className="cockpit-meta cockpit-availability-note">
              {hasGaps && (
                <>
                  <Info size={14} aria-hidden="true" /> Insufficient monitoring
                  data
                </>
              )}
              {hasGaps && sharedCoverage && <span aria-hidden="true">/</span>}
              {sharedCoverage}
            </p>
          )}
        </>
      )}
    </CompactCard>
  );
}

function MonitoringCard({
  resource,
  status,
  now,
  onHealth,
  onConfigure,
  onRetry,
  expanded,
}: {
  resource: Resource<ServiceMonitoringOverview>;
  status: string;
  now: number;
  onHealth: () => void;
  onConfigure?: () => void;
  onRetry: () => void;
  expanded: boolean;
}) {
  const { data, error } = resource;
  const total = Object.values(data?.checks ?? {}).reduce(
    (all, count) => all + count,
    0,
  );
  const samples = expanded ? (data?.durations ?? []) : [];
  return (
    <CompactCard
      title="Monitoring"
      action={
        data && total === 0 && onConfigure ? (
          <ArrowLink onClick={onConfigure}>Configure health checks</ArrowLink>
        ) : (
          <ArrowLink onClick={onHealth}>View health</ArrowLink>
        )
      }
    >
      {error ? (
        <Alert tone="danger" title="Unable to load monitoring">
          <Button size="sm" onClick={onRetry}>
            Retry
          </Button>
        </Alert>
      ) : !data ? (
        <Skeleton
          className="cockpit-skeleton"
          aria-label="Loading monitoring"
        />
      ) : !total ? (
        <EmptyState variant="inline" text="No health checks configured." />
      ) : (
        <>
          <div className="cockpit-rank-row">
            <HealthStatus status={status} />
            <span>{pluralize(total, "health check")}</span>
          </div>
          <ul
            className="cockpit-checks"
            aria-label="Latest recorded results by check"
          >
            {["healthy", "degraded", "unhealthy", "unknown", "disabled"]
              .filter((value) => Boolean(data.checks[value]))
              .map((value) => (
                <li key={value}>
                  <HealthStatus
                    status={value}
                    label={`${data.checks[value]} ${value}`}
                  />
                </li>
              ))}
          </ul>
          <div className="cockpit-rank-row">
            <span>Last check</span>
            <strong title={formatTimestamp(data.lastCheckedAt)}>
              {data.lastCheckedAt
                ? discoveryRelativeTime(data.lastCheckedAt, now, false)
                : "No data"}
            </strong>
          </div>
          {samples.length > 0 && (
            <div className="cockpit-duration">
              <div className="cockpit-rank-row">
                <span>Average check duration</span>
                <strong>
                  {(
                    samples.reduce(
                      (sum, sample) => sum + sample.durationMs,
                      0,
                    ) / samples.length
                  ).toLocaleString(undefined, {
                    maximumFractionDigits: 1,
                  })}{" "}
                  ms
                </strong>
              </div>
              <p className="cockpit-meta" title={data.durationCheck}>
                {data.durationCheck} · {pluralize(samples.length, "sample")} in
                24 hours
              </p>
              {samples.length >= 2 && (
                <CheckDurationChart
                  samples={samples}
                  label={`Check duration for ${data.durationCheck}`}
                />
              )}
            </div>
          )}
        </>
      )}
    </CompactCard>
  );
}

export function ServiceCockpit({
  service,
  environmentKey,
  environmentId,
  now,
  availability,
  availabilityState = "ready",
  onRetryAvailability,
  onRelationships,
  onTopology,
  onHealth,
  onEvents,
  onNavigate,
  serviceHref,
  onConfigure,
  refreshVersion,
  expanded = true,
  inventory,
  onInstances,
  onIncidents,
}: {
  service: Service;
  environmentKey?: string;
  environmentId: string;
  now: number;
  availability: Availability;
  availabilityState?: "loading" | "ready" | "error";
  onRetryAvailability?: () => void;
  onRelationships: (direction: RelationshipDirection) => void;
  onTopology: () => void;
  onHealth: () => void;
  onEvents: () => void;
  onNavigate: (id: string) => void;
  serviceHref?: (id: string) => string;
  onConfigure?: () => void;
  refreshVersion: number;
  expanded?: boolean;
  inventory?: { environments: number; instances: number; endpoints: number };
  onInstances?: () => void;
  onIncidents?: () => void;
}) {
  const hasDiscovery = Boolean(service.discoveryInsights);
  const showIncidents = expanded && Boolean(onIncidents);
  const [rankings, setRankings] = useState<
    Partial<Record<RelationshipDirection, Resource<ConsumerRelationshipPage>>>
  >({});
  const [activity, setActivity] = useState<Resource<EventRecord[]>>({});
  const [incidents, setIncidents] = useState<Resource<Incident[]>>({});
  const [monitoring, setMonitoring] = useState<
    Resource<ServiceMonitoringOverview>
  >({});
  const [retry, setRetry] = useState(0);
  const retryLoad = () => setRetry((value) => value + 1);
  useEffect(() => {
    if (!hasDiscovery) return;
    const controller = new AbortController();
    const query = new URLSearchParams({ pageSize: "5", sort: "count" });
    if (environmentKey) query.set("environment", environmentKey);
    for (const direction of ["consumers", "dependencies"] as const) {
      listConsumerRelationships(
        service.name,
        direction,
        query,
        controller.signal,
      )
        .then((data) => {
          if (!controller.signal.aborted)
            setRankings((result) => ({ ...result, [direction]: { data } }));
        })
        .catch(() => {
          if (!controller.signal.aborted)
            setRankings((result) => ({
              ...result,
              [direction]: { error: true },
            }));
        });
    }
    return () => controller.abort();
  }, [
    service.name,
    environmentKey,
    hasDiscovery,
    service.discoveryInsights?.lastDiscoveredAt,
    refreshVersion,
    retry,
  ]);

  useEffect(() => {
    if (!expanded) return;
    const controller = new AbortController();
    listEvents(
      { serviceId: service.id, environmentId: environmentId || undefined },
      5,
      controller.signal,
    )
      .then((data) => {
        if (!controller.signal.aborted)
          setActivity({
            data: data
              .filter(
                (event) =>
                  event.serviceId === service.id &&
                  (!environmentId || event.environmentId === environmentId),
              )
              .slice(0, 5),
          });
      })
      .catch(() => {
        if (!controller.signal.aborted) setActivity({ error: true });
      });
    return () => controller.abort();
  }, [expanded, service.id, environmentId, refreshVersion, retry]);

  useEffect(() => {
    if (!showIncidents) return;
    const controller = new AbortController();
    listIncidents(
      { serviceId: service.id, environmentId: environmentId || undefined },
      controller.signal,
      5,
    )
      .then((items) => {
        if (!controller.signal.aborted)
          setIncidents({
            data: items
              .filter(
                (incident) =>
                  incident.serviceId === service.id &&
                  (!environmentId || incident.environmentId === environmentId),
              )
              .slice(0, 5),
          });
      })
      .catch(() => {
        if (!controller.signal.aborted) setIncidents({ error: true });
      });
    return () => controller.abort();
  }, [showIncidents, service.id, environmentId, refreshVersion, retry]);

  useEffect(() => {
    const controller = new AbortController();
    getServiceMonitoringOverview(service.id, environmentId, controller.signal)
      .then((data) => {
        if (!controller.signal.aborted)
          setMonitoring(data.checks ? { data } : { error: true });
      })
      .catch(() => {
        if (!controller.signal.aborted) setMonitoring({ error: true });
      });
    return () => controller.abort();
  }, [service.id, environmentId, refreshVersion, retry]);

  const incoming = rankings.consumers?.data;
  const outgoing = rankings.dependencies?.data;
  const discovery = incoming?.discoveryInsights ?? service.discoveryInsights;
  const summary = discovery?.consumerInsights;
  const discoveredAt = discovery?.lastDiscoveredAt;
  return (
    <div className="service-cockpit">
      <div className="cockpit-kpis">
        <MetricCard
          title="Total discoveries"
          domain="discovery"
          icon={<Radar size={16} />}
          value={
            discovery ? BigInt(discovery.discoveryCount).toLocaleString() : "—"
          }
        >
          All recorded activity
        </MetricCard>
        <MetricCard
          title="Known consumers"
          domain="relationships"
          icon={<Users size={16} />}
          value={summary ? summary.knownConsumerCount.toLocaleString() : "—"}
        >
          {incoming?.totals &&
            incoming.pagination.total > 0 &&
            incoming.totals.registered.toLocaleString() +
              " registered \u00b7 " +
              incoming.totals.external.toLocaleString() +
              " external"}
        </MetricCard>
        <MetricCard
          title="Last discovered"
          domain="identification"
          icon={<Clock size={16} />}
          value={
            discoveredAt ? (
              <Tooltip label={formatTimestamp(discoveredAt)}>
                <time tabIndex={0} dateTime={discoveredAt}>
                  {discoveryRelativeTime(discoveredAt, now, false)}
                </time>
              </Tooltip>
            ) : discovery?.trackingEnabled &&
              discovery.discoveryCount === "0" ? (
              "Never"
            ) : (
              "No data"
            )
          }
        >
          {discovery?.trackingEnabled === false
            ? "Discovery tracking disabled"
            : discoveredAt &&
                discovery?.activityStatus &&
                discovery.activityStatus !== "NEVER_DISCOVERED"
              ? discoveryActivityLabels[discovery.activityStatus]
              : discovery?.trackingEnabled && discovery.discoveryCount === "0"
                ? "No discovery activity recorded"
                : undefined}
        </MetricCard>
      </div>
      <section
        className="cockpit-stack cockpit-discovery"
        aria-label="Discovery & Relationships"
      >
        <h2>Discovery &amp; Relationships</h2>
        <RankedServices
          page={incoming}
          direction="consumers"
          now={now}
          onAll={() => onRelationships("consumers")}
          onNavigate={onNavigate}
          serviceHref={serviceHref}
          error={rankings.consumers?.error}
          onRetry={retryLoad}
          available={hasDiscovery}
        />
        <RankedServices
          page={outgoing}
          direction="dependencies"
          now={now}
          onAll={() => onRelationships("dependencies")}
          onTopology={onTopology}
          onNavigate={onNavigate}
          serviceHref={serviceHref}
          error={rankings.dependencies?.error}
          onRetry={retryLoad}
          available={hasDiscovery}
        />
        <ConsumerIdentificationChart insights={summary} />
        {expanded && (
          <CompactCard
            title="Recent activity"
            action={<ArrowLink onClick={onEvents}>View all events</ArrowLink>}
          >
            {activity.error ? (
              <Alert tone="danger" title="Unable to load recent events">
                <Button size="sm" onClick={retryLoad}>
                  Retry
                </Button>
              </Alert>
            ) : !activity.data ? (
              <Skeleton
                className="cockpit-skeleton"
                aria-label="Loading recent activity"
              />
            ) : activity.data.length ? (
              <ul className="cockpit-events">
                {activity.data.map((event) => {
                  const EventIcon = event.type.startsWith("incident.")
                    ? TriangleAlert
                    : event.type.startsWith("health.")
                      ? Activity
                      : Boxes;
                  return (
                    <li key={event.id}>
                      <EventIcon size={14} aria-hidden="true" />
                      <span
                        title={event.message || formatEventType(event.type)}
                      >
                        {event.message || formatEventType(event.type)}
                      </span>
                      {event.metadata?.severity && (
                        <StatusIndicator
                          domain="severity"
                          status={event.metadata.severity}
                        />
                      )}
                      {event.timestamp && (
                        <time
                          title={formatTimestamp(event.timestamp)}
                          dateTime={event.timestamp}
                        >
                          {discoveryRelativeTime(event.timestamp, now, false)}
                        </time>
                      )}
                    </li>
                  );
                })}
              </ul>
            ) : (
              <EmptyState
                variant="inline"
                text="No events recorded for this service in the selected scope."
              />
            )}
          </CompactCard>
        )}
      </section>
      <section
        className="cockpit-stack cockpit-infrastructure"
        aria-label="Infrastructure & Health"
      >
        <h2>Infrastructure &amp; Health</h2>
        {inventory && (
          <CompactCard
            title="Service inventory"
            domain="infrastructure"
            action={
              onInstances && (
                <ArrowLink onClick={onInstances}>View instances</ArrowLink>
              )
            }
          >
            <dl className="cockpit-inventory">
              {[
                {
                  label: "Environments",
                  count: inventory.environments,
                  Icon: Layers,
                },
                {
                  label: "Instances",
                  count: inventory.instances,
                  Icon: Server,
                },
                { label: "Endpoints", count: inventory.endpoints, Icon: Plug },
              ].map(({ label, count, Icon }) => (
                <div key={label}>
                  <dt>{label}</dt>
                  <dd>
                    <Icon size={16} aria-hidden="true" />
                    {count.toLocaleString()}
                  </dd>
                </div>
              ))}
            </dl>
          </CompactCard>
        )}
        <AvailabilityCard
          availability={availability}
          state={availabilityState}
          onRetry={onRetryAvailability}
          monitoring={expanded ? monitoring.data : undefined}
          onHealth={onHealth}
        />
        <MonitoringCard
          resource={monitoring}
          status={service.healthStatus ?? "Unknown"}
          now={now}
          onHealth={onHealth}
          onConfigure={expanded ? onConfigure : undefined}
          onRetry={retryLoad}
          expanded={expanded}
        />
        {expanded && onIncidents && (
          <CompactCard
            title="Recent incidents"
            action={<ArrowLink onClick={onIncidents}>View incidents</ArrowLink>}
          >
            {incidents.error ? (
              <Alert tone="danger" title="Unable to load recent incidents">
                <Button size="sm" onClick={retryLoad}>
                  Retry
                </Button>
              </Alert>
            ) : !incidents.data ? (
              <Skeleton
                className="cockpit-skeleton"
                aria-label="Loading recent incidents"
              />
            ) : incidents.data.length ? (
              <ul className="cockpit-section-list">
                {incidents.data.map((incident) => (
                  <li key={incident.id}>
                    <span>{incident.reason}</span>
                    <StatusIndicator
                      domain="incident"
                      status={incident.state}
                    />
                  </li>
                ))}
              </ul>
            ) : (
              <EmptyState variant="inline" text="No incidents in this scope." />
            )}
          </CompactCard>
        )}
      </section>
    </div>
  );
}
