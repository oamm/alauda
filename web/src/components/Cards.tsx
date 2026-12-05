import type { LucideIcon } from "lucide-react";
import { Card } from "./ui/layout";
import { AvailabilitySummary } from "../api";
import {
  availabilitySeverity,
  formatAvailability,
  formatDuration,
  pluralize,
} from "../utils/format";

export function MetricCard({
  label,
  value,
  icon: Icon,
}: {
  label: string;
  value: number;
  icon: LucideIcon;
}) {
  return (
    <Card className="alauda-metric-card">
      <dl>
        <dt>{label}</dt>
        <dd>{value}</dd>
      </dl>
      <Icon size={18} aria-hidden="true" />
    </Card>
  );
}

export function AvailabilityCard({
  label,
  summary,
}: {
  label: string;
  summary?: AvailabilitySummary;
}) {
  const observedAvailability = summary?.observedAvailabilityPercent;
  const severity = availabilitySeverity(observedAvailability);
  const severityLabel =
    severity === "critical"
      ? "Critical availability"
      : severity === "degraded"
        ? "Degraded availability"
        : severity === "healthy"
          ? "Healthy availability"
          : "Availability unknown";

  return (
    <div className={`availability-card availability-card-${severity}`}>
      <span>{label}</span>
      <strong>{formatAvailability(observedAvailability)}</strong>
      <em>{severityLabel}</em>
      <div className="availability-bar" aria-hidden="true">
        <span
          style={{
            width: `${Math.max(
              0,
              Math.min(100, observedAvailability ?? 0),
            )}%`,
          }}
        />
      </div>
      <small>
        {formatDuration(summary?.downtimeSeconds)} downtime ·{" "}
        {pluralize(summary?.incidentCount ?? 0, "incident")}
      </small>
    </div>
  );
}
