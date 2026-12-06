import type { ServiceMonitoringOverview } from "../api";
import { formatTimestamp } from "../utils/format";
import { Tooltip } from "./ui";

type Bucket = NonNullable<ServiceMonitoringOverview["timeline"]>[number];

export function AvailabilityTimeline({ timeline }: { timeline: Bucket[] }) {
  return (
    <div
      className="cockpit-timeline"
      role="group"
      aria-label="Availability by half-hour in the last 24 hours"
    >
      {timeline.map((bucket, index) => {
        const total = (Date.parse(bucket.to) - Date.parse(bucket.from)) / 1000;
        const known =
          bucket.healthySeconds +
          bucket.degradedSeconds +
          bucket.unhealthySeconds;
        const unknown = Math.max(0, total - known);
        const label = `${formatTimestamp(bucket.from)} to ${formatTimestamp(bucket.to)}. ${Math.round(bucket.healthySeconds)}s healthy, ${Math.round(bucket.degradedSeconds)}s degraded, ${Math.round(bucket.unhealthySeconds)}s unhealthy, ${Math.round(unknown)}s without observations.`;
        return (
          <Tooltip key={bucket.from} label={label}>
            <span
              className="cockpit-bucket"
              aria-label={label}
              role="img"
              title={label}
              tabIndex={index === 0 ? 0 : -1}
              onKeyDown={(event) => {
                const element = event.currentTarget;
                const next =
                  event.key === "ArrowRight"
                    ? element.nextElementSibling
                    : event.key === "ArrowLeft"
                      ? element.previousElementSibling
                      : undefined;
                if (next instanceof HTMLElement) {
                  event.preventDefault();
                  next.focus();
                }
              }}
            >
              {(
                [
                  ["success", bucket.healthySeconds],
                  ["warning", bucket.degradedSeconds],
                  ["danger", bucket.unhealthySeconds],
                  ["neutral", unknown],
                ] as const
              ).map(
                ([state, seconds]) =>
                  seconds > 0 && (
                    <i
                      key={state}
                      data-state={state}
                      style={{ flexGrow: seconds }}
                    />
                  ),
              )}
            </span>
          </Tooltip>
        );
      })}
    </div>
  );
}

export function CheckDurationChart({
  samples,
  label,
}: {
  samples: NonNullable<ServiceMonitoringOverview["durations"]>;
  label: string;
}) {
  if (samples.length < 2) return null;
  const end = Date.parse(samples[samples.length - 1].timestamp);
  const start = Date.parse(samples[0].timestamp);
  if (end <= start) return null;
  const max = Math.max(1, ...samples.map(({ durationMs }) => durationMs));
  const points = samples.map(({ timestamp, durationMs }) => ({
    x: 2 + (236 * (Date.parse(timestamp) - start)) / (end - start),
    y: 35 - (32 * durationMs) / max,
    label: `${formatTimestamp(timestamp)}: ${durationMs} ms`,
  }));
  return (
    <svg
      className="cockpit-sparkline"
      viewBox="0 0 240 38"
      role="img"
      aria-label={`${label}. ${samples.length} samples. Maximum ${max} ms.`}
    >
      <polyline
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
        vectorEffect="non-scaling-stroke"
        points={points.map(({ x, y }) => `${x},${y}`).join(" ")}
      />
      {points.map(({ x, y, label: pointLabel }, index) => (
        <circle key={index} cx={x} cy={y} r={2}>
          <title>{pointLabel}</title>
        </circle>
      ))}
    </svg>
  );
}
