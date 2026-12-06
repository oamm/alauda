import { Network } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import {
  listConsumerRelationships,
  type ConsumerRelationshipPage,
  type DiscoveryInsights,
} from "../api";
import {
  readTimeZone,
  resolveTimeRange,
  timeZoneName,
  type TimeRange,
  type TimeZone,
} from "../lib/time-range";
import { ConsumerRelationships } from "./ConsumerRelationships";
import type { RelationshipDirection } from "./RelationshipIdentity";
import { Button } from "./ui";
import { TimeRangePicker } from "./ui/time-range-picker";

export function ServiceRelationshipsPanel({
  insights,
  now,
  refreshVersion,
  service,
  environment,
  direction,
  onDirection,
  onNavigate,
  serviceHref,
  onTopology,
}: {
  insights?: DiscoveryInsights;
  now: number;
  refreshVersion: number;
  service: string;
  environment?: string;
  direction: RelationshipDirection;
  onDirection: (value: RelationshipDirection) => void;
  onNavigate: (id: string) => void;
  serviceHref?: (id: string) => string;
  onTopology: () => void;
}) {
  const [search, setSearch] = useState("");
  const [sort, setSort] = useState("recent");
  const [kind, setKind] = useState("");
  const [position, setPosition] = useState<{
    direction: RelationshipDirection;
    page: number;
  }>({ direction, page: 1 });
  const page = position.direction === direction ? position.page : 1;
  const [pageSize, setPageSize] = useState(25);
  const [retry, setRetry] = useState(0);
  const [range, setRange] = useState<TimeRange>({ type: "all" });
  const [zone, setZone] = useState<TimeZone>(() => readTimeZone(null));
  const bounds = useMemo(
    () => resolveTimeRange(range, timeZoneName(zone), new Date()),
    [range, zone, retry, refreshVersion],
  );
  const [counts, setCounts] = useState<
    Partial<Record<RelationshipDirection, number>>
  >({});
  const [response, setResponse] = useState<{
    key: string;
    result?: ConsumerRelationshipPage;
    error?: string;
  }>();
  const params = new URLSearchParams({
    page: String(page),
    pageSize: String(pageSize),
    sort,
  });
  if (environment) params.set("environment", environment);
  if (search.trim()) params.set("search", search.trim());
  if (direction === "consumers" && kind) params.set("consumerType", kind);
  if (bounds.from) params.set("observedFrom", bounds.from);
  if (bounds.to) params.set("observedTo", bounds.to);
  const query = params.toString();
  const key = `${direction}?${query}`;
  const current = response?.key === key ? response : undefined;
  const filtered = Boolean(
    search.trim() ||
    (direction === "consumers" && kind) ||
    range.type !== "all",
  );

  useEffect(() => {
    const controller = new AbortController();
    const timer = window.setTimeout(
      () => {
        listConsumerRelationships(
          service,
          direction,
          new URLSearchParams(query),
          controller.signal,
        )
          .then((result) => {
            if (controller.signal.aborted) return;
            const last = Math.max(
              1,
              Math.ceil(result.pagination.total / result.pagination.pageSize),
            );
            if (page > last) {
              setPosition({ direction, page: last });
              return;
            }
            if (!filtered)
              setCounts((current) => ({
                ...current,
                [direction]: result.pagination.total,
              }));
            setResponse({ key, result });
          })
          .catch((error: unknown) => {
            if (!controller.signal.aborted)
              setResponse({
                key,
                error:
                  error instanceof Error
                    ? error.message
                    : "Unable to load discovery relationships.",
              });
          });
      },
      search.trim() ? 250 : 0,
    );
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [
    service,
    direction,
    query,
    key,
    search,
    page,
    retry,
    refreshVersion,
    filtered,
    insights?.lastDiscoveredAt,
  ]);

  const other = direction === "consumers" ? "dependencies" : "consumers";
  const otherCount = counts[other];
  useEffect(() => {
    if (otherCount != null) return;
    const controller = new AbortController();
    const query = new URLSearchParams({ pageSize: "1" });
    if (environment) query.set("environment", environment);
    listConsumerRelationships(service, other, query, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted)
          setCounts((current) => ({
            ...current,
            [other]: result.pagination.total,
          }));
      })
      .catch(() => undefined);
    return () => controller.abort();
  }, [service, environment, other, otherCount]);

  const resetPage = () => setPosition({ direction, page: 1 });
  return (
    <ConsumerRelationships
      topology={
        <Button size="sm" className="topology-trigger" onClick={onTopology}>
          <Network size={14} aria-hidden="true" /> View topology
        </Button>
      }
      direction={direction}
      onDirection={(value) => {
        setPosition({ direction: value, page: 1 });
        setSearch("");
        onDirection(value);
      }}
      counts={{
        ...counts,
        consumers:
          counts.consumers ?? insights?.consumerInsights?.knownConsumerCount,
      }}
      search={search}
      sort={sort}
      kind={kind}
      onSearch={(value) => {
        resetPage();
        setSearch(value);
      }}
      onSort={(value) => {
        resetPage();
        setSort(value);
      }}
      onKind={(value) => {
        resetPage();
        setKind(value);
      }}
      onPage={(value) => setPosition({ direction, page: value })}
      pageSize={pageSize}
      onPageSize={(value) => {
        resetPage();
        setPageSize(value);
      }}
      now={now}
      timeRange={
        <TimeRangePicker
          value={range}
          zone={zone}
          allowAllTime
          onChange={(value, nextZone) => {
            resetPage();
            setRange(value);
            setZone(nextZone);
          }}
        />
      }
      filteredByTime={range.type !== "all"}
      result={current?.result}
      summary={
        current?.result?.discoveryInsights.consumerInsights ??
        insights?.consumerInsights
      }
      error={current?.error ?? ""}
      retry={() => setRetry((value) => value + 1)}
      onNavigate={onNavigate}
      serviceHref={serviceHref}
    />
  );
}
