import { Info } from "lucide-react";
import type { ReactNode } from "react";
import type { ConsumerInsights, ConsumerRelationshipPage } from "../api";
import { discoveryRelativeTime } from "../lib/discovery-insights";
import { formatTimestamp } from "../utils/format";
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
const coverageExplanation =
  "Identified discoveries divided by identified, unidentified, and unattributed discoveries. Historical unclassified discoveries are excluded.";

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

function ConsumerCoverage({ insights }: { insights: ConsumerInsights }) {
  const coverage = identificationCoverage(insights);
  return (
    <div className="service-consumer-coverage">
      <header>
        <h4>Consumer identification</h4>
        <IconButton
          label="About identification coverage"
          title={coverageExplanation}
          variant="ghost"
        >
          <Info aria-hidden="true" />
        </IconButton>
        <strong>
          {coverage === undefined ? "—" : `${coverage.toLocaleString()}%`}
        </strong>
      </header>
      {coverage !== undefined && (
        <progress
          aria-label="Consumer identification coverage"
          max={100}
          value={coverage}
        />
      )}
      <div className="service-consumer-counts">
        <span>
          {BigInt(insights.identifiedDiscoveryCount).toLocaleString()}{" "}
          identified
        </span>
        <span>
          {BigInt(insights.unidentifiedDiscoveryCount).toLocaleString()}{" "}
          unidentified
        </span>
        {insights.unattributedDiscoveryCount !== "0" && (
          <span>
            {BigInt(insights.unattributedDiscoveryCount).toLocaleString()}{" "}
            unattributed
          </span>
        )}
        {insights.historicalUnclassifiedDiscoveryCount !== "0" && (
          <span>
            {BigInt(
              insights.historicalUnclassifiedDiscoveryCount,
            ).toLocaleString()}{" "}
            historical unclassified
          </span>
        )}
      </div>
    </div>
  );
}

type Props = {
  topology?: ReactNode;
  direction: "consumers" | "dependencies";
  onDirection: (value: "consumers" | "dependencies") => void;
  search: string;
  sort: string;
  kind: string;
  onSearch: (value: string) => void;
  onSort: (value: string) => void;
  onKind: (value: string) => void;
  onPage: (page: number) => void;
  now: number;
  result?: ConsumerRelationshipPage;
  summary?: ConsumerInsights;
  error: string;
  retry: () => void;
  onNavigate: (id: string) => void;
};

export function ConsumerRelationships(props: Props) {
  const incoming = props.direction === "consumers";
  const title = incoming ? "Consumers" : "Discovered services";
  const { result, summary } = props;
  let emptyMessage = "No observed discoveries by this service.";
  if (props.search.trim() || (incoming && props.kind)) {
    emptyMessage = "No matching discovery relationships.";
  } else if (incoming && summary?.trackingEnabled === false) {
    emptyMessage = "No historical consumer relationships are available.";
  } else if (incoming && result?.discoveryInsights.discoveryCount === "0") {
    emptyMessage = "No discovery activity recorded.";
  } else if (incoming) {
    emptyMessage =
      "No identified consumers. Applications can optionally identify themselves during discovery.";
  }
  const content = (
    <>
      {summary?.trackingEnabled === false && (
        <EmptyState
          variant="inline"
          text="Consumer tracking is disabled. Historical consumer information remains available."
        />
      )}
      {summary && summary.unattributedDiscoveryCount !== "0" && (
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
        <Select
          aria-label="Sort discovery relationships"
          value={props.sort}
          onChange={(event) => props.onSort(event.target.value)}
        >
          <option value="recent">Most recent</option>
          <option value="count">Most discoveries</option>
          <option value="name">Name</option>
        </Select>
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
      </div>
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
        (result.items.length ? (
          <>
            <Table aria-label={title} className="service-consumer-table">
              <TableHeader>
                <TableRow>
                  <TableHead>{incoming ? "Consumer" : "Service"}</TableHead>
                  <TableHead>Last discovered</TableHead>
                  <TableHead numeric>Discoveries</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {result.items.map((item) => {
                  const id = incoming
                    ? item.registeredServiceId
                    : item.serviceId;
                  const name = incoming
                    ? item.consumerName
                    : item.displayName || item.serviceName;
                  const classification =
                    item.consumerType === "REGISTERED"
                      ? "Registered"
                      : "External";
                  return (
                    <TableRow
                      key={JSON.stringify([name, item.consumerNamespace, id])}
                    >
                      <TableCell>
                        {id ? (
                          <a
                            href={`/services/${encodeURIComponent(id)}/overview`}
                            onClick={(event) => {
                              if (
                                event.ctrlKey ||
                                event.metaKey ||
                                event.altKey ||
                                event.shiftKey
                              )
                                return;
                              event.preventDefault();
                              props.onNavigate(id);
                            }}
                          >
                            {name}
                          </a>
                        ) : (
                          <strong>{name}</strong>
                        )}
                        {incoming && (
                          <small>
                            {[item.consumerNamespace, classification]
                              .filter(Boolean)
                              .join(" · ")}
                          </small>
                        )}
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
                  );
                })}
              </TableBody>
            </Table>
            {result.pagination.total > result.pagination.pageSize ? (
              <Pagination
                mode="cursor"
                page={result.pagination.page}
                range={`Showing ${(result.pagination.page - 1) * result.pagination.pageSize + 1}–${(result.pagination.page - 1) * result.pagination.pageSize + result.items.length} of ${result.pagination.total.toLocaleString()}`}
                canPrevious={result.pagination.page > 1}
                canNext={
                  result.pagination.page * result.pagination.pageSize <
                  result.pagination.total
                }
                onPrevious={() => props.onPage(result.pagination.page - 1)}
                onNext={() => props.onPage(result.pagination.page + 1)}
              />
            ) : (
              <p className="service-consumer-range">
                Showing 1–{result.items.length} of{" "}
                {result.pagination.total.toLocaleString()}
              </p>
            )}
          </>
        ) : (
          <EmptyState variant="inline" text={emptyMessage} />
        ))}
      {incoming && summary && <ConsumerCoverage insights={summary} />}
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
      <Tabs
        value={props.direction}
        onValueChange={(value) =>
          props.onDirection(value === "dependencies" ? value : "consumers")
        }
      >
        <TabsList aria-label="Discovery relationship direction">
          <TabsTrigger value="consumers">Consumers</TabsTrigger>
          <TabsTrigger value="dependencies">Discovered services</TabsTrigger>
        </TabsList>
        <TabsContent value="consumers" className="service-consumer-panel">
          {content}
        </TabsContent>
        <TabsContent value="dependencies" className="service-consumer-panel">
          {content}
        </TabsContent>
      </Tabs>
    </section>
  );
}
