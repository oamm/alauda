import {
  CircleCheck,
  CircleDashed,
  CircleHelp,
  CircleMinus,
  CircleX,
  Clock,
  ClockAlert,
  History,
  Info,
  Lock,
  PauseCircle,
  LoaderCircle,
  Network,
  Shield,
  ShieldAlert,
  ShieldCheck,
  ShieldX,
  TriangleAlert,
  WifiOff,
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
  maintenance: Clock,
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
  availability: {
    operational: { role: "success", label: "Operational" },
    degraded: { role: "warning", label: "Degraded" },
    unavailable: { role: "danger", label: "Unavailable" },
    unknown,
    maintenance: { role: "maintenance", label: "Maintenance" },
  },
  policy: {
    enforced: { role: "success", label: "Security enforced", icon: ShieldCheck },
    default: { role: "neutral", label: "Deny", icon: Shield },
    allow: { role: "success", label: "Allow", icon: ShieldCheck },
    deny: { role: "danger", label: "Deny", icon: ShieldX },
    protected: { role: "neutral", label: "Protected", icon: Lock },
    disabled,
    blocked: { role: "warning", label: "Blocked", icon: ShieldAlert },
  },
  administration: {
    active: { role: "success", label: "Active" },
    allow: { role: "success", label: "Allow" },
    allowed: { role: "success", label: "Allowed" },
    approved: { role: "success", label: "Approved" },
    completed: { role: "success", label: "Completed" },
    connected: { role: "success", label: "Connected" },
    verified: { role: "success", label: "Verified" },
    available: { role: "success", label: "Available" },
    passed: { role: "success", label: "Passed" },
    "authentication failed": { role: "danger", label: "Authentication failed" },
    "connection failed": { role: "danger", label: "Connection failed" },
    deny: { role: "danger", label: "Deny" },
    denied: { role: "danger", label: "Denied" },
    failed,
    unavailable: { role: "danger", label: "Unavailable" },
    configured: { role: "information", label: "Configured" },
    "connectivity verified": { role: "information", label: "Connectivity verified" },
    "not verified": { role: "neutral", label: "Not verified", icon: CircleHelp },
    running: { role: "information", label: "Running", icon: LoaderCircle },
    testing: { role: "information", label: "Testing", icon: LoaderCircle },
    "access denied": { role: "warning", label: "Access denied" },
    "configuration error": { role: "warning", label: "Configuration error", icon: ShieldAlert },
    "network policy denied": { role: "warning", label: "Network policy denied", icon: ShieldAlert },
    "not found": { role: "warning", label: "Not found" },
    "provider unavailable": { role: "danger", label: "Provider unavailable" },
    "approval required": { role: "warning", label: "Approval required", icon: ShieldAlert },
    blocked: { role: "warning", label: "Blocked", icon: ShieldAlert },
    "credentials unavailable": { role: "warning", label: "Credentials unavailable" },
    "recovery required": { role: "warning", label: "Recovery required" },
    expired: { role: "warning", label: "Expired", icon: ClockAlert },
    indeterminate: { role: "warning", label: "Indeterminate" },
    "invalid configuration": { role: "warning", label: "Invalid configuration", icon: ShieldAlert },
    "partially completed": { role: "warning", label: "Partially completed" },
    disabled,
    "not configured": { role: "neutral", label: "Not configured", icon: CircleDashed },
    "not initialized": { role: "neutral", label: "Not initialized", icon: CircleDashed },
    "not reached": { role: "neutral", label: "Not reached", icon: CircleMinus },
    "not applicable": { role: "neutral", label: "Not applicable", icon: CircleMinus },
    paused: { role: "neutral", label: "Paused", icon: PauseCircle },
    protected: { role: "neutral", label: "Protected", icon: Lock },
    skipped: { role: "neutral", label: "Skipped", icon: CircleMinus },
  },
  health: {
    healthy: { role: "success", label: "Healthy" },
    degraded: { role: "warning", label: "Degraded" },
    unhealthy: { role: "danger", label: "Unhealthy" },
    pending: { role: "information", label: "Pending" },
    unknown,
    "not monitored": { role: "neutral", label: "Not monitored", icon: CircleMinus },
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
    degraded: { role: "warning", label: "Degraded" },
    unknown: noResult,
  },
  diagnostic: {
    passed: { role: "success", label: "Passed" },
    failed,
    blocked: { role: "warning", label: "Blocked" },
    denied: { role: "warning", label: "Denied", icon: ShieldAlert },
    policydenied: {
      role: "warning",
      label: "Policy denied",
      icon: ShieldAlert,
    },
    invalidconfiguration: { role: "warning", label: "Invalid configuration" },
    connectionrefused: { role: "danger", label: "Connection refused" },
    connectiontimeout: {
      role: "danger",
      label: "Connection timed out",
      icon: ClockAlert,
    },
    protocoltimeout: {
      role: "danger",
      label: "Protocol timed out",
      icon: ClockAlert,
    },
    dnstimeout: { role: "danger", label: "DNS timed out", icon: ClockAlert },
    timeout: { role: "danger", label: "Timeout", icon: ClockAlert },
    networkunreachable: {
      role: "danger",
      label: "Network unreachable",
      icon: Network,
    },
    hostunreachable: {
      role: "danger",
      label: "Host unreachable",
      icon: Network,
    },
    dnsresolutionfailed: { role: "danger", label: "DNS resolution failed" },
    protocolmismatch: { role: "danger", label: "Protocol mismatch" },
    invalidprotocolresponse: {
      role: "danger",
      label: "Invalid protocol response",
    },
    authenticationrequired: {
      role: "warning",
      label: "Authentication required",
    },
    agentunavailable: { role: "warning", label: "Agent unavailable" },
    executioncapacity: {
      role: "warning",
      label: "Execution capacity unavailable",
    },
    notexecuted: { role: "neutral", label: "Not executed", icon: CircleMinus },
    notapplicable: {
      role: "neutral",
      label: "Not applicable",
      icon: CircleMinus,
    },
    cancelled: { role: "neutral", label: "Cancelled", icon: CircleMinus },
    stale: { role: "warning", label: "Stale", icon: History },
    running: { role: "information", label: "Running", icon: LoaderCircle },
    unknown,
  },
  evidence: {
    passed: {role:"success",label:"Passed"},
    reachable: {role:"success",label:"Reachable"},
    detected: {role:"success",label:"Detected"},
    healthy: {role:"success",label:"Healthy"},
    failed: {role:"danger",label:"Failed"},
    unreachable: {role:"danger",label:"Unreachable"},
    notdetected: {role:"danger",label:"Not detected"},
    unhealthy: {role:"danger",label:"Unhealthy"},
    degraded: {role:"warning",label:"Degraded"},
    blocked: {role:"warning",label:"Blocked"},
    notexecuted: {role:"neutral",label:"Not executed",icon:CircleMinus},
    notapplicable: {role:"neutral",label:"Not applicable",icon:CircleMinus},
    stale: {role:"warning",label:"Stale",icon:History},
    unknown,
  },
  connectivity: {
    online: { role: "success", label: "Online" },
    offline: { role: "neutral", label: "Offline", icon: WifiOff },
    "unexpectedly offline": { role: "danger", label: "Offline", icon: WifiOff },
    "never connected": { role: "neutral", label: "Never connected" },
    "not monitored": { role: "neutral", label: "Not monitored", icon: CircleMinus },
    unknown,
  },
  certificate: {
    disabled,
    valid: { role: "success", label: "Valid" },
    "expiring soon": { role: "warning", label: "Expiring soon", icon: ClockAlert },
    expired: { role: "danger", label: "Expired" },
    revoked: { role: "danger", label: "Revoked" },
    invalid: { role: "danger", label: "Invalid" },
    "pending enrollment": { role: "information", label: "Pending enrollment", icon: Clock },
    unknown,
  },
  readiness: {
    ready: { role: "success", label: "Ready" },
    "pending enrollment": { role: "information", label: "Pending enrollment", icon: Clock },
    restricted: { role: "warning", label: "Restricted", icon: ShieldAlert },
    disabled,
    unknown,
  },
  enrollment: {
    pending: { role: "information", label: "Pending enrollment", icon: Clock },
    consumed: { role: "information", label: "Enrolled" },
    expired: { role: "neutral", label: "Enrollment expired", icon: CircleMinus },
    revoked: { role: "neutral", label: "Revoked", icon: CircleMinus },
    unknown,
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
  if (normalizedStatus)
    return <HealthStatus status={normalizedStatus} variant={variant} />;
  return (
    <StatusIndicator
      domain="execution"
      status={success ? "success" : "failure"}
      variant={variant}
    />
  );
}
