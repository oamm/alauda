import { useEffect, useId, useRef, useState, type Dispatch, type ReactNode, type SetStateAction } from "react";
import * as Popover from "@radix-ui/react-popover";
import {
  Activity,
  Moon,
  Sun,
  ExternalLink,
  Maximize,
  Minimize,
  Minus,
  RefreshCw,
} from "lucide-react";
import { getPublicServiceStatus, restRequest, type HealthOutcomeSummary } from "../api";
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
  status: Status | "No data";
  startUtc?: string;
  endUtc?: string;
  checkSuccessRate?: number;
  conclusiveRate?: number;
  monitoringCoverage?: number;
  outcomes?: Omit<HealthOutcomeSummary, "total">;
  recordedResults?: number;
  partial?: boolean;
  reason?: string;
  explanation?: string;
  evidenceStartUtc?: string;
};
export type StatusItem = {
  name: string;
  description?: string;
  category?: string;
  status: Status;
  days: Bucket[];
  checkSuccessRate?: number;
  monitoringCoverage?: number;
  historicalAvailability?: number;
  conclusiveRate?: number;
  lastCompletedCheckUtc?: string;
};
type StatusRow = StatusItem & {
  componentId?: string;
  checkId: string;
  evidenceCheckIds?: string[];
  serviceId: string;
  environmentId: string;
};
export type StatusEvidenceInterval = { from: string; to: string; checks: string[] };
export type Snapshot<T> = {
  title: string;
  emptyReason?: string;
  description?: string;
  days: number;
  range?: string;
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
  Operational: "All systems operational",
  Degraded: "Some systems are degraded",
  Unavailable: "One or more systems are unavailable",
  Unknown: "Monitoring status unknown",
};
export const statusRanges = [
  { value: "1h", label: "Last hour" },
  { value: "6h", label: "Last 6 hours" },
  { value: "24h", label: "Last 24 hours" },
  { value: "7d", label: "Last 7 days" },
  { value: "30d", label: "Last 30 days" },
  { value: "90d", label: "Last 90 days" },
];
export function statusRangeValue(range?: string, days?: number) {
  return range || (days && [7, 30, 90].includes(days) ? days + "d" : "24h");
}
export function StatusRangeSelect({
  value,
  set,
  label = "History",
}: {
  value: string;
  set: (value: string) => void;
  label?: string;
}) {
  return (
    <FormField label={label}>
      <Select value={value} onChange={(event) => set(event.target.value)}>
        {statusRanges.map((range) => (
          <option key={range.value} value={range.value}>
            {range.label}
          </option>
        ))}
      </Select>
    </FormField>
  );
}
const rate = new Intl.NumberFormat("en-US", { maximumFractionDigits: 1 });
const dayFormat = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  year: "numeric",
  timeZone: "UTC",
});
const dayLabel = (iso: string) => dayFormat.format(new Date(iso));
const clockFormat = new Intl.DateTimeFormat("en-US", {
  hour: "numeric",
  minute: "2-digit",
  timeZone: "UTC",
});
const relativeFormat = new Intl.RelativeTimeFormat("en-US", {
  numeric: "auto",
});
const percent = (value?: number) =>
  value === undefined ? "—" : rate.format(value) + "%";
function relativeCheck(at: string, snapshot: string) {
  const seconds = Math.max(
    0,
    Math.round((Date.parse(snapshot) - Date.parse(at)) / 1000),
  );
  if (seconds < 60) return relativeFormat.format(-seconds, "second");
  if (seconds < 3600)
    return relativeFormat.format(-Math.floor(seconds / 60), "minute");
  if (seconds < 86400)
    return relativeFormat.format(-Math.floor(seconds / 3600), "hour");
  return relativeFormat.format(-Math.floor(seconds / 86400), "day");
}

function useStatus<T>(path: string, anonymous: boolean, range?: string) {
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
        ? getPublicServiceStatus<Snapshot<T>>(request.signal, range)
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
              [401, 403, 404].includes(Number(failure.status));
            const message = missing
              ? "This status page is unavailable."
              : "The latest status could not be loaded.";
            setState((previous) =>
              !missing &&
              !anonymous &&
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
  }, [path, anonymous, range]);
  return {
    ...(state.path === path
      ? state
      : { pending: true, response: undefined, error: undefined }),
    refresh: () => refresh.current(),
  };
}

function StatusLabel({ status }: { status: Status | "No data" }) {
  if (status === "No data")
    return (
      <span className="service-status-no-data">
        <Minus size={14} aria-hidden="true" />
        No data
      </span>
    );
  return <StatusIndicator domain="availability" status={status} />;
}

function intervalLabel(bucket: Bucket) {
  if (!bucket.startUtc || !bucket.endUtc) return dayLabel(bucket.date) + " UTC";
  const start = new Date(bucket.startUtc);
  const end = new Date(bucket.endUtc);
  const endDay = dayLabel(bucket.endUtc);
  return (
    dayLabel(bucket.startUtc) +
    ", " +
    clockFormat.format(start) +
    " – " +
    (endDay !== dayLabel(bucket.startUtc) ? endDay + ", " : "") +
    clockFormat.format(end) +
    " UTC"
  );
}

const evidenceReasons: Record<string, string> = {
  NoObservations: "No monitoring observations are available for this interval.",
  OutsideRetention: "This interval falls outside the configured retention window.",
  InsufficientEvidence: "Available observations are insufficient to determine availability.",
  ExecutionBlocked: "The recorded checks were blocked before they could establish service availability.",
  MonitoringUnavailable: "The checks were recorded without executing the monitor.",
  ObservationGaps: "Too little of the interval was supported by fresh observations.",
  MixedEvidence: "The interval contains confirmed impairment or both healthy and unhealthy evidence.",
  OperationalEvidence: "The available conclusive observations support normal operation.",
  ConfirmedFailure: "The monitor confirmed a service interruption in this interval.",
  RequiredMonitorEvidence: "The component status reflects evidence from its representative monitors, including any required monitor that lacked evidence or failed.",
};

type ActiveInterval = {
  history: string;
  bucket: string;
  anchor: HTMLButtonElement;
  intent: "hover" | "focus" | "pinned";
};

function bucketKey(bucket: Bucket) {
  return bucket.startUtc || bucket.date;
}

function StatusHistory({ item, range, diagnostic, openEvidence, selection, selectInterval, fullscreen }: {
  item: StatusItem;
  range: string;
  diagnostic: boolean;
  openEvidence?: (bucket: Bucket) => void;
  selection?: ActiveInterval;
  selectInterval: Dispatch<SetStateAction<ActiveInterval | undefined>>;
  fullscreen: Element | null;
}) {
  const [cursor, setCursor] = useState<number>();
  const history = useId();
  const contentId = history + "-evidence";
  const strip = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const action = useRef<HTMLButtonElement>(null);
  const closeTimer = useRef<number>();
  const restoringFocus = useRef(false);
  const active = selection?.history === history ? selection : undefined;
  const activeIndex = active ? item.days.findIndex((bucket) => bucketKey(bucket) === active.bucket) : -1;
  const selectedIndex = Math.min(
    cursor ?? item.days.length - 1,
    item.days.length - 1,
  );
  const detail = item.days[activeIndex];
  const showEvidenceAction = Boolean(openEvidence && detail?.startUtc && detail?.endUtc && detail.recordedResults);
  const rangeLabel =
    statusRanges.find((entry) => entry.value === range)?.label ?? "History";

  useEffect(() => () => window.clearTimeout(closeTimer.current), []);

  function cancelClose() {
    window.clearTimeout(closeTimer.current);
  }

  function close(restoreFocus = false) {
    cancelClose();
    selectInterval((current) => current?.history === history ? undefined : current);
    if (restoreFocus && active?.anchor.isConnected) {
      restoringFocus.current = true;
      active.anchor.focus({ preventScroll: true });
      restoringFocus.current = false;
    }
  }

  function scheduleClose(anchor: HTMLButtonElement) {
    cancelClose();
    // Leave time to cross the gap between the segment and the portalled content.
    closeTimer.current = window.setTimeout(() => {
      selectInterval((current) => current?.anchor === anchor && current.intent === "hover" ? undefined : current);
    }, 180);
  }

  function activate(index: number, anchor: HTMLButtonElement, intent: ActiveInterval["intent"]) {
    cancelClose();
    const next = { history, bucket: bucketKey(item.days[index]), anchor, intent };
    selectInterval((current) => {
      if (current?.anchor !== anchor) return next;
      if (intent === "hover") return current;
      if (current.intent === "pinned") return intent === "pinned" ? undefined : current;
      return next;
    });
  }

  return (
    <>
      <Popover.Root
        open={!!detail}
        onOpenChange={(open) => { if (!open) close(); }}
      >
        <Popover.Anchor virtualRef={{ current: active?.anchor ?? null }} />
        <div
          ref={strip}
          className="service-status-history"
          role="group"
          aria-label={item.name + " monitoring history"}
          style={{
            gridTemplateColumns:
              "repeat(" + item.days.length + ", minmax(0, 1fr))",
          }}
        >
          {item.days.map((bucket, index) => (
            <button
              type="button"
              key={bucketKey(bucket)}
              data-status={bucket.status}
              aria-label={intervalLabel(bucket) + ", " + bucket.status}
              aria-haspopup="dialog"
              aria-expanded={activeIndex === index}
              aria-controls={activeIndex === index ? contentId : undefined}
              tabIndex={index === selectedIndex ? 0 : -1}
              onPointerEnter={(event) => {
                if (event.pointerType === "mouse") activate(index, event.currentTarget, "hover");
              }}
              onPointerLeave={(event) => {
                if (event.pointerType === "mouse") scheduleClose(event.currentTarget);
              }}
              onFocus={(event) => {
                setCursor(index);
                if (!restoringFocus.current) activate(index, event.currentTarget, "focus");
              }}
              onClick={(event) => {
                setCursor(index);
                activate(index, event.currentTarget, "pinned");
              }}
              onKeyDown={(event) => {
                if (event.key === "Escape") {
                  close();
                  return;
                }
                if (event.key === "Tab" && !event.shiftKey && activeIndex === index && action.current) {
                  event.preventDefault();
                  action.current.focus();
                  return;
                }
                const positions: Record<string, number> = {
                  ArrowLeft: index - 1,
                  ArrowRight: index + 1,
                  Home: 0,
                  End: item.days.length - 1,
                };
                if (!(event.key in positions)) return;
                event.preventDefault();
                const next = Math.max(
                  0,
                  Math.min(positions[event.key], item.days.length - 1),
                );
                (
                  event.currentTarget.parentElement?.children[next] as
                    HTMLElement | undefined
                )?.focus();
              }}
            />
          ))}
        </div>
        {detail && (
          <Popover.Portal
            container={active?.anchor.closest(".alauda-dialog") ?? fullscreen}
          >
            <Popover.Content
              id={contentId}
              ref={content}
              className="service-status-interval"
              side="top"
              sideOffset={6}
              align="center"
              collisionPadding={8}
              hideWhenDetached
              onPointerEnter={cancelClose}
              onPointerLeave={() => { if (active) scheduleClose(active.anchor); }}
              onFocusCapture={() => {
                cancelClose();
                selectInterval((current) => current?.history === history && current.intent === "hover"
                  ? { ...current, intent: "focus" }
                  : current);
              }}
              onInteractOutside={(event) => {
                if (strip.current?.contains(event.target as Node)) event.preventDefault();
              }}
              onEscapeKeyDown={(event) => {
                event.preventDefault();
                close(content.current?.contains(document.activeElement));
              }}
              onOpenAutoFocus={(event) => event.preventDefault()}
              onCloseAutoFocus={(event) => event.preventDefault()}
              aria-label="Interval evidence"
            >
              <strong>{intervalLabel(detail)}</strong>
              <StatusLabel status={detail.status} />
              {detail.partial && <small>Interval in progress</small>}
              <p>{detail.explanation || evidenceReasons[detail.reason ?? ""] ||
                (detail.status === "No data" ? evidenceReasons.NoObservations : evidenceReasons.InsufficientEvidence)}</p>
              {diagnostic && (
                <dl>
                  <div><dt>Recorded results</dt><dd>{detail.recordedResults ?? 0}</dd></div>
                  <div><dt>Passed</dt><dd>{detail.outcomes?.passed ?? 0}</dd></div>
                  <div><dt>Failed</dt><dd>{detail.outcomes?.failed ?? 0}</dd></div>
                  <div><dt>Unknown</dt><dd>{detail.outcomes?.unknown ?? 0}</dd></div>
                  <div><dt>Blocked</dt><dd>{detail.outcomes?.blocked ?? 0}</dd></div>
                  <div><dt>Not executed</dt><dd>{detail.outcomes?.notExecuted ?? 0}</dd></div>
                  <div><dt>Check success</dt><dd>{percent(detail.checkSuccessRate)}</dd></div>
                  <div><dt>Conclusive results</dt><dd>{percent(detail.conclusiveRate)}</dd></div>
                  <div><dt>Monitoring coverage</dt><dd>{percent(detail.monitoringCoverage)}</dd></div>
                </dl>
              )}
              {showEvidenceAction &&
                <Button ref={action} size="sm" onKeyDownCapture={(event) => {
                  if (event.key !== "Tab") return;
                  if (event.shiftKey) {
                    event.preventDefault();
                    active?.anchor.focus({ preventScroll: true });
                  } else {
                    close(true);
                  }
                }} onClick={() => { close(); openEvidence?.(detail); }}>View matching results</Button>}
            </Popover.Content>
          </Popover.Portal>
        )}
      </Popover.Root>
      <div className="service-status-touch-history">
        <Select
          aria-label={"Inspect interval for " + item.name}
          value={activeIndex < 0 ? "" : activeIndex}
          onChange={(event) => {
            if (!event.target.value) { close(); return; }
            const index = Number(event.target.value);
            const anchor = strip.current?.querySelectorAll("button")[index];
            if (anchor) {
              setCursor(index);
              activate(index, anchor, "pinned");
            }
          }}
        >
          <option value="">Inspect interval</option>
          {item.days.map((bucket, index) => (
            <option key={bucket.startUtc || bucket.date} value={index}>
              {intervalLabel(bucket)} · {bucket.status}
            </option>
          ))}
        </Select>
      </div>
      <div className="service-status-timeline-labels">
        <span>{rangeLabel}</span>
        <span>Now</span>
      </div>
      <div className="service-status-history-footer">
        {diagnostic && <>
          <span title="Passed checks divided by conclusive checks in the selected range">Check success <strong>{percent(item.checkSuccessRate)}</strong></span>
          <span title="Conclusive checks divided by completed recorded results">Conclusive results <strong>{percent(item.conclusiveRate)}</strong></span>
          <span title="Share of the displayed interval supported by fresh operational evidence">Monitoring coverage <strong>{percent(item.monitoringCoverage)}</strong></span>
        </>}
        <span title="Operational time divided by the displayed interval when it has complete monitoring evidence">
          Historical availability <strong>{item.historicalAvailability == null ? "Insufficient evidence" : percent(item.historicalAvailability)}</strong>
        </span>
      </div>
    </>
  );
}

export function StatusPresentation<T extends StatusItem>({
  snapshot,
  controls,
  historyControl,
  access,
  heading = true,
  filtered = false,
  openComponent,
  inspectInterval,
  diagnostic = false,
}: {
  snapshot: Snapshot<T>;
  controls?: ReactNode;
  historyControl?: ReactNode;
  access?: (item: T) => ReactNode;
  heading?: boolean;
  filtered?: boolean;
  openComponent?: (item: T) => void;
  inspectInterval?: (item: T, bucket: Bucket) => void;
  diagnostic?: boolean;
}) {
  const [limit, setLimit] = useState(25);
  const [selection, selectInterval] = useState<ActiveInterval>();
  const [fullscreen, setFullscreen] = useState(() => document.fullscreenElement);
  useEffect(() => {
    const update = () => setFullscreen(document.fullscreenElement);
    document.addEventListener("fullscreenchange", update);
    return () => document.removeEventListener("fullscreenchange", update);
  }, []);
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
    [snapshot.summary.total, filtered ? "Matching components" : "Components"],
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
            <strong>
              {snapshot.overall === "Unknown" &&
              snapshot.summary.total > snapshot.summary.unknown
                ? "Monitoring status partially unknown"
                : statements[snapshot.overall]}
            </strong>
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
      <div className="service-status-snapshot">
        <p className="service-status-updated">
          Last updated{" "}
          <time dateTime={snapshot.updatedAt}>
            {dayLabel(snapshot.updatedAt)},{" "}
            {clockFormat.format(new Date(snapshot.updatedAt))} UTC
          </time>
        </p>
        {historyControl}
      </div>
      {snapshot.limited && (
        <Alert tone="warning" title="Component limit reached">
          This snapshot includes up to 250 matching checks.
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
              ? "Add components in Service Status configuration."
              : snapshot.emptyReason === "NoMatchingComponents"
                ? "Adjust the filters to view more components."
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
            {label && (
              <h2>
                {label}
                <small>
                  {items.length}{" "}
                  {items.length === 1 ? "component" : "components"}
                </small>
              </h2>
            )}
            {items.map((item, index) => (
              <article className="service-status-item" key={JSON.stringify([item.name, item.description, index])}>
                <div className="service-status-item-heading">
                  <div>
                    <h3>
                      {openComponent ? (
                        <button
                          type="button"
                          className="service-status-component-link"
                          onClick={() => openComponent(item)}
                        >
                          {item.name}
                        </button>
                      ) : (
                        item.name
                      )}
                    </h3>
                    {item.description && <p>{item.description}</p>}
                    {diagnostic && (item.lastCompletedCheckUtc ? (
                      <p>
                        Last check{" "}
                        <time
                          dateTime={item.lastCompletedCheckUtc}
                          title={
                            dayLabel(item.lastCompletedCheckUtc) +
                            ", " +
                            clockFormat.format(
                              new Date(item.lastCompletedCheckUtc),
                            ) +
                            " UTC"
                          }
                        >
                          {relativeCheck(
                            item.lastCompletedCheckUtc,
                            snapshot.updatedAt,
                          )}
                        </time>
                      </p>
                    ) : (
                      access && <p>Last check —</p>
                    ))}
                  </div>
                  <div className="service-status-actions">
                    <StatusLabel status={item.status} />
                    {access?.(item)}
                  </div>
                </div>
                <StatusHistory
                  key={statusRangeValue(snapshot.range, snapshot.days)}
                  item={item}
                  range={statusRangeValue(snapshot.range, snapshot.days)}
                  diagnostic={diagnostic}
                  selection={selection}
                  selectInterval={selectInterval}
                  fullscreen={fullscreen}
                  openEvidence={inspectInterval ? (bucket) => inspectInterval(item, bucket) : undefined}
                />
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
          <StatusLabel status="No data" />
        </div>
      )}
      {snapshot.items.some((item) =>
        item.days.some((bucket) => bucket.status === "No data"),
      ) && (
        <p className="service-status-updated">
          No data marks intervals without retained monitoring results.
        </p>
      )}
    </div>
  );
}

export function PublicServiceStatus({
  preview = false,
  theme,
}: {
  preview?: boolean;
  theme?: { dark: boolean; toggle: () => void };
}) {
  const [range, setRange] = useState("");
  const status = useStatus<StatusItem>(
    serviceStatusSettingsURL + "/preview" + (range ? "?range=" + range : ""),
    !preview,
    range || undefined,
  );
  const [localDark, setDark] = useState(
    () =>
      localStorage.getItem("alauda.theme") === "dark" ||
      (localStorage.getItem("alauda.theme") === null &&
        window.matchMedia?.("(prefers-color-scheme: dark)").matches),
  );
  const dark = theme?.dark ?? localDark;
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
        <StatusPresentation
          snapshot={status.response}
          historyControl={
            <StatusRangeSelect
              value={
                range ||
                statusRangeValue(status.response.range, status.response.days)
              }
              set={setRange}
            />
          }
        />
      ) : (
        status.pending && <LoadingState label="Loading service status" />
      )}
    </>
  );
  const Body = preview ? "div" : "main";
  return (
    <div className="public-service-status" data-preview={preview || undefined}>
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
              if (theme) {
                theme.toggle();
                return;
              }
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
      <Body className="public-status-frame public-status-body">{content}</Body>
      <footer className="public-status-frame">Powered by Alauda</footer>
    </div>
  );
}

export function InternalServiceStatus({
  environment,
  categories,
  onHistory,
  onService,
}: {
  environment: string;
  categories: { id: string; name: string }[];
  onHistory: (service: string, check: string, environment: string, interval?: StatusEvidenceInterval) => void;
  onService?: (service: string, environment: string) => void;
}) {
  const [range, setRange] = useState("");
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
  const params = new URLSearchParams();
  if (range) params.set("range", range);
  if (environment) params.set("environmentId", environment);
  if (category) params.set("categoryId", category);
  if (querySearch) params.set("search", querySearch);
  const status = useStatus<StatusRow>(
    "/api/v1/health/service-status?" + params.toString(),
    false,
  );
  const controls = (
    <div className="service-status-toolbar">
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
      <StatusRangeSelect
        value={
          range ||
          statusRangeValue(status.response?.range, status.response?.days)
        }
        set={setRange}
      />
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
          filtered={Boolean(querySearch || category)}
          diagnostic
          inspectInterval={(item, bucket) => {
            if (bucket.startUtc && bucket.endUtc) onHistory(item.serviceId, "", item.environmentId, {
              from: bucket.evidenceStartUtc ?? bucket.startUtc, to: bucket.endUtc, checks: item.evidenceCheckIds ?? [item.checkId],
            });
          }}
          openComponent={
            onService
              ? (item: StatusRow) =>
                  onService(item.serviceId, item.environmentId)
              : undefined
          }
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
