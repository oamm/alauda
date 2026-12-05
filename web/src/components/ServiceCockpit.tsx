import { useEffect, useState, type ReactNode } from "react";
import {
  Activity,
  Boxes,
  TriangleAlert,
  ArrowRight,
  Clock,
  Info,
  Network,
  Radar,
  Users,
} from "lucide-react";
import {
  getServiceMonitoringOverview,
  listConsumerRelationships,
  listEvents,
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

function CompactCard({
  title,
  action,
  children,
}: {
  title: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="cockpit-card" aria-label={title}>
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
  children,
}: {
  title: string;
  icon: ReactNode;
  value: ReactNode;
  children: ReactNode;
}) {
  return (
    <CompactCard title={title} action={icon}>
      <div className="cockpit-value">{value}</div>
      <div className="cockpit-meta">{children}</div>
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
  error?: boolean;
  onRetry: () => void;
  available: boolean;
}) {
  const incoming = direction === "consumers";
  const maximum = BigInt(page?.items[0]?.discoveryCount ?? 0);
  return (
    <CompactCard
      title={incoming ? "Top 5 consumers" : "Discovered services"}
      action={
        <ArrowLink onClick={onAll}>
          {incoming && page
            ? `View all ${page.pagination.total.toLocaleString()} consumers`
            : incoming
              ? "View all consumers"
              : "View all"}
        </ArrowLink>
      }
    >
      <p className="cockpit-meta">Ranked by discovery count</p>
      {error ? (
        <Alert tone="danger" title="Unable to load relationships">
          <Button size="sm" onClick={onRetry}>
            Retry
          </Button>
        </Alert>
      ) : !page && available ? (
        <Skeleton className="cockpit-skeleton" aria-label="Loading rankings" />
      ) : page?.items.length ? (
        <ol className="cockpit-ranked">
          {page.items.slice(0, 5).map((item, index) => (
            <li
              key={JSON.stringify([
                item.serviceId,
                item.consumerName,
                item.consumerNamespace,
              ])}
            >
              {incoming && (
                <span className="cockpit-rank" aria-label={`Rank ${index + 1}`}>
                  {index + 1}
                </span>
              )}
              <div className="cockpit-ranked-body">
                <div className="cockpit-rank-row">
                  <RelationshipIdentity
                    item={item}
                    direction={direction}
                    onNavigate={onNavigate}
                  />
                  <strong>
                    {BigInt(item.discoveryCount).toLocaleString()}
                  </strong>
                </div>
                <small>
                  {incoming &&
                    `${item.consumerType === "REGISTERED" ? "Registered" : "External"} · `}
                  <time
                    title={formatTimestamp(item.lastDiscoveredAt)}
                    dateTime={item.lastDiscoveredAt}
                  >
                    {discoveryRelativeTime(item.lastDiscoveredAt, now, false)}
                  </time>
                </small>
                {incoming && maximum > 0n && (
                  <progress
                    aria-label={`${item.consumerName} discoveries relative to the leading consumer`}
                    value={Number(
                      (BigInt(item.discoveryCount) * 10000n) / maximum,
                    )}
                    max={10000}
                  />
                )}
              </div>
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
      {page && page.pagination.total > 5 && (
        <p className="cockpit-meta">
          Showing top 5 of {page.pagination.total.toLocaleString()}{" "}
          {incoming ? "consumers" : "services"}
        </p>
      )}
      {onTopology && (
        <Button size="sm" variant="link" onClick={onTopology}>
          <Network size={14} aria-hidden="true" /> View topology
        </Button>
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
  const hint =
    "Identified discoveries divided by identified, unidentified, and unattributed discoveries in this scope. Historical unclassified discoveries are excluded.";
  const label = values
    .map(
      ([name, value]) =>
        `${BigInt(value).toLocaleString()} ${name.toLowerCase()}${total ? ` (${(Number((BigInt(value) * 10000n) / total) / 100).toLocaleString()}%)` : ""}`,
    )
    .join(", ");
  return (
    <CompactCard
      title="Consumer identification"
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
        <Tooltip label={label || "No data"}>
          <div
            className="cockpit-donut"
            tabIndex={0}
            role="img"
            aria-label={label || "No data"}
          >
            <svg viewBox="0 0 96 96" aria-hidden="true">
              <circle cx="48" cy="48" r="41" />
              <circle
                className="cockpit-donut-value"
                cx="48"
                cy="48"
                r="41"
                pathLength="100"
                strokeDasharray={`${percent ?? 0} 100`}
              />
            </svg>
            <strong data-empty={percent === undefined}>
              {percent === undefined
                ? "No data"
                : `${percent.toLocaleString()}%`}
            </strong>
          </div>
        </Tooltip>
        <ul>
          {values
            .filter(([name, value]) => name !== "Unattributed" || value !== "0")
            .map(([name, value]) => (
              <li key={name} data-identified={name === "Identified"}>
                <span />
                <strong>{BigInt(value).toLocaleString()}</strong> {name}
              </li>
            ))}
        </ul>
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
  const description = `${label}: ${observed.toFixed(2)}% observed availability, ${coverage.toFixed(2)}% coverage`;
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
    ["24 hours", availability.availability24h],
    ["7 days", availability.availability7d],
    ["30 days", availability.availability30d],
  ] as const;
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
            {windows.map(([label, data], index) => (
              <div key={label}>
                <div className="cockpit-rank-row">
                  <dt>{label}</dt>
                  <dd>
                    {data?.observedAvailabilityPercent == null
                      ? "No data"
                      : `${data.observedAvailabilityPercent.toFixed(2)}%`}
                  </dd>
                </div>
                {index === 0 && monitoring?.timeline?.length ? (
                  <AvailabilityTimeline timeline={monitoring.timeline} />
                ) : null}
                {index > 0 &&
                  data?.observedAvailabilityPercent != null &&
                  data.monitoringCoveragePercent != null && (
                    <CoverageTrack
                      label={label}
                      observed={data.observedAvailabilityPercent}
                      coverage={data.monitoringCoveragePercent}
                    />
                  )}
                {data?.monitoringCoveragePercent != null && (
                  <dd className="cockpit-meta">
                    {data.monitoringCoveragePercent > 0 &&
                    data.monitoringCoveragePercent < 0.1
                      ? "<0.1"
                      : data.monitoringCoveragePercent.toFixed(1)}
                    % coverage
                  </dd>
                )}
              </div>
            ))}
          </dl>
          {windows.every(
            ([, data]) => data?.observedAvailabilityPercent == null,
          ) &&
            !monitoring?.timeline?.length && (
              <EmptyState
                variant="inline"
                text="No monitoring history available."
              />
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
}: {
  resource: Resource<ServiceMonitoringOverview>;
  status: string;
  now: number;
  onHealth: () => void;
  onConfigure?: () => void;
  onRetry: () => void;
}) {
  const { data, error } = resource;
  const total = Object.values(data?.checks ?? {}).reduce(
    (all, count) => all + count,
    0,
  );
  const samples = data?.durations ?? [];
  return (
    <CompactCard
      title="Monitoring"
      action={<ArrowLink onClick={onHealth}>View health</ArrowLink>}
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
        <>
          <EmptyState variant="inline" text="No health checks configured." />
          {onConfigure && (
            <Button size="sm" onClick={onConfigure}>
              Configure health checks
            </Button>
          )}
        </>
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
  onConfigure,
  refreshVersion,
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
  onConfigure?: () => void;
  refreshVersion: number;
}) {
  const hasDiscovery = Boolean(service.discoveryInsights);
  const [rankings, setRankings] = useState<
    Partial<Record<RelationshipDirection, Resource<ConsumerRelationshipPage>>>
  >({});
  const [activity, setActivity] = useState<Resource<EventRecord[]>>({});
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
          icon={<Radar size={16} />}
          value={
            discovery ? BigInt(discovery.discoveryCount).toLocaleString() : "—"
          }
        >
          All recorded activity
          <br />
          Historical data unavailable
        </MetricCard>
        <MetricCard
          title="Known consumers"
          icon={<Users size={16} />}
          value={summary ? summary.knownConsumerCount.toLocaleString() : "—"}
        >
          {incoming?.totals && (
            <div>
              {incoming.totals.registered.toLocaleString()} registered ·{" "}
              {incoming.totals.external.toLocaleString()} external
            </div>
          )}
          <ArrowLink onClick={() => onRelationships("consumers")}>
            View relationships
          </ArrowLink>
        </MetricCard>
        <MetricCard
          title="Last discovered"
          icon={<Clock size={16} />}
          value={
            discoveredAt ? (
              <Tooltip label={formatTimestamp(discoveredAt)}>
                <time tabIndex={0} dateTime={discoveredAt}>
                  {discoveryRelativeTime(discoveredAt, now, false)}
                </time>
              </Tooltip>
            ) : discovery?.trackingEnabled ? (
              "Never discovered"
            ) : (
              "No data"
            )
          }
        >
          {discovery?.trackingEnabled === false
            ? "Discovery tracking disabled"
            : discovery?.activityStatus
              ? discoveryActivityLabels[discovery.activityStatus]
              : "Registry discovery activity"}
        </MetricCard>
      </div>
      <div className="cockpit-columns">
        <div className="cockpit-column">
          <RankedServices
            page={incoming}
            direction="consumers"
            now={now}
            onAll={() => onRelationships("consumers")}
            onNavigate={onNavigate}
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
            error={rankings.dependencies?.error}
            onRetry={retryLoad}
            available={hasDiscovery}
          />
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
        </div>
        <div className="cockpit-column">
          <ConsumerIdentificationChart insights={summary} />
          <AvailabilityCard
            availability={availability}
            state={availabilityState}
            onRetry={onRetryAvailability}
            monitoring={monitoring.data}
            onHealth={onHealth}
          />
          <MonitoringCard
            resource={monitoring}
            status={service.healthStatus ?? "Unknown"}
            now={now}
            onHealth={onHealth}
            onConfigure={onConfigure}
            onRetry={retryLoad}
          />
        </div>
      </div>
    </div>
  );
}
