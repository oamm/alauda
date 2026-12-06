import { cn } from "../../lib/utils";
import { semanticIcons } from "./status-indicator";

export function Alert({
  tone = "info",
  title,
  children,
  className,
}: {
  tone?: "info" | "success" | "warning" | "danger";
  title: string;
  children?: React.ReactNode;
  className?: string;
}) {
  const role = tone === "info" ? "information" : tone;
  const Icon = semanticIcons[role];
  return (
    <div
      role={tone === "danger" ? "alert" : "status"}
      data-semantic-role={role}
      className={cn(
        "alauda-alert flex gap-2 rounded-[var(--radius-control)] border p-3 text-sm",
        className,
      )}
    >
      <Icon size={14} strokeWidth={1.75} aria-hidden="true" className="mt-0.5 shrink-0" />
      <div>
        <strong className="font-medium">{title}</strong>
        {children ? (
          <div className="mt-1 text-xs">{children}</div>
        ) : null}
      </div>
    </div>
  );
}
