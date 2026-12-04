import "./service-explorer.css";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import * as Popover from "@radix-ui/react-popover";
import {
  Activity,
  ArrowDownUp,
  Check,
  ChevronLeft,
  ChevronRight,
  ListChecks,
  ListFilter,
  Server,
  SlidersHorizontal,
  X,
} from "lucide-react";
import {
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
} from "react";
import type { DiscoveryActivity, Service } from "../api";
import { discoveryActivityLabels } from "../lib/discovery-insights";
import {
  servicePageSize,
  serviceSortOptions,
  type ServiceSort,
} from "../lib/service-explorer";
import {
  Alert,
  Button,
  Card,
  CatalogRow,
  EmptyState,
  FilterChip,
  FormField,
  HealthStatus,
  IconButton,
  Input,
  SearchInput,
  SelectList,
  Skeleton,
  Tooltip,
  healthFilterValues,
  resolveStatus,
} from "./ui";

const healthOptions = [
  {
    value: "all",
    content: (
      <span className="alauda-status alauda-status-all">
        <ListFilter size={14} strokeWidth={1.75} aria-hidden="true" />
        <span>All health</span>
      </span>
    ),
  },
  ...healthFilterValues.map((value) => ({
    value,
    content: <HealthStatus status={value} />,
  })),
];

const discoveryOptions = [
  { value: "all", content: "All activity" },
  ...Object.entries(discoveryActivityLabels).map(([value, content]) => ({ value, content })),
];

export type ServiceExplorerProps = {
  id: string;
  headingRef: RefObject<HTMLHeadingElement>;
  services: Service[];
  total?: number;
  instanceCounts: ReadonlyMap<string, number>;
  duplicateNames: ReadonlySet<string>;
  loading: boolean;
  error: string;
  onRetry: () => void;
  canWrite: boolean;
  canCopy: boolean;
  selectedId: string;
  onNavigate: (id: string) => void;
  query: string;
  onQuery: (value: string) => void;
  health: string;
  onHealth: (value: string) => void;
  discoveryActivity: DiscoveryActivity | "all";
  onDiscoveryActivity: (value: DiscoveryActivity | "all") => void;
  discoveryNow: number;
  tag: string;
  onTag: (value: string) => void;
  sort: ServiceSort;
  canSortByInstances: boolean;
  onSort: (value: ServiceSort) => void;
  scrollKey: string;
  page: number;
  pageCount: number;
  onPage: (page: number) => void;
  bulkIds: string[];
  onToggleBulk: (id: string) => void;
  onSelectPage: () => void;
  onClearBulk: () => void;
  onCopyBulk: () => void;
  onDeleteBulk: () => void;
  deleting: boolean;
};

export function ServiceExplorer(props: ServiceExplorerProps) {
  const [selectionMode, setSelectionMode] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [sortOpen, setSortOpen] = useState(false);
  const [focusedId, setFocusedId] = useState("");
  const search = useRef<HTMLInputElement>(null);
  const scroll = useRef<HTMLDivElement>(null);
  const selectionButton = useRef<HTMLButtonElement>(null);
  const filtersButton = useRef<HTMLButtonElement>(null);
  const selectedForBatch = new Set(props.bulkIds);
  const healthFilter = healthFilterValues.some((value) => value === props.health)
    ? resolveStatus("health", props.health)
    : undefined;
  const activityFilter =
    props.discoveryActivity === "all" ? undefined : discoveryActivityLabels[props.discoveryActivity];
  const activeFilters =
    Number(Boolean(healthFilter)) + Number(Boolean(props.tag.trim())) + Number(Boolean(activityFilter));
  const filtering = Boolean(activeFilters || props.query.trim());
  const canSelect = props.canCopy || props.canWrite;
  const selecting = canSelect && selectionMode;
  const tabStop =
    props.services.find(({ id }) => id === focusedId) ??
    props.services.find(({ id }) => id === props.selectedId) ??
    props.services[0];

  useLayoutEffect(() => {
    if (scroll.current) scroll.current.scrollTop = 0;
  }, [props.scrollKey]);

  function resetFilters() {
    props.onHealth("all");
    props.onDiscoveryActivity("all");
    props.onTag("");
  }

  function clearSearch() {
    props.onQuery("");
    search.current?.focus();
  }

  function exitSelection() {
    setSelectionMode(false);
    props.onClearBulk();
    selectionButton.current?.focus();
  }

  function moveFocus(event: KeyboardEvent<HTMLUListElement>) {
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    const buttons = Array.from(
      event.currentTarget.querySelectorAll<HTMLButtonElement>(
        "button[data-service-id]",
      ),
    );
    const current = buttons.findIndex(
      (button) => button === document.activeElement,
    );
    if (current < 0) return;
    event.preventDefault();
    const last = buttons.length - 1;
    const next =
      event.key === "Home"
        ? 0
        : event.key === "End"
          ? last
          : event.key === "ArrowDown"
            ? Math.min(last, current + 1)
            : Math.max(0, current - 1);
    buttons[next]?.focus();
  }

  return (
    <Card
      id={props.id}
      className="service-catalog-new service-explorer"
      aria-label="Service explorer"
      onKeyDown={(event) => {
        if (
          event.key !== "Escape" ||
          event.defaultPrevented ||
          !selecting ||
          filtersOpen ||
          sortOpen
        )
          return;
        if (
          event.target instanceof HTMLElement &&
          event.target.closest("input, textarea, select, [contenteditable]")
        )
          return;
        exitSelection();
      }}
    >
      <div className="service-explorer-header">
        <h2 ref={props.headingRef} tabIndex={-1}>
          Services
        </h2>
        {props.total !== undefined ? (
          <span
            className="service-explorer-total"
            aria-live="polite"
            role="status"
            aria-label={`${props.total} ${props.total === 1 ? "service" : "services"}`}
          >
            {props.total.toLocaleString()}
          </span>
        ) : null}
        <div className="service-explorer-controls">
          {canSelect ? (
            <IconButton
              ref={selectionButton}
              label="Selection mode"
              aria-pressed={selecting}
              variant="ghost"
              onClick={() => {
                if (selecting) exitSelection();
                else setSelectionMode(true);
              }}
            >
              <ListChecks size={16} aria-hidden="true" />
            </IconButton>
          ) : null}
          <DropdownMenu.Root open={sortOpen} onOpenChange={setSortOpen}>
            <DropdownMenu.Trigger asChild>
              <IconButton label="Sort services" variant="ghost">
                <ArrowDownUp size={16} aria-hidden="true" />
              </IconButton>
            </DropdownMenu.Trigger>
            <DropdownMenu.Portal>
              <DropdownMenu.Content
                align="end"
                sideOffset={4}
                className="alauda-options service-explorer-sort"
              >
                <DropdownMenu.RadioGroup
                  value={props.sort}
                  onValueChange={(value) => props.onSort(value as ServiceSort)}
                >
                  {serviceSortOptions
                    .filter(
                      ({ value }) =>
                        props.canSortByInstances ||
                        !value.startsWith("instances-"),
                    )
                    .map(({ value, label }) => (
                      <DropdownMenu.RadioItem
                        key={value}
                        value={value}
                        className="alauda-menu-item"
                      >
                        <DropdownMenu.ItemIndicator>
                          <Check size={16} aria-hidden="true" />
                        </DropdownMenu.ItemIndicator>
                        {label}
                      </DropdownMenu.RadioItem>
                    ))}
                </DropdownMenu.RadioGroup>
              </DropdownMenu.Content>
            </DropdownMenu.Portal>
          </DropdownMenu.Root>
        </div>
      </div>

      <div className="service-explorer-search">
        <div
          className="service-explorer-search-input"
          data-clear={Boolean(props.query)}
        >
          <SearchInput
            ref={search}
            aria-label="Search services"
            placeholder="Search services..."
            value={props.query}
            onChange={(event) => props.onQuery(event.target.value)}
          />
          {props.query ? (
            <IconButton
              label="Clear search"
              variant="ghost"
              onClick={clearSearch}
            >
              <X size={16} aria-hidden="true" />
            </IconButton>
          ) : null}
        </div>
        <Popover.Root open={filtersOpen} onOpenChange={setFiltersOpen}>
          <Popover.Trigger asChild>
            <IconButton
              ref={filtersButton}
              label="Filters"
              tooltipSide="bottom"
              title={
                activeFilters ? `Filters (${activeFilters} active)` : "Filters"
              }
              variant="secondary"
              className="service-explorer-filter-button"
            >
              <SlidersHorizontal size={16} aria-hidden="true" />
              {activeFilters ? (
                <span
                  className="service-explorer-filter-count"
                  aria-hidden="true"
                >
                  {activeFilters}
                </span>
              ) : null}
            </IconButton>
          </Popover.Trigger>
          <Popover.Portal>
            <Popover.Content
              align="end"
              sideOffset={8}
              aria-label="Filters"
              className="alauda-options service-explorer-popover"
            >
              <div className="service-explorer-popover-heading">
                <h3>Filters</h3>
                <Button
                  variant="link"
                  onClick={resetFilters}
                  disabled={!activeFilters}
                >
                  Reset
                </Button>
              </div>
              <FormField label="Health">
                <SelectList
                  options={healthOptions}
                  value={props.health}
                  onChange={props.onHealth}
                />
              </FormField>
              <FormField label="Tag">
                <Input
                  aria-label="Filter by tag"
                  placeholder="Any tag"
                  value={props.tag}
                  onChange={(event) => props.onTag(event.target.value)}
                />
              </FormField>
              <FormField label="Discovery activity">
                <SelectList
                  options={discoveryOptions}
                  value={props.discoveryActivity}
                  onChange={(value) => props.onDiscoveryActivity(value as DiscoveryActivity | "all")}
                />
              </FormField>
              <Popover.Close asChild>
                <Button>Done</Button>
              </Popover.Close>
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>
      </div>

      {activeFilters ? (
        <div
          className="service-explorer-active"
          aria-label="Active service filters"
        >
          {healthFilter ? (
            <FilterChip
              label="Health"
              value={healthFilter.label}
              status={healthFilter}
              onRemove={() => {
                props.onHealth("all");
                filtersButton.current?.focus();
              }}
            />
          ) : null}
          {activityFilter ? (
            <FilterChip
              label="Discovery activity"
              value={activityFilter}
              onRemove={() => {
                props.onDiscoveryActivity("all");
                filtersButton.current?.focus();
              }}
            />
          ) : null}
          {props.tag.trim() ? (
            <FilterChip
              label="Tag"
              value={props.tag.trim()}
              onRemove={() => {
                props.onTag("");
                filtersButton.current?.focus();
              }}
            />
          ) : null}
          <Button
            variant="link"
            onClick={() => {
              resetFilters();
              filtersButton.current?.focus();
            }}
          >
            Clear all
          </Button>
        </div>
      ) : null}

      {selecting ? (
        <div className="service-explorer-bulk">
          <span role="status">{props.bulkIds.length} selected</span>
          <Button
            size="sm"
            title="Select only the services on this page"
            onClick={props.onSelectPage}
            disabled={!props.services.length || props.deleting}
          >
            Select all
          </Button>
          {props.canCopy ? (
            <Button
              size="sm"
              variant="ghost"
              onClick={props.onCopyBulk}
              disabled={!props.bulkIds.length || props.deleting}
            >
              Copy IDs
            </Button>
          ) : null}
          {props.canWrite ? (
            <Button
              size="sm"
              variant="danger"
              onClick={props.onDeleteBulk}
              disabled={!props.bulkIds.length || props.deleting}
            >
              {props.deleting ? "Deleting" : "Delete"}
            </Button>
          ) : null}
          <IconButton
            label="Exit selection mode"
            onClick={exitSelection}
            variant="ghost"
          >
            <X size={16} aria-hidden="true" />
          </IconButton>
        </div>
      ) : null}

      {props.error && props.total !== undefined ? (
        <Alert tone="danger" title="Unable to refresh services">
          {props.error}{" "}
          <Button variant="link" onClick={props.onRetry}>
            Retry
          </Button>
        </Alert>
      ) : null}

      <div
        className="service-explorer-columns"
        role="group"
        aria-label="Service columns"
      >
        <span>Name</span>
        <Tooltip label="Instances">
          <span role="img" aria-label="Instances" tabIndex={0}>
            <Server size={16} aria-hidden="true" />
          </span>
        </Tooltip>
        <Tooltip label="Health">
          <span role="img" aria-label="Health" tabIndex={0}>
            <Activity size={16} aria-hidden="true" />
          </span>
        </Tooltip>
      </div>

      <div className="service-catalog-results" ref={scroll}>
        {props.error && props.total === undefined ? (
          <EmptyState
            title="Unable to load services"
            description={props.error}
            action={<Button onClick={props.onRetry}>Retry</Button>}
          />
        ) : props.loading ? (
          <div aria-label="Loading services" role="status">
            {[0, 1, 2, 3, 4].map((item) => (
              <Skeleton className="service-explorer-skeleton" key={item} />
            ))}
          </div>
        ) : !props.services.length ? (
          <EmptyState
            title={
              filtering ? "No matching services" : "No services registered"
            }
            description={
              filtering
                ? "Adjust the search or filters for this environment scope."
                : props.canWrite
                  ? "Use Create service to register a service in the catalog."
                  : "Registered services will appear here."
            }
            action={
              filtering ? (
                <Button
                  onClick={() => {
                    resetFilters();
                    clearSearch();
                  }}
                >
                  Clear search and filters
                </Button>
              ) : undefined
            }
          />
        ) : (
          <ul
            aria-label="Services catalog"
            role="list"
            className="alauda-resource-list"
            onKeyDown={moveFocus}
          >
            {props.services.map((service) => {
              const name = service.displayName || service.name;
              const duplicate = props.duplicateNames.has(name);
              return (
                <CatalogRow
                  key={service.id}
                  id={service.id}
                  name={name}
                  qualifier={
                    duplicate
                      ? [service.name !== name ? service.name : "", service.id]
                          .filter(Boolean)
                          .join(" · ")
                      : undefined
                  }
                  instanceCount={props.instanceCounts.get(service.id)}
                  status={service.healthStatus}
                  discoveryInsights={service.discoveryInsights}
                  discoveryNow={props.discoveryNow}
                  selected={service.id === props.selectedId}
                  bulkChecked={
                    selecting ? selectedForBatch.has(service.id) : undefined
                  }
                  tabIndex={service.id === tabStop?.id ? 0 : -1}
                  onFocus={() => setFocusedId(service.id)}
                  onSelect={() => props.onNavigate(service.id)}
                  onToggle={() => props.onToggleBulk(service.id)}
                />
              );
            })}
          </ul>
        )}
      </div>

      {props.pageCount > 1 && props.total !== undefined ? (
        <nav className="service-explorer-pagination" aria-label="Pagination">
          <span>
            {((props.page - 1) * servicePageSize + 1).toLocaleString()}–
            {Math.min(
              props.total,
              props.page * servicePageSize,
            ).toLocaleString()}{" "}
            of {props.total.toLocaleString()}
          </span>
          <div>
            <IconButton
              label="Previous page"
              variant="ghost"
              disabled={props.page <= 1}
              onClick={() => props.onPage(props.page - 1)}
            >
              <ChevronLeft size={16} aria-hidden="true" />
            </IconButton>
            <IconButton
              label="Next page"
              variant="ghost"
              disabled={props.page >= props.pageCount}
              onClick={() => props.onPage(props.page + 1)}
            >
              <ChevronRight size={16} aria-hidden="true" />
            </IconButton>
          </div>
        </nav>
      ) : null}
    </Card>
  );
}
