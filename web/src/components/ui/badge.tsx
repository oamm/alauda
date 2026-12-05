import { X } from "lucide-react";
import { semanticIcons, type StatusDefinition } from "./status-indicator";
import { cn } from "../../lib/utils";

export function Badge({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return <span className={cn("alauda-badge", className)}>{children}</span>;
}

export function FilterChip({
  label,
  value,
  onRemove,
  status,
  removeLabel,
}: {
  label: string;
  value: string;
  onRemove: () => void;
  status?: StatusDefinition;
  removeLabel?: string;
}) {
  const Icon = status ? status.icon ?? semanticIcons[status.role] : undefined;
  return (
    <span className="alauda-filter-chip" data-semantic-role={status?.role}>
      {Icon && <Icon size={12} strokeWidth={1.75} aria-hidden="true" />}
      <span className="truncate">
        {label}: {value}
      </span>
      <button
        type="button"
        aria-label={removeLabel ?? `Remove ${label} filter`}
        onClick={onRemove}
      >
        <X size={13} aria-hidden="true" />
      </button>
    </span>
  );
}
