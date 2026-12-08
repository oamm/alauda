import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  Activity,
  Moon,
  Sun,
  ExternalLink,
  Maximize,
  Minimize,
  RefreshCw,
} from "lucide-react";
import { getPublicServiceStatus, restRequest } from "../api";
import {
  Alert,
  Button,
  FormField,
  Input,
  LoadingState,
  Select,
  StatusIndicator,
  resolveStatus,
  semanticIcons,
} from "./ui";
import "./service-status.css";

export const publicStatusPagePath = "/status";
export const serviceStatusSettingsURL = "/api/v1/settings/service-status";
const refreshInterval = 60_000;
const maxSnapshotAge = 2 * refreshInterval;

type Status = "Operational" | "Degraded" | "Unavailable" | "Unknown";
type Bucket = {
  date: string;
  status: Status;
  passed?: number;
  degraded?: number;
  failed?: number;
  unknown?: number;
  covered?: boolean;
  checkSuccessRate?: number;
};
export type StatusItem = {
  name: string;
  description?: string;
  category?: string;
  status: Status;
  affectsOverallStatus: boolean;
  days: Bucket[];
  checkSuccessRate?: number;
  coveredDays: number;
};
type StatusRow = StatusItem & {
  componentId?: string;
  checkId: string;
  serviceId: string;
  environmentId: string;
};
export type Snapshot<T> = {
  title: string;
  emptyReason?: string;
  description?: string;
  days: number;
  overall: Status;
  updatedAt: string;
  limited?: boolean;
  items: T[];
  summary: {
    total: number;
    operational: number;
    degraded: number;
    unavailable: number;
    unknown: number;
  };
};
const statements = {
  Operational: "Overall service status operational",
  Degraded: "Partial service degradation",
  Unavailable: "Service disruption detected",
  Unknown: "Monitoring status unknown",
};
const rate = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });
const dayFormat = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  year: "numeric",
  timeZone: "UTC",
});
const dayLabel = (iso: string) => dayFormat.format(new Date(iso));

function useStatus<T>(path: string, anonymous: boolean) {
  const [state, setState] = useState<{
    path: string;
    response?: Snapshot<T>;
    received?: number;
    error?: string;
    pending: boolean;
  }>({ path, pending: true });
  const refresh = useRef<() => void>(() => {});
  useEffect(() => {
    let active: AbortController | undefined;
    let closed = false;
    const expire = () =>
      setState((previous) =>
        previous.path === path &&
        previous.received &&
        Date.now() - previous.received >= maxSnapshotAge
          ? {
              ...previous,
              response: undefined,
              received: undefined,
              error: "The last status snapshot expired.",
            }
          : previous,
      );
    const load = () => {
      if (active || closed) return;
      const request = new AbortController();
      active = request;
      setState((previous) =>
        previous.path === path
          ? { ...previous, pending: true }
          : { path, pending: true },
      );
      const deadline = window.setTimeout(() => request.abort(), 10_000);
      const result = anonymous
        ? getPublicServiceStatus<Snapshot<T>>(request.signal)
        : restRequest<Snapshot<T>>(path, { signal: request.signal });
      result
        .then(
          (response) => {
            if (!closed)
              setState({
                path,
                response,
                received: Date.now(),
                pending: false,
              });
          },
          (failure: unknown) => {
            if (closed) return;
            const missing =
              failure instanceof Error &&
              "status" in failure &&
              failure.status === 404;
            const message = missing
              ? "This status page is unavailable."
              : "The latest status could not be loaded.";
            setState((previous) =>
              !missing &&
              previous.path === path &&
              previous.received &&
              Date.now() - previous.received < maxSnapshotAge
                ? { ...previous, error: message, pending: false }
                : { path, error: message, pending: false },
            );
          },
        )
        .finally(() => {
          window.clearTimeout(deadline);
          active = undefined;
        });
    };
    refresh.current = load;
    load();
    const visible = () => {
      expire();
      if (!document.hidden) load();
    };
    const poll = window.setInterval(visible, refreshInterval);
    const expiry = window.setInterval(expire, 5_000);
    document.addEventListener("visibilitychange", visible);
    return () => {
      closed = true;
      active?.abort();
      window.clearInterval(poll);
      window.clearInterval(expiry);
      document.removeEventListener("visibilitychange", visible);
    };
  }, [path, anonymous]);
  return {
    ...(state.path === path
      ? state
      : { pending: true, response: undefined, error: undefined }),
    refresh: () => refresh.current(),
  };
}

function StatusLabel({ status }: { status: Status }) {
  return <StatusIndicator domain="availability" status={status} />;
}

function StatusHistory({ item, days }: { item: StatusItem; days: number }) {
  const [selected, setSelected] = useState<number>();
  const [hover, setHover] = useState<number>();
  const selectedIndex = Math.min(
    selected ?? item.days.length - 1,
    item.days.length - 1,
  );
  const detail = item.days[hover ?? selectedIndex];
  return (
    <>
      <div
        className="service-status-history"
        role="group"
        aria-label={item.name + " daily monitoring history"}
        style={{
          gridTemplateColumns:
            "repeat(" + item.days.length + ", minmax(0, 1fr))",
        }}
        onMouseLeave={() => setHover(undefined)}
      >
        {item.days.map((bucket, index) => (
          <button
            type="button"
            key={bucket.date}
            data-status={bucket.status}
            data-semantic-role={
              resolveStatus("availability", bucket.status).role
            }
            aria-label={dayLabel(bucket.date) + " UTC, " + bucket.status}
            aria-pressed={selected === index}
            title={dayLabel(bucket.date) + " UTC: " + bucket.status}
            tabIndex={index === selectedIndex ? 0 : -1}
            onMouseEnter={() => setHover(index)}
            onFocus={() => {
              setHover(undefined);
              setSelected(index);
            }}
            onClick={() => {
              setHover(undefined);
              setSelected(index);
            }}
            onKeyDown={(event) => {
              const offsets: Record<string, number> = {
                ArrowLeft: index - 1,
                ArrowRight: index + 1,
                Home: 0,
                End: item.days.length - 1,
              };
              if (!(event.key in offsets)) return;
              event.preventDefault();
              const next = Math.max(
                0,
                Math.min(offsets[event.key], item.days.length - 1),
              );
              (
                event.currentTarget.parentElement?.children[next] as
                  HTMLElement | undefined
              )?.focus();
            }}
          />
        ))}
      </div>
      <details className="service-status-touch-history">
        <summary>Choose a day</summary>
        <Select
          aria-label={item.name + " history date"}
          value={selectedIndex}
          onChange={(event) => {
            setHover(undefined);
            setSelected(Number(event.target.value));
          }}
        >
          {item.days.map((bucket, index) => (
            <option key={bucket.date} value={index}>
              {dayLabel(bucket.date)} UTC
            </option>
          ))}
        </Select>
      </details>
      <div className="service-status-history-footer">
        <span>{days}-day history</span>
        <span>
          {item.checkSuccessRate === undefined
            ? "Check success rate unavailable"
            : rate.format(item.checkSuccessRate) + "% check success rate"}
        </span>
        <span>
          {item.coveredDays}/{days} days with operational evidence
        </span>
      </div>
      {detail && (
        <p className="service-status-bucket" role="status">
          <span>{dayLabel(detail.date)} UTC</span>
          <StatusLabel status={detail.status} />
          <span>
            {detail.covered !== undefined
              ? detail.covered
                ? rate.format(detail.checkSuccessRate ?? 0) +
                  "% check success rate"
                : "No conclusive evidence"
              : (detail.passed ?? 0) +
                  (detail.failed ?? 0) +
                  (detail.degraded ?? 0) +
                  (detail.unknown ?? 0)
                ? [
                    detail.passed + " operational",
                    detail.degraded + " degraded",
                    detail.failed + " unavailable",
                    detail.unknown + " unknown",
                  ].join(" / ")
                : "No retained observations"}
          </span>
        </p>
      )}
    </>
  );
}

export function StatusPresentation<T extends StatusItem>({
  snapshot,
  controls,
  access,
  heading = true,
}: {
  snapshot: Snapshot<T>;
  controls?: ReactNode;
  access?: (item: T) => ReactNode;
  heading?: boolean;
}) {
  const [limit, setLimit] = useState(25);
  const groups = new Map<string, T[]>();
  for (const item of snapshot.items.slice(0, limit)) {
    const label = item.category || "";
    const group = groups.get(label) ?? [];
    group.push(item);
    groups.set(label, group);
  }
  const overall = resolveStatus("availability", snapshot.overall);
  const Icon = overall.icon ?? semanticIcons[overall.role];
  const summary = [
    [snapshot.summary.total, "Monitored components"],
    [snapshot.summary.operational, "Operational"],
    [snapshot.summary.degraded, "Degraded"],
    [snapshot.summary.unavailable, "Unavailable"],
    [snapshot.summary.unknown, "Unknown"],
  ];
  return (
    <div className="service-status-content">
      {heading && (
        <header>
          <h1>{snapshot.title}</h1>
          {snapshot.description && <p>{snapshot.description}</p>}
        </header>
      )}
      {snapshot.items.length > 0 && (
        <>
          <div
            className="service-status-banner"
            data-status={snapshot.overall}
            data-semantic-role={overall.role}
          >
            <Icon size={23} aria-hidden="true" />
            <strong>{statements[snapshot.overall]}</strong>
          </div>
          <dl className="service-status-summary">
            {summary.map(([count, label]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>{count}</dd>
              </div>
            ))}
          </dl>
        </>
      )}
      {controls}
      <p className="service-status-updated">
        Last updated{" "}
        <time dateTime={snapshot.updatedAt}>
          {new Date(snapshot.updatedAt).toLocaleString()}
        </time>
      </p>
      {snapshot.limited && (
        <Alert tone="warning" title="Component limit reached">
          This view shows the first 250 matching components.
        </Alert>
      )}
      {snapshot.items.length === 0 ? (
        <div className="service-status-empty">
          <Activity size={22} aria-hidden="true" />
          <h2>
            {snapshot.emptyReason === "NoConfiguredComponents"
              ? "No configured presentation components"
              : snapshot.emptyReason === "NoMatchingComponents"
                ? "No components match this view"
                : snapshot.emptyReason === "NoMonitoredServices"
                  ? "No monitored services"
                  : "No monitored components"}
          </h2>
          <p>
            {snapshot.emptyReason === "NoConfiguredComponents"
              ? "Choose All monitored services or configure the layout in Public status page settings."
              : snapshot.emptyReason === "NoMatchingComponents"
                ? "Adjust filters or choose All monitored services to view other authorized checks."
                : "No components are currently available in this view."}
          </p>
        </div>
      ) : (
        [...groups].map(([label, items]) => (
          <section
            className="service-status-group"
            key={label}
            aria-label={label || "Monitored components"}
          >
            {label && <h2>{label}</h2>}
            {items.map((item, index) => (
              <article className="service-status-item" key={index}>
                <div className="service-status-item-heading">
                  <div>
                    <h3>{item.name}</h3>
                    {item.description && <p>{item.description}</p>}
                  </div>
                  <div className="service-status-actions">
                    <StatusLabel status={item.status} />
                    {access?.(item)}
                  </div>
                </div>
                <StatusHistory item={item} days={snapshot.days} />
              </article>
            ))}
          </section>
        ))
      )}
      {limit < snapshot.items.length && (
        <Button onClick={() => setLimit(limit + 25)}>
          Show more components
        </Button>
      )}
      {snapshot.items.length > 0 && (
        <div className="service-status-legend" aria-label="Status legend">
          {(Object.keys(statements) as Status[]).map((status) => (
            <StatusLabel key={status} status={status} />
          ))}
        </div>
      )}
    </div>
  );
}

export function PublicServiceStatus({
  preview = false,
}: {
  preview?: boolean;
}) {
  const status = useStatus<StatusItem>(
    serviceStatusSettingsURL + "/preview",
    !preview,
  );
  const [dark, setDark] = useState(
    () =>
      localStorage.getItem("alauda.theme") === "dark" ||
      (localStorage.getItem("alauda.theme") === null &&
        window.matchMedia?.("(prefers-color-scheme: dark)").matches),
  );
  useEffect(() => {
    if (!preview)
      document.documentElement.dataset.theme = dark ? "dark" : "light";
  }, [dark, preview]);
  const content = (
    <>
      {status.error && (
        <Alert tone="warning" title={status.error}>
          {status.response ? (
            "Showing the last successful update."
          ) : (
            <Button onClick={status.refresh} disabled={status.pending}>
              Retry
            </Button>
          )}
        </Alert>
      )}
      {status.response ? (
        <StatusPresentation snapshot={status.response} />
      ) : (
        status.pending && <LoadingState label="Loading service status" />
      )}
    </>
  );
  if (preview) return content;
  return (
    <div className="public-service-status">
      <header className="public-status-header">
        <div className="public-status-frame">
          <span className="alauda-brand-mark" aria-hidden="true">
            A
          </span>
          <strong>Alauda</strong>
          <Button
            variant="ghost"
            aria-label={dark ? "Use light theme" : "Use dark theme"}
            onClick={() => {
              localStorage.setItem("alauda.theme", dark ? "light" : "dark");
              setDark(!dark);
            }}
          >
            {dark ? (
              <Sun size={18} aria-hidden="true" />
            ) : (
              <Moon size={18} aria-hidden="true" />
            )}
          </Button>
        </div>
      </header>
      <main className="public-status-frame">{content}</main>
      <footer className="public-status-frame">Powered by Alauda</footer>
    </div>
  );
}

export function InternalServiceStatus({
  environment,
  categories,
  onHistory,
}: {
  environment: string;
  categories: { id: string; name: string }[];
  onHistory: (service: string, check: string, environment: string) => void;
}) {
  const [days, setDays] = useState(30);
  const [layout, setLayout] = useState("");
  const [category, setCategory] = useState("");
  const [search, setSearch] = useState("");
  const [querySearch, setQuerySearch] = useState("");
  const [full, setFull] = useState(false);
  const target = useRef<HTMLElement>(null);
  useEffect(() => {
    const timer = window.setTimeout(() => setQuerySearch(search.trim()), 250);
    return () => window.clearTimeout(timer);
  }, [search]);
  useEffect(() => {
    const change = () => setFull(document.fullscreenElement === target.current);
    document.addEventListener("fullscreenchange", change);
    return () => document.removeEventListener("fullscreenchange", change);
  }, []);
  const params = new URLSearchParams({ days: String(days) });
  if (layout) params.set("layout", layout);
  if (environment) params.set("environmentId", environment);
  if (category) params.set("categoryId", category);
  if (querySearch) params.set("search", querySearch);
  const status = useStatus<StatusRow>(
    "/api/v1/health/service-status?" + params.toString(),
    false,
  );
  const controls = (
    <div className="service-status-toolbar">
      <FormField label="Layout">
        <Select value={layout} onChange={(e) => setLayout(e.target.value)}>
          <option value="">Configured layout (all monitored if empty)</option>
          <option value="configured">Configured layout</option>
          <option value="all">All monitored services</option>
        </Select>
      </FormField>
      <FormField label="Search components">
        <Input
          type="search"
          maxLength={80}
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
      </FormField>
      <FormField label="Category">
        <Select
          value={category}
          onChange={(event) => setCategory(event.target.value)}
        >
          <option value="">All categories</option>
          {categories.map((item) => (
            <option key={item.id} value={item.id}>
              {item.name}
            </option>
          ))}
        </Select>
      </FormField>
      <FormField label="History">
        <Select
          value={days}
          onChange={(event) => setDays(Number(event.target.value))}
        >
          {[7, 30, 90].map((n) => (
            <option key={n} value={n}>
              {n} days
            </option>
          ))}
        </Select>
      </FormField>
      <Button onClick={status.refresh} loading={status.pending}>
        <RefreshCw size={16} aria-hidden="true" />
        Refresh
      </Button>
      {document.fullscreenEnabled && (
        <Button
          variant="ghost"
          onClick={() => {
            const task = full
              ? document.exitFullscreen()
              : target.current?.requestFullscreen();
            void task?.catch(() => {});
          }}
        >
          {full ? (
            <Minimize size={16} aria-hidden="true" />
          ) : (
            <Maximize size={16} aria-hidden="true" />
          )}
          {full ? "Exit full screen" : "Full screen"}
        </Button>
      )}
    </div>
  );
  return (
    <section
      ref={target}
      className="internal-service-status"
      aria-label="Service Status"
    >
      {status.error && (
        <Alert tone="warning" title={status.error}>
          {status.response
            ? "Showing the last successful update."
            : "Try refreshing the selected scope."}
        </Alert>
      )}
      {status.response ? (
        <StatusPresentation
          snapshot={status.response}
          controls={controls}
          heading={false}
          access={(item) => (
            <Button
              variant="ghost"
              aria-label={
                (item.componentId
                  ? "View service monitoring for "
                  : "View health history for ") + item.name
              }
              onClick={() =>
                onHistory(item.serviceId, item.checkId, item.environmentId)
              }
            >
              <ExternalLink size={15} aria-hidden="true" />
            </Button>
          )}
        />
      ) : (
        <>
          {controls}
          {status.pending && <LoadingState label="Loading service status" />}
        </>
      )}
    </section>
  );
}
