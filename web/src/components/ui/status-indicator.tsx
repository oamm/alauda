import {
  CircleCheck,
  CircleHelp,
  CircleMinus,
  CircleX,
  Info,
  TriangleAlert,
  type LucideIcon,
} from "lucide-react";
import { cn } from "../../lib/utils";
import { Tooltip } from "./tooltip";

export const semanticIcons = {
  success: CircleCheck,
  warning: TriangleAlert,
  danger: CircleX,
  information: Info,
  neutral: CircleHelp,
};

type StatusRole = keyof typeof semanticIcons;
export type StatusDefinition = {
  role: StatusRole;
  label: string;
  icon?: LucideIcon;
};

const disabled = {
  role: "neutral",
  label: "Disabled",
  icon: CircleMinus,
} as const;
const unknown = { role: "neutral", label: "Unknown" } as const;
const succeeded = { role: "success", label: "Succeeded" } as const;
const failed = { role: "danger", label: "Failed" } as const;
const noResult = { role: "neutral", label: "No result" } as const;

const statuses = {
  health: {
    healthy: { role: "success", label: "Healthy" },
    degraded: { role: "warning", label: "Degraded" },
    unhealthy: { role: "danger", label: "Unhealthy" },
    pending: { role: "information", label: "Pending" },
    unknown,
    unspecified: unknown,
    disabled,
  },
  configuration: {
    enabled: { role: "information", label: "Enabled" },
    disabled,
  },
  monitoring: {
    configured: { role: "information", label: "Configured" },
    "not configured": {
      role: "neutral",
      label: "Not configured",
      icon: CircleMinus,
    },
  },
  incident: {
    open: { role: "warning", label: "Open" },
    resolved: { role: "information", label: "Resolved", icon: CircleCheck },
    unspecified: unknown,
  },
  severity: {
    critical: { role: "danger", label: "Critical" },
    error: { role: "danger", label: "Error" },
    warning: { role: "warning", label: "Warning" },
    info: { role: "information", label: "Info" },
    information: { role: "information", label: "Information" },
  },
  execution: {
    success: succeeded,
    failure: failed,
    // The check catalog exposes the last execution using these API values.
    healthy: succeeded,
    unhealthy: failed,
    unknown: noResult,
  },
  security: {
    active: { role: "information", label: "Active" },
    disabled,
    expired: { role: "neutral", label: "Expired", icon: CircleMinus },
    revoked: { role: "neutral", label: "Revoked", icon: CircleMinus },
  },
} satisfies Record<string, Record<string, StatusDefinition>>;

type StatusDomain = keyof typeof statuses;
type StatusVariant = "icon" | "inline" | "badge";

export function resolveStatus(
  domain: StatusDomain,
  status?: string,
): StatusDefinition {
  const value = status?.trim();
  const map: Record<string, StatusDefinition> = statuses[domain];
  const normalized = value?.toLowerCase() ?? "";
  const key =
    domain === "health"
      ? normalized.replace(/^health_state_/, "")
      : domain === "incident"
        ? normalized.replace(/^incident_state_/, "")
        : normalized;
  if (Object.prototype.hasOwnProperty.call(map, key)) return map[key];
  if (value) return { role: "neutral", label: value };
  return domain === "execution" ? noResult : unknown;
}

export const healthFilterValues = [
  "healthy",
  "degraded",
  "unhealthy",
  "unknown",
] as const;

export function StatusIndicator({
  domain,
  status,
  variant = "inline",
  label,
  className,
}: {
  domain: StatusDomain;
  status?: string;
  variant?: StatusVariant;
  label?: string;
  className?: string;
}) {
  const definition = resolveStatus(domain, status);
  const Icon = definition.icon ?? semanticIcons[definition.role];
  const text = label ?? definition.label;
  const iconOnly = variant === "icon";
  const indicator = (
    <span
      className={cn("alauda-status", className)}
      data-semantic-role={definition.role}
      data-status-variant={variant}
      role={iconOnly ? "img" : undefined}
      aria-label={iconOnly ? text : undefined}
    >
      <Icon
        size={iconOnly ? 16 : variant === "badge" ? 12 : 14}
        strokeWidth={1.75}
        aria-hidden="true"
      />
      {!iconOnly && <span>{text}</span>}
    </span>
  );
  return iconOnly ? <Tooltip label={text}>{indicator}</Tooltip> : indicator;
}

type HealthStatusProps = Omit<
  React.ComponentProps<typeof StatusIndicator>,
  "domain"
>;
export function HealthStatus(props: HealthStatusProps) {
  return <StatusIndicator domain="health" {...props} />;
}

export function ExecutionStatus({
  success,
  normalizedStatus,
  variant,
}: {
  success: boolean;
  normalizedStatus?: string;
  variant?: StatusVariant;
}) {
  if (normalizedStatus) return <HealthStatus status={normalizedStatus} variant={variant} />;
  return (
    <StatusIndicator
      domain="execution"
      status={success ? "success" : "failure"}
      variant={variant}
    />
  );
}
