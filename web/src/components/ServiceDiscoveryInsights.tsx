import { Info, Network } from "lucide-react";
import { lazy, Suspense, useEffect, useState } from "react";
import {
  listConsumerRelationships,
  type ConsumerInsights,
  type ConsumerRelationshipPage,
  type DiscoveryInsights,
} from "../api";
import {
  discoveryActivityLabels,
  discoveryRelativeTime,
} from "../lib/discovery-insights";
import { formatTimestamp } from "../utils/format";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DialogTrigger,
  IconButton,
  Tooltip,
} from "./ui";
import { ConsumerRelationships } from "./ConsumerRelationships";
import "./service-topology.css";

const ServiceTopologyDialog = lazy(() => import("./ServiceTopologyDialog"));

const explanation =
  "Discovery activity represents successful service resolution requests processed by Alauda. It does not measure actual service traffic or requests made directly to service instances.";

export function ServiceDiscoveryInsights({
  insights,
  now,
  service,
  environment,
  onNavigate,
}: {
  insights: DiscoveryInsights;
  now: number;
  service: string;
  environment?: string;
  onNavigate: (id: string) => void;
}) {
  const { trackingEnabled, lastDiscoveredAt, discoveryCount, activityStatus } =
    insights;
  const [direction, setDirection] = useState<"consumers" | "dependencies">(
    "consumers",
  );
  const [search, setSearch] = useState("");
  const [sort, setSort] = useState("recent");
  const [kind, setKind] = useState("");
  const [page, setPage] = useState(1);
  const [retry, setRetry] = useState(0);
  const [topologyOpen, setTopologyOpen] = useState(false);
  const [loadedSummary, setLoadedSummary] = useState<ConsumerInsights>();
  const summary = loadedSummary ?? insights.consumerInsights;
  const [response, setResponse] = useState<{
    key: string;
    result?: ConsumerRelationshipPage;
    error?: string;
  }>();
  const params = new URLSearchParams({
    page: String(page),
    pageSize: "10",
    sort,
  });
  if (environment) params.set("environment", environment);
  if (search.trim()) params.set("search", search.trim());
  if (direction === "consumers" && kind) params.set("consumerType", kind);
  const query = params.toString();
  const key = `${direction}?${query}`;
  const current = response?.key === key ? response : undefined;

  useEffect(() => {
    const controller = new AbortController();
    const wait = window.setTimeout(
      () => {
        void listConsumerRelationships(
          service,
          direction,
          new URLSearchParams(query),
          controller.signal,
        )
          .then((result) => {
            if (controller.signal.aborted) return;
            const lastPage = Math.max(
              1,
              Math.ceil(result.pagination.total / result.pagination.pageSize),
            );
            if (page > lastPage) {
              setPage(lastPage);
              return;
            }
            setLoadedSummary(result.discoveryInsights.consumerInsights);
            setResponse({ key, result });
          })
          .catch((error: unknown) => {
            if (!controller.signal.aborted) {
              setResponse((previous) => ({
                key,
                result: previous?.key === key ? previous.result : undefined,
                error:
                  error instanceof Error
                    ? error.message
                    : "Unable to load consumer insights.",
              }));
            }
          });
      },
      search ? 250 : 0,
    );
    return () => {
      window.clearTimeout(wait);
      controller.abort();
    };
  }, [
    service,
    direction,
    query,
    page,
    key,
    search,
    retry,
    discoveryCount,
    lastDiscoveredAt,
    trackingEnabled,
    insights.consumerInsights?.trackingEnabled,
  ]);

  return (
    <>
      <section
        className="service-discovery-insights"
        aria-label="Discovery Insights"
      >
        <header>
          <h3>Discovery Insights</h3>
          <IconButton
            label="About discovery activity"
            title={explanation}
            variant="ghost"
          >
            <Info aria-hidden="true" />
          </IconButton>
        </header>
        {!trackingEnabled && (
          <p className="service-discovery-note">
            Discovery tracking disabled.
            {lastDiscoveredAt
              ? " The values below reflect activity recorded before tracking was disabled."
              : ""}
          </p>
        )}
        <dl>
          <div>
            <dt>Last discovered</dt>
            <dd>
              {lastDiscoveredAt ? (
                <Tooltip label={formatTimestamp(lastDiscoveredAt)}>
                  <time dateTime={lastDiscoveredAt} tabIndex={0}>
                    {discoveryRelativeTime(lastDiscoveredAt, now, false)}
                  </time>
                </Tooltip>
              ) : trackingEnabled ? (
                "Never"
              ) : (
                "—"
              )}
            </dd>
            {activityStatus && (
              <small>{discoveryActivityLabels[activityStatus]}</small>
            )}
          </div>
          <div>
            <dt>Total discoveries</dt>
            <dd className="service-discovery-total">
              {BigInt(discoveryCount).toLocaleString()}
            </dd>
          </div>
          <div>
            <dt>Known consumers</dt>
            <dd>
              {summary ? summary.knownConsumerCount.toLocaleString() : "—"}
            </dd>
          </div>
        </dl>
      </section>
      <ConsumerRelationships
        topology={
          <Dialog open={topologyOpen} onOpenChange={setTopologyOpen}>
            <DialogTrigger asChild>
              <Button size="sm" className="topology-trigger">
                <Network size={14} aria-hidden="true" /> View topology
              </Button>
            </DialogTrigger>
            {topologyOpen && (
              <Suspense
                fallback={
                  <DialogContent size="lg" className="topology-dialog">
                    <header className="topology-header">
                      <div>
                        <DialogTitle>Service topology</DialogTitle>
                        <DialogDescription>Loading topology…</DialogDescription>
                      </div>
                    </header>
                  </DialogContent>
                }
              >
                <ServiceTopologyDialog
                  service={service}
                  environment={environment}
                  onNavigate={(id) => {
                    setTopologyOpen(false);
                    onNavigate(id);
                  }}
                />
              </Suspense>
            )}
          </Dialog>
        }
        direction={direction}
        onDirection={(value) => {
          setPage(1);
          setSearch("");
          setDirection(value);
        }}
        search={search}
        sort={sort}
        kind={kind}
        onSearch={(value) => {
          setPage(1);
          setSearch(value);
        }}
        onSort={(value) => {
          setPage(1);
          setSort(value);
        }}
        onKind={(value) => {
          setPage(1);
          setKind(value);
        }}
        onPage={setPage}
        now={now}
        result={current?.result}
        summary={summary}
        error={current?.error ?? ""}
        retry={() => setRetry((value) => value + 1)}
        onNavigate={onNavigate}
      />
    </>
  );
}
