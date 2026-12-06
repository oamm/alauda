import { Info } from "lucide-react";
import type { ReactNode } from "react";
import type { ConsumerInsights, ConsumerRelationshipPage } from "../api";
import { discoveryRelativeTime } from "../lib/discovery-insights";
import { formatTimestamp } from "../utils/format";
import {
  RelationshipIdentity,
  type RelationshipDirection,
} from "./RelationshipIdentity";
import {
  Alert,
  Button,
  EmptyState,
  IconButton,
  Pagination,
  SearchInput,
  Select,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Tooltip,
} from "./ui";

export const consumerExplanation =
  "Consumer identities are self-reported. Discovery relationships indicate successful service resolution through Alauda, not verified application traffic or runtime dependencies.";

export function identificationCoverage(insights: ConsumerInsights) {
  const identified = BigInt(insights.identifiedDiscoveryCount);
  const eligible =
    identified +
    BigInt(insights.unidentifiedDiscoveryCount) +
    BigInt(insights.unattributedDiscoveryCount);
  return eligible === 0n
    ? undefined
    : Number((identified * 1000n + eligible / 2n) / eligible) / 10;
}

type Props = {
  topology: ReactNode;
  direction: RelationshipDirection;
  onDirection: (value: RelationshipDirection) => void;
  counts: Partial<Record<RelationshipDirection, number>>;
  search: string;
  sort: string;
  kind: string;
  onSearch: (value: string) => void;
  onSort: (value: string) => void;
  onKind: (value: string) => void;
  pageSize: number;
  onPageSize: (value: number) => void;
  onPage: (value: number) => void;
  timeRange: ReactNode;
  filteredByTime: boolean;
  now: number;
  result?: ConsumerRelationshipPage;
  summary?: ConsumerInsights;
  error: string;
  retry: () => void;
  onNavigate: (id: string) => void;
  serviceHref?: (id: string) => string;
};

export function ConsumerRelationships(props: Props) {
  const { result, summary, direction, counts } = props;
  const incoming = direction === "consumers";
  const title = incoming ? "Consumers" : "Discovered services";
  const tabLabel = (name: string, key: RelationshipDirection) =>
    counts[key] == null ? name : `${name} (${counts[key]?.toLocaleString()})`;
  const totals = result?.totals;
  let emptyMessage = "No observed discoveries by this service.";
  if (props.search.trim() || (incoming && props.kind) || props.filteredByTime)
    emptyMessage = "No matching discovery relationships.";
  else if (incoming && summary?.trackingEnabled === false)
    emptyMessage = "No historical consumer relationships are available.";
  else if (incoming && result?.discoveryInsights.discoveryCount === "0")
    emptyMessage = "No discovery activity recorded.";
  else if (incoming)
    emptyMessage =
      "No identified consumers. Applications can optionally identify themselves during discovery.";
  const page = result?.pagination;

  const content = (
    <>
      {summary?.trackingEnabled === false && (
        <EmptyState
          variant="inline"
          text="Consumer tracking is disabled. Historical consumer information remains available."
        />
      )}
      {incoming && summary && summary.unattributedDiscoveryCount !== "0" && (
        <Alert
          tone="warning"
          title="Some discoveries reached a consumer attribution limit."
        >
          Service discovery continues to operate normally.
        </Alert>
      )}
      <div className="service-consumer-filters">
        <SearchInput
          aria-label={
            incoming ? "Search consumers" : "Search discovered services"
          }
          placeholder={
            incoming ? "Search consumers..." : "Search discovered services..."
          }
          value={props.search}
          onChange={(event) => props.onSearch(event.target.value)}
        />
        {incoming && (
          <Select
            aria-label="Filter consumer classification"
            value={props.kind}
            onChange={(event) => props.onKind(event.target.value)}
          >
            <option value="">All consumers</option>
            <option value="REGISTERED">Registered</option>
            <option value="EXTERNAL">External</option>
          </Select>
        )}
        {props.timeRange}
        <Select
          aria-label="Sort discovery relationships"
          value={props.sort}
          onChange={(event) => props.onSort(event.target.value)}
        >
          <option value="recent">Most recent</option>
          <option value="count">Most discoveries</option>
          <option value="name">Name</option>
        </Select>
      </div>
      {props.filteredByTime && (
        <p className="cockpit-meta">
          Time range filters the last observation. Discovery counts are
          cumulative.
        </p>
      )}
      {props.error && (
        <Alert tone="danger" title="Unable to load discovery relationships">
          {props.error}{" "}
          <Button variant="link" onClick={props.retry}>
            Retry
          </Button>
        </Alert>
      )}
      {!result && !props.error && (
        <div
          role="status"
          aria-label="Loading discovery relationships"
          className="service-consumer-skeleton"
        >
          {[0, 1, 2].map((row) => (
            <Skeleton key={row} />
          ))}
        </div>
      )}
      {result &&
        page &&
        (result.items.length ? (
          <>
            <Table aria-label={title} className="service-consumer-table">
              <TableHeader>
                <TableRow>
                  <TableHead
                    aria-sort={props.sort === "name" ? "ascending" : undefined}
                  >
                    {incoming ? "Consumer" : "Service"}
                  </TableHead>
                  <TableHead>Type</TableHead>
                  <TableHead
                    aria-sort={
                      props.sort === "recent" ? "descending" : undefined
                    }
                  >
                    Last discovered
                  </TableHead>
                  <TableHead
                    numeric
                    aria-sort={
                      props.sort === "count" ? "descending" : undefined
                    }
                  >
                    Discoveries
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {result.items.map((item) => (
                  <TableRow
                    key={JSON.stringify([
                      item.serviceId,
                      item.consumerName,
                      item.consumerNamespace,
                    ])}
                  >
                    <TableCell>
                      <RelationshipIdentity
                        item={item}
                        direction={direction}
                        onNavigate={props.onNavigate}
                        serviceHref={props.serviceHref}
                      />
                      {item.consumerNamespace && (
                        <small title={item.consumerNamespace}>
                          {item.consumerNamespace}
                        </small>
                      )}
                    </TableCell>
                    <TableCell>
                      <span
                        className="relationship-classification"
                        data-external={item.consumerType === "EXTERNAL"}
                      >
                        {item.consumerType === "EXTERNAL"
                          ? "External"
                          : "Registered"}
                      </span>
                    </TableCell>
                    <TableCell>
                      <Tooltip
                        label={`First discovered: ${formatTimestamp(item.firstDiscoveredAt)}. Last discovered: ${formatTimestamp(item.lastDiscoveredAt)}.`}
                      >
                        <time dateTime={item.lastDiscoveredAt} tabIndex={0}>
                          {discoveryRelativeTime(
                            item.lastDiscoveredAt,
                            props.now,
                            true,
                          )}
                        </time>
                      </Tooltip>
                    </TableCell>
                    <TableCell numeric>
                      {BigInt(item.discoveryCount).toLocaleString()}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            {page.total > page.pageSize ? (
              <Pagination
                mode="cursor"
                compact
                page={page.page}
                range={`Showing ${(page.page - 1) * page.pageSize + 1}–${(page.page - 1) * page.pageSize + result.items.length} of ${page.total.toLocaleString()}`}
                canPrevious={page.page > 1}
                canNext={page.page * page.pageSize < page.total}
                onPrevious={() => props.onPage(page.page - 1)}
                onNext={() => props.onPage(page.page + 1)}
                pageSizeControl={
                  <Select
                    aria-label="Rows per page"
                    value={String(props.pageSize)}
                    onChange={(event) =>
                      props.onPageSize(Number(event.target.value))
                    }
                  >
                    {[10, 25, 50, 100].map((size) => (
                      <option key={size} value={size}>
                        {size} per page
                      </option>
                    ))}
                  </Select>
                }
              />
            ) : (
              <p className="service-consumer-range">
                Showing {page.total.toLocaleString()} of{" "}
                {page.total.toLocaleString()}
              </p>
            )}
          </>
        ) : (
          <EmptyState variant="inline" text={emptyMessage} />
        ))}
    </>
  );

  return (
    <section
      className="service-discovery-insights service-consumer-relationships"
      aria-label="Discovery relationships"
    >
      <header>
        <h3>Discovery relationships</h3>
        <IconButton
          label="About consumer identities"
          title={consumerExplanation}
          variant="ghost"
        >
          <Info aria-hidden="true" />
        </IconButton>
        {props.topology}
      </header>
      {page && (
        <dl
          className="relationship-summary"
          aria-label="Matching relationships"
        >
          <div>
            <dt>{incoming ? "Known consumers" : "Discovered services"}</dt>
            <dd>{page.total.toLocaleString()}</dd>
          </div>
          {totals && incoming && (
            <>
              <div>
                <dt>Registered consumers</dt>
                <dd>{totals.registered.toLocaleString()}</dd>
              </div>
              <div>
                <dt>External consumers</dt>
                <dd>{totals.external.toLocaleString()}</dd>
              </div>
            </>
          )}
          {totals && (
            <div>
              <dt>Cumulative discoveries</dt>
              <dd>{BigInt(totals.discoveries).toLocaleString()}</dd>
            </div>
          )}
        </dl>
      )}
      <Tabs
        value={direction}
        onValueChange={(value) =>
          props.onDirection(value === "dependencies" ? value : "consumers")
        }
      >
        <TabsList
          className="relationship-segments"
          aria-label="Discovery relationship direction"
        >
          <TabsTrigger value="consumers">
            {tabLabel("Consumers", "consumers")}
          </TabsTrigger>
          <TabsTrigger value="dependencies">
            {tabLabel("Discovered services", "dependencies")}
          </TabsTrigger>
        </TabsList>
        <TabsContent value={direction} className="service-consumer-panel">
          {content}
        </TabsContent>
      </Tabs>
    </section>
  );
}
