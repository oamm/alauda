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
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
  type FormEvent,
} from "react";
import type { DiscoveryActivity, Service, ServiceCategory } from "../api";
import { ServiceCategoryIcon } from "./ServiceCategoryIcon";
import { ScrollArea } from "./ui/scroll-area";
import { ServiceCategoryPicker } from "./ServiceCategoryPicker";
import { discoveryActivityLabels } from "../lib/discovery-insights";
import {
  servicePageSize,
  serviceSortOptions,
  type ServiceSort,
} from "../lib/service-explorer";
import {
  DialogFeedback,
  Alert,
  Button,
  Card,
  CatalogRow,
  Checkbox,
  Dialog,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogForm,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FilterChip,
  FormField,
  HealthStatus,
  IconButton,
  Input,
  SearchInput,
  Select,
  SelectList,
  Skeleton,
  Tooltip,
  healthFilterValues,
  resolveStatus,
  notify,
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
  ...Object.entries(discoveryActivityLabels).map(([value, content]) => ({
    value,
    content,
  })),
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
  scrollState: { key: string; top: number; revealedSelection: string };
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
  categories: ServiceCategory[];
  categoryIds: string[];
  onCategories: (ids: string[]) => void;
  categoryCounts?: Record<string, number>;
  categoryGroups?: Array<NonNullable<Service["category"]> & { count: number }>;
  grouped: boolean;
  categoryOrder: "asc" | "desc";
  onGrouping: (grouped: boolean) => void;
  onCategoryOrder: (value: "asc" | "desc") => void;
  canCategorize: boolean;
  onCategorize: (categoryId: string, allResults: boolean) => Promise<number>;
};

export function ServiceExplorer(props: ServiceExplorerProps) {
  const [selectionMode, setSelectionMode] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [sortOpen, setSortOpen] = useState(false);
  const [focusedId, setFocusedId] = useState("");
  const [allMatching, setAllMatching] = useState(false);
  const [showCategorize, setShowCategorize] = useState(false);
  const [lookup, setLookup] = useState("");
  const [closed, setClosed] = useState<string[]>(() => {
    try {
      const saved: unknown = JSON.parse(
        localStorage.getItem("alauda.category-collapsed") ?? "[]",
      );
      return Array.isArray(saved)
        ? saved.filter((id): id is string => typeof id === "string")
        : [];
    } catch {
      return [];
    }
  });
  const search = useRef<HTMLInputElement>(null);
  const scroll = useRef<HTMLDivElement>(null);
  const selectionButton = useRef<HTMLButtonElement>(null);
  const filtersButton = useRef<HTMLButtonElement>(null);
  const pendingGroup = useRef("");
  const selectedForBatch = new Set(props.bulkIds);
  const healthFilter = healthFilterValues.some(
    (value) => value === props.health,
  )
    ? resolveStatus("health", props.health)
    : undefined;
  const activityFilter =
    props.discoveryActivity === "all"
      ? undefined
      : discoveryActivityLabels[props.discoveryActivity];
  const activeFilters =
    Number(Boolean(healthFilter)) +
    Number(Boolean(props.tag.trim())) +
    Number(Boolean(activityFilter)) +
    Number(props.categoryIds.length > 0);
  const filtering = Boolean(activeFilters || props.query.trim());
  const canSelect = props.canCopy || props.canWrite || props.canCategorize;
  const selecting = canSelect && selectionMode;
  const selectedCategoryId = props.services.find(
    ({ id }) => id === props.selectedId,
  )?.category?.id;
  const groupIds = new Set(
    props.categoryGroups?.map(({ id }) => id) ??
      props.services.flatMap(({ category }) => (category ? [category.id] : [])),
  );
  const searchActive = Boolean(props.query.trim());
  const visibleRows = props.services.filter(
    ({ category }) =>
      !props.grouped ||
      searchActive ||
      !category ||
      !closed.includes(category.id),
  );
  const tabStop =
    visibleRows.find(({ id }) => id === focusedId) ??
    visibleRows.find(({ id }) => id === props.selectedId) ??
    visibleRows[0];

  function changeClosed(ids: string[]) {
    localStorage.setItem("alauda.category-collapsed", JSON.stringify(ids));
    setClosed(ids);
  }
  useEffect(() => {
    if (!selectedCategoryId || !props.grouped || searchActive) return;
    const selection = props.selectedId + "/" + selectedCategoryId;
    if (props.scrollState.revealedSelection === selection) return;
    props.scrollState.revealedSelection = selection;
    setClosed((current) => {
      if (!current.includes(selectedCategoryId)) return current;
      const next = current.filter((id) => id !== selectedCategoryId);
      localStorage.setItem("alauda.category-collapsed", JSON.stringify(next));
      return next;
    });
  }, [selectedCategoryId, props.selectedId, props.grouped, props.scrollState, searchActive]);

  useEffect(() => {
    setAllMatching(false);
    setShowCategorize(false);
  }, [props.scrollKey]);

  useLayoutEffect(() => {
    const state = props.scrollState;
    if (state.key !== props.scrollKey) {
      state.key = props.scrollKey;
      state.top = 0;
    }
    if (scroll.current && !props.loading) scroll.current.scrollTop = state.top;
  }, [props.loading, props.scrollKey, props.scrollState]);
  useLayoutEffect(() => {
    if (props.loading || !pendingGroup.current) return;
    const button = [
      ...(scroll.current?.querySelectorAll<HTMLButtonElement>(
        "[data-category-group]",
      ) ?? []),
    ].find((item) => item.dataset.categoryGroup === pendingGroup.current);
    pendingGroup.current = "";
    button?.focus({ preventScroll: true });
    button?.scrollIntoView?.({ block: "nearest" });
  }, [props.loading, props.services]);

  function resetFilters() {
    props.onHealth("all");
    props.onDiscoveryActivity("all");
    props.onTag("");
    props.onCategories([]);
  }

  function clearSearch() {
    props.onQuery("");
    search.current?.focus();
  }

  function exitSelection() {
    setSelectionMode(false);
    setAllMatching(false);
    props.onClearBulk();
    selectionButton.current?.focus();
  }

  function moveFocus(event: KeyboardEvent<HTMLUListElement>) {
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    const buttons = Array.from(
      event.currentTarget.querySelectorAll<HTMLButtonElement>(
        "button[data-service-id]",
      ),
    ).filter((button) => !button.closest("[hidden]"));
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

  function row(service: Service) {
    const name = service.displayName || service.name;
    return (
      <CatalogRow
        key={service.id}
        id={service.id}
        name={name}
        category={service.category}
        qualifier={
          props.duplicateNames.has(name)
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
          selecting
            ? allMatching || selectedForBatch.has(service.id)
            : undefined
        }
        tabIndex={service.id === tabStop?.id ? 0 : -1}
        onFocus={() => setFocusedId(service.id)}
        onSelect={() => props.onNavigate(service.id)}
        onToggle={() => {
          setAllMatching(false);
          props.onToggleBulk(service.id);
        }}
      />
    );
  }
  const groups = new Map<string, Service[]>();
  if (props.grouped) {
    for (const service of props.services) {
      const id = service.category?.id ?? "";
      const group = groups.get(id);
      if (group) group.push(service);
      else groups.set(id, [service]);
    }
  }
  let categoryOffset = 0;
  const categorySections =
    props.categoryGroups?.map((category) => {
      const firstPage = Math.floor(categoryOffset / servicePageSize) + 1;
      categoryOffset += category.count;
      return { category, firstPage, services: groups.get(category.id) ?? [] };
    }) ??
    [...groups.values()].flatMap((services) =>
      services[0].category
        ? [{ category: services[0].category, firstPage: props.page, services }]
        : [],
    );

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
          <Select
            className="service-category-mode"
            aria-label="Group services"
            value={props.grouped ? "category" : "all"}
            onChange={(event) =>
              props.onGrouping(event.target.value === "category")
            }
          >
            <option value="category">By category</option>
            <option value="all">All services</option>
          </Select>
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
                  onValueChange={(value) => {
                    if (props.grouped) props.onGrouping(false);
                    props.onSort(value as ServiceSort);
                  }}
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
                {props.grouped && (
                  <>
                    <DropdownMenu.Separator />
                    <DropdownMenu.RadioGroup
                      value={props.categoryOrder}
                      onValueChange={(value) =>
                        props.onCategoryOrder(value === "desc" ? "desc" : "asc")
                      }
                    >
                      <DropdownMenu.RadioItem
                        value="asc"
                        className="alauda-menu-item"
                      >
                        Category A–Z
                      </DropdownMenu.RadioItem>
                      <DropdownMenu.RadioItem
                        value="desc"
                        className="alauda-menu-item"
                      >
                        Category Z–A
                      </DropdownMenu.RadioItem>
                    </DropdownMenu.RadioGroup>
                    <DropdownMenu.Item
                      className="alauda-menu-item"
                      disabled={searchActive || !groupIds.size}
                      onSelect={() => changeClosed([])}
                    >
                      Expand all
                    </DropdownMenu.Item>
                    <DropdownMenu.Item
                      className="alauda-menu-item"
                      disabled={searchActive || !groupIds.size}
                      onSelect={() =>
                        changeClosed([
                          ...new Set([
                            ...props.categories.map(({ id }) => id),
                            ...groupIds,
                          ]),
                        ])
                      }
                    >
                      Collapse all
                    </DropdownMenu.Item>
                  </>
                )}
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
                  onChange={(value) =>
                    props.onDiscoveryActivity(
                      value as DiscoveryActivity | "all",
                    )
                  }
                />
              </FormField>
              {props.categories.length > 0 && (
                <fieldset className="service-category-picker">
                  <legend>Category</legend>
                  {props.categories.length > 12 && (
                    <SearchInput
                      aria-label="Find a category filter"
                      placeholder="Find category…"
                      value={lookup}
                      onChange={(event) => setLookup(event.target.value)}
                    />
                  )}
                  <div className="service-category-options">
                    {props.categories
                      .filter(({ name }) =>
                        name
                          .toLowerCase()
                          .includes(lookup.trim().toLowerCase()),
                      )
                      .map((category) => (
                        <label key={category.id}>
                          <Checkbox
                            aria-label={category.name}
                            checked={props.categoryIds.includes(category.id)}
                            disabled={
                              props.categoryIds.length >= 200 &&
                              !props.categoryIds.includes(category.id)
                            }
                            onCheckedChange={(checked) =>
                              props.onCategories(
                                checked === true
                                  ? [...props.categoryIds, category.id]
                                  : props.categoryIds.filter(
                                      (id) => id !== category.id,
                                    ),
                              )
                            }
                          />
                          <ServiceCategoryIcon category={category} />
                          {category.name}
                        </label>
                      ))}
                  </div>
                  {!props.categories.some(({ name }) =>
                    name.toLowerCase().includes(lookup.trim().toLowerCase()),
                  ) && (
                    <p className="service-category-muted">
                      No matching categories.
                    </p>
                  )}
                </fieldset>
              )}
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
          {props.categoryIds.map((id) => (
            <FilterChip
              key={id}
              label="Category"
              value={
                props.categories.find((item) => item.id === id)?.name ??
                "Category filter"
              }
              removeLabel={`Remove category filter: ${props.categories.find((item) => item.id === id)?.name ?? id}`}
              onRemove={() => {
                props.onCategories(
                  props.categoryIds.filter((item) => item !== id),
                );
                filtersButton.current?.focus();
              }}
            />
          ))}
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
          <span role="status">
            {allMatching
              ? (props.total ?? 0).toLocaleString() +
                " matching services selected"
              : props.bulkIds.length + " selected"}
          </span>
          <Button
            size="sm"
            title="Select only the services on this page"
            onClick={() => {
              setAllMatching(false);
              props.onSelectPage();
            }}
            disabled={!props.services.length || props.deleting}
          >
            Select all
          </Button>
          {props.canCategorize && (
            <>
              {props.pageCount > 1 && (
                <Button
                  size="sm"
                  disabled={
                    !props.total || props.total > 10000 || props.loading
                  }
                  onClick={() => {
                    props.onClearBulk();
                    setAllMatching(true);
                  }}
                >
                  Select all matching
                </Button>
              )}
              <Button
                size="sm"
                disabled={
                  (!props.bulkIds.length && !allMatching) ||
                  !props.categories.length ||
                  props.loading
                }
                onClick={() => setShowCategorize(true)}
              >
                Change category
              </Button>
            </>
          )}
          {props.canCopy ? (
            <Button
              size="sm"
              variant="ghost"
              onClick={props.onCopyBulk}
              disabled={!props.bulkIds.length || props.deleting || allMatching}
            >
              Copy IDs
            </Button>
          ) : null}
          {props.canWrite ? (
            <Button
              size="sm"
              variant="danger"
              onClick={props.onDeleteBulk}
              disabled={!props.bulkIds.length || props.deleting || allMatching}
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

      <ScrollArea className="service-explorer-scroll" viewportClassName="service-catalog-results" ref={scroll} tabIndex={0}
        onScroll={(event) => {
          if (!props.loading && event.currentTarget.clientHeight > 0) {
            props.scrollState.top = event.currentTarget.scrollTop;
          }
        }}>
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
            {props.grouped ? (
              <>
                {categorySections.map(({ category, firstPage, services }) => (
                  <CategoryGroup
                    key={category.id}
                    category={category}
                    count={props.categoryCounts?.[category.id]}
                    expanded={
                      !!services.length &&
                      (searchActive || !closed.includes(category.id))
                    }
                    searching={searchActive && !!services.length}
                    onToggle={() => {
                      if (!services.length) {
                        pendingGroup.current = category.id;
                        changeClosed(
                          closed.filter((item) => item !== category.id),
                        );
                        props.onPage(firstPage);
                      } else
                        changeClosed(
                          closed.includes(category.id)
                            ? closed.filter((item) => item !== category.id)
                            : [...closed, category.id],
                        );
                    }}
                  >
                    {services.map(row)}
                  </CategoryGroup>
                ))}
                {groups.get("")?.map(row)}
              </>
            ) : (
              props.services.map(row)
            )}
          </ul>
        )}
      </ScrollArea>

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
      {showCategorize && (
        <BulkCategoryDialog
          categories={props.categories}
          count={allMatching ? (props.total ?? 0) : props.bulkIds.length}
          allMatching={allMatching}
          onCancel={() => setShowCategorize(false)}
          onSave={async (id) => {
            const updated = await props.onCategorize(id, allMatching);
            setAllMatching(false);
            setShowCategorize(false);
            notify.success(
              "Categories updated",
              updated.toLocaleString() + " services changed.",
            );
          }}
        />
      )}
    </Card>
  );
}

function CategoryGroup({
  category,
  count,
  expanded,
  searching,
  onToggle,
  children,
}: {
  category: NonNullable<Service["category"]>;
  count?: number;
  expanded: boolean;
  searching: boolean;
  onToggle: () => void;
  children: React.ReactNode;
}) {
  const id = useId();
  return (
    <li className="service-category-group">
      <button
        type="button"
        className="service-category-group-toggle"
        aria-expanded={expanded}
        aria-controls={id}
        data-category-group={category.id}
        aria-label={
          count === undefined
            ? category.name
            : `${category.name}, ${count.toLocaleString()} ${count === 1 ? "service" : "services"}`
        }
        aria-disabled={searching || undefined}
        onClick={() => {
          if (!searching) onToggle();
        }}
      >
        <ChevronRight size={14} aria-hidden="true" />
        <ServiceCategoryIcon category={category} />
        <span className="alauda-truncate" title={category.name}>
          {category.name}
        </span>
        <span className="service-category-muted">
          {count?.toLocaleString()}
        </span>
      </button>
      <ul
        id={id}
        aria-label={category.name}
        className="alauda-resource-list"
        hidden={!expanded}
      >
        {children}
      </ul>
    </li>
  );
}

function BulkCategoryDialog({
  categories,
  count,
  allMatching,
  onCancel,
  onSave,
}: {
  categories: ServiceCategory[];
  count: number;
  allMatching: boolean;
  onCancel: () => void;
  onSave: (id: string) => Promise<void>;
}) {
  const [id, setId] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!id || saving) return;
    setSaving(true);
    setError("");
    try {
      await onSave(id);
    } catch (failure) {
      setError(
        failure instanceof Error
          ? failure.message
          : "Unable to assign the category.",
      );
    } finally {
      setSaving(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !saving) onCancel();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Change category</DialogTitle>
          <DialogDescription>
            {count.toLocaleString()}{" "}
            {allMatching
              ? "services matching the current filters"
              : "selected services"}{" "}
            will be assigned to this category.
          </DialogDescription>
        </DialogHeader>
        <DialogForm
          inDialog
          onSubmit={save}
          actions={
            <>
              <DialogCancel variant="ghost" disabled={saving} onClick={onCancel}>
                Cancel
              </DialogCancel>
              <Button
                type="submit"
                variant="primary"
                disabled={!id || saving}
                loading={saving}
              >
                Change category
              </Button>
            </>
          }
        >
          {error && <DialogFeedback title="Unable to change category" message={error} />}
          <ServiceCategoryPicker
            categories={categories}
            value={id}
            onChange={setId}
            disabled={saving}
          />
        </DialogForm>
      </DialogContent>
    </Dialog>
  );
}
