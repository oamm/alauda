import {
  CalendarDate,
  Time,
  fromDate,
  getLocalTimeZone,
  startOfWeek,
  toCalendarDate,
  toCalendarDateTime,
  toTime,
  toZoned,
} from "@internationalized/date";

import { dateLocale } from "./date-format";
export type TimeZone = "local" | "utc";
export const timeZonePreference = "alauda.time-zone";

export const quickRanges = [
  { id: "5m", label: "Last 5 minutes", minutes: 5 },
  { id: "15m", label: "Last 15 minutes", minutes: 15 },
  { id: "30m", label: "Last 30 minutes", minutes: 30 },
  { id: "1h", label: "Last 1 hour", minutes: 60 },
  { id: "3h", label: "Last 3 hours", minutes: 180 },
  { id: "6h", label: "Last 6 hours", minutes: 360 },
  { id: "12h", label: "Last 12 hours", minutes: 720 },
  { id: "24h", label: "Last 24 hours", minutes: 1440 },
  { id: "48h", label: "Last 48 hours", minutes: 2880 },
  { id: "7d", label: "Last 7 days", minutes: 10080 },
  { id: "14d", label: "Last 14 days", minutes: 20160 },
  { id: "30d", label: "Last 30 days", minutes: 43200 },
  { id: "today", label: "Today" },
  { id: "yesterday", label: "Yesterday" },
  { id: "week", label: "This week" },
  { id: "month", label: "This month" },
] as const;

export type Preset = (typeof quickRanges)[number]["id"];
export type TimeRange =
  | { type: "all" }
  | { type: "relative"; preset: Preset }
  | { type: "absolute"; from?: string; to?: string };
export type WallTime = {
  date: CalendarDate | null;
  time: Time | null;
  original?: string;
};

export const absoluteFields = ["from", "to"] as const;

export function timeZoneName(zone: TimeZone) {
  return zone === "utc" ? "UTC" : getLocalTimeZone();
}

export function readTimeZone(value: string | null): TimeZone {
  if (value === "utc" || value === "local") return value;
  return localStorage.getItem(timeZonePreference) === "utc" ? "utc" : "local";
}

export function readTimeRange(params: URLSearchParams): TimeRange {
  const match = quickRanges.find(({ id }) => id === params.get("timeRange"));
  if (match) return { type: "relative", preset: match.id };
  const from = params.get("from") || undefined;
  const to = params.get("to") || undefined;
  return from || to ? { type: "absolute", from, to } : { type: "all" };
}

export function resolveTimeRange(
  range: TimeRange,
  zone: string,
  now = new Date(),
  endBoundary: "inclusive" | "exclusive" = "inclusive",
) {
  if (range.type === "all") return {};
  if (range.type === "absolute") {
    const from = isoTimestamp(range.from);
    const to = isoTimestamp(range.to);
    if (from && to && from > to) throw new Error("From must not be after To.");
    return { from, to };
  }

  const entry = quickRanges.find(({ id }) => id === range.preset)!;
  if ("minutes" in entry) {
    return {
      from: new Date(now.getTime() - entry.minutes * 60000).toISOString(),
      to: now.toISOString(),
    };
  }
  const today = toCalendarDate(fromDate(now, zone));
  switch (entry.id) {
    case "today":
      return { from: today.toDate(zone).toISOString(), to: now.toISOString() };
    case "yesterday":
      return {
        from: today.subtract({ days: 1 }).toDate(zone).toISOString(),
        to: new Date(today.toDate(zone).getTime() - (endBoundary === "inclusive" ? 1 : 0)).toISOString(),
      };
    case "week":
      return {
        from: startOfWeek(today, dateLocale).toDate(zone).toISOString(),
        to: now.toISOString(),
      };
    case "month":
      return {
        from: today.set({ day: 1 }).toDate(zone).toISOString(),
        to: now.toISOString(),
      };
  }
}

function isoTimestamp(value?: string) {
  if (!value) return undefined;
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) throw new Error("Enter valid dates.");
  return date.toISOString();
}

export function toWallTime(value: string | undefined, zone: string): WallTime {
  if (!value || !Number.isFinite(Date.parse(value)))
    return { date: null, time: null };
  const zoned = fromDate(new Date(value), zone);
  return {
    date: toCalendarDate(zoned),
    time: toTime(zoned),
    original: zoned.toDate().toISOString(),
  };
}

export function resolveWallTime(value: WallTime, zone: string) {
  if (!value.date && !value.time) return undefined;
  if (!value.date || !value.time)
    throw new Error("Enter both a date and a time.");
  const wallTime = toCalendarDateTime(value.date, value.time);
  if (
    value.original &&
    toCalendarDateTime(fromDate(new Date(value.original), zone)).compare(
      wallTime,
    ) === 0
  ) {
    return value.original;
  }
  try {
    return toZoned(wallTime, zone, "reject").toDate().toISOString();
  } catch {
    throw new Error(
      "This local time is skipped or repeated. Choose another time or use UTC.",
    );
  }
}
