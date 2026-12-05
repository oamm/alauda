import { useId, useState } from "react";
import {
  Button as AriaButton,
  Dialog,
  DialogTrigger,
  Heading,
  Popover,
} from "react-aria-components";
import { CalendarDays, ChevronDown, Clock } from "lucide-react";
import {
  absoluteFields,
  quickRanges,
  resolveWallTime,
  timeZoneName,
  toWallTime,
  type Preset,
  type TimeRange,
  type TimeZone,
  type WallTime,
} from "../../lib/time-range";
import { Button } from "./button";
import { Select } from "./controls";
import { DatePicker, TimePicker, useTimeOverlayRoot } from "./date-time";
import { formatDateTime } from "../../lib/date-format";

type Constraints = {
  min?: string;
  max?: string;
  allowFuture?: boolean;
  maxDurationMs?: number;
};
type Boundary = (typeof absoluteFields)[number];
type Props = {
  value: TimeRange;
  zone: TimeZone;
  onChange: (range: TimeRange, zone: TimeZone) => void;
  presets?: readonly Preset[];
  allowAllTime?: boolean;
  allowOpenEnded?: boolean;
  constraints?: Constraints;
};

export function TimeZoneSelector({
  value,
  onChange,
}: {
  value: TimeZone;
  onChange: (zone: TimeZone) => void;
}) {
  return (
    <label className="alauda-time-zone">
      <span>Time zone</span>
      <Select
        value={value}
        onChange={(event) => onChange(event.target.value as TimeZone)}
      >
        <option value="local">Local time ({timeZoneName("local")})</option>
        <option value="utc">UTC (UTC+00:00)</option>
      </Select>
    </label>
  );
}

function draftFor(value: TimeRange, zone: TimeZone) {
  return {
    mode: value,
    zone,
    from: toWallTime(
      value.type === "absolute" ? value.from : undefined,
      timeZoneName(zone),
    ),
    to: toWallTime(
      value.type === "absolute" ? value.to : undefined,
      timeZoneName(zone),
    ),
  };
}

function rangeLabel(value: TimeRange, zone: TimeZone) {
  if (value.type === "all") return "All time";
  if (value.type === "relative")
    return (
      quickRanges.find(({ id }) => id === value.preset)?.label ?? "Time range"
    );
  const format = (at: string) =>
    formatDateTime(
      at,
      timeZoneName(zone),
      !/T\d\d:\d\d:00(?:\.000)?Z$/.test(at),
    );
  if (value.from && value.to)
    return `${format(value.from)} – ${format(value.to)}`;
  if (value.from) return `From ${format(value.from)}`;
  return value.to ? `Until ${format(value.to)}` : "Custom range";
}

export function TimeRangePicker({
  value,
  zone,
  onChange,
  presets,
  allowAllTime,
  allowOpenEnded,
  constraints,
}: Props) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(() => draftFor(value, zone));
  const [portal, overlayRoot] = useTimeOverlayRoot();
  const fromError = useId();
  const toError = useId();
  const label = rangeLabel(value, zone);
  const zoneName = timeZoneName(draft.zone);
  const values: Partial<Record<Boundary, string>> = {};
  const errors: Partial<Record<Boundary, string>> = {};
  for (const field of absoluteFields) {
    try {
      const at = resolveWallTime(draft[field], zoneName);
      values[field] = at;
      if (!at) continue;
      const instant = Date.parse(at);
      if (constraints?.min && instant < Date.parse(constraints.min))
        errors[field] = "Choose a later date and time.";
      if (constraints?.max && instant > Date.parse(constraints.max))
        errors[field] = "Choose an earlier date and time.";
      if (constraints?.allowFuture === false && instant > Date.now())
        errors[field] = "Future dates are unavailable.";
    } catch (error) {
      errors[field] =
        error instanceof Error ? error.message : "Enter a valid date and time.";
    }
  }
  if (!errors.to && values.from && values.to) {
    const duration = Date.parse(values.to) - Date.parse(values.from);
    if (duration <= 0) errors.to = "To must be after From.";
    else if (
      constraints?.maxDurationMs !== undefined &&
      duration > constraints.maxDurationMs
    )
      errors.to = "Choose a shorter time range.";
  }
  const absoluteValid =
    !errors.from &&
    !errors.to &&
    (allowOpenEnded
      ? Boolean(values.from || values.to)
      : Boolean(values.from && values.to));

  function apply(range: TimeRange) {
    onChange(range, draft.zone);
    setOpen(false);
  }

  function updateBoundary(field: Boundary, value: Partial<WallTime>) {
    setDraft((current) => ({
      ...current,
      mode: { type: "absolute" },
      [field]: { ...current[field], ...value, original: undefined },
    }));
  }

  function changeZone(next: TimeZone) {
    const name = timeZoneName(next);
    setDraft((current) => ({
      ...current,
      zone: next,
      from: values.from ? toWallTime(values.from, name) : current.from,
      to: values.to ? toWallTime(values.to, name) : current.to,
    }));
  }

  return (
    <div ref={overlayRoot} className="alauda-time-range">
      <span className="alauda-time-range-label">Time range</span>
      <DialogTrigger
        isOpen={open}
        onOpenChange={(next) => {
          if (next) setDraft(draftFor(value, zone));
          setOpen(next);
        }}
      >
        <AriaButton
          className="alauda-time-range-trigger alauda-temporal-control"
          aria-label={`Time range: ${label}`}
        >
          {value.type === "absolute" ? (
            <CalendarDays size={16} />
          ) : (
            <Clock size={16} />
          )}
          <span
            className="alauda-truncate"
            title={`${label} (${timeZoneName(zone)})`}
          >
            {label}
          </span>
          <ChevronDown size={16} />
        </AriaButton>
        <Popover
          className="alauda-temporal-popover alauda-time-range-popover"
          placement="bottom start"
          offset={8}
          UNSTABLE_portalContainer={portal}
        >
          <Dialog
            aria-label="Choose time range"
            className="alauda-time-range-dialog"
          >
            <section className="alauda-quick-ranges" aria-label="Quick ranges">
              <h3>Quick ranges</h3>
              <div>
                {allowAllTime && (
                  <Button
                    variant="ghost"
                    aria-pressed={draft.mode.type === "all"}
                    onClick={() => apply({ type: "all" })}
                  >
                    All time
                  </Button>
                )}
                {quickRanges
                  .filter(({ id }) => !presets || presets.includes(id))
                  .map(({ id, label: presetLabel }) => (
                    <Button
                      key={id}
                      variant="ghost"
                      aria-pressed={
                        draft.mode.type === "relative" &&
                        draft.mode.preset === id
                      }
                      onClick={() => apply({ type: "relative", preset: id })}
                    >
                      {presetLabel}
                    </Button>
                  ))}
                <Button
                  variant="ghost"
                  aria-pressed={draft.mode.type === "absolute"}
                  onClick={() =>
                    setDraft((current) => ({
                      ...current,
                      mode: { type: "absolute" },
                    }))
                  }
                >
                  Custom range
                </Button>
              </div>
            </section>
            <form
              className="alauda-absolute-range"
              onSubmit={(event) => {
                event.preventDefault();
                if (draft.mode.type === "absolute") {
                  if (absoluteValid) apply({ type: "absolute", ...values });
                } else apply(draft.mode);
              }}
            >
              <Heading slot="title">Absolute time range</Heading>
              {absoluteFields.map((field) => {
                const name = field === "from" ? "From" : "To";
                const errorId = field === "from" ? fromError : toError;
                return (
                  <fieldset
                    key={field}
                    aria-describedby={errors[field] ? errorId : undefined}
                  >
                    <legend>{name}</legend>
                    <div className="alauda-time-boundary">
                      <DatePicker
                        label={`${name} date`}
                        compactLabel
                        value={draft[field].date}
                        onChange={(date) => updateBoundary(field, { date })}
                      />
                      <TimePicker
                        label={`${name} time`}
                        compactLabel
                        value={draft[field].time}
                        granularity={
                          draft[field].time?.second ? "second" : "minute"
                        }
                        onChange={(time) => updateBoundary(field, { time })}
                      />
                      {allowOpenEnded &&
                        (draft[field].date || draft[field].time) && (
                          <Button
                            variant="ghost"
                            size="sm"
                            onClick={() =>
                              updateBoundary(field, { date: null, time: null })
                            }
                          >
                            Clear {field}
                          </Button>
                        )}
                    </div>
                    {errors[field] && (
                      <p id={errorId} className="alauda-temporal-error">
                        {errors[field]}
                      </p>
                    )}
                  </fieldset>
                );
              })}
              <TimeZoneSelector value={draft.zone} onChange={changeZone} />
              <div className="alauda-time-actions">
                <Button onClick={() => setOpen(false)}>Cancel</Button>
                <Button
                  type="submit"
                  variant="primary"
                  disabled={draft.mode.type === "absolute" && !absoluteValid}
                >
                  Apply range
                </Button>
              </div>
            </form>
          </Dialog>
        </Popover>
      </DialogTrigger>
    </div>
  );
}
