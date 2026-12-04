import type { DiscoveryActivity, DiscoveryInsights } from "../api";

export const discoveryActivityLabels: Record<DiscoveryActivity, string> = {
  RECENT: "Recently discovered",
  IDLE: "Not recently discovered",
  INACTIVE: "Inactive discovery",
  NEVER_DISCOVERED: "Never discovered",
};

export function discoveryRelativeTime(
  timestamp: string,
  now: number,
  compact: boolean,
) {
  const minutes = Math.max(
    0,
    Math.floor((now - new Date(timestamp).getTime()) / 60_000),
  );
  if (minutes === 0) return "just now";
  const [value, short, unit] =
    minutes < 60
      ? ([minutes, "m", "minute"] as const)
      : minutes < 1440
        ? ([Math.floor(minutes / 60), "h", "hour"] as const)
        : ([Math.floor(minutes / 1440), "d", "day"] as const);
  return compact
    ? `${value}${short} ago`
    : `${value} ${unit}${value === 1 ? "" : "s"} ago`;
}

export function discoveryRowText(insights: DiscoveryInsights, now: number) {
  if (!insights.trackingEnabled) return "Discovery tracking disabled";
  if (!insights.lastDiscoveredAt) return "Never discovered";
  return `Discovered ${discoveryRelativeTime(insights.lastDiscoveredAt, now, true)}`;
}
