
import type { LucideIcon } from "lucide-react";
import type { ReactNode, Ref } from "react";
import { Tooltip } from "./tooltip";

export function EntityDetailHeader({
  icon: Icon,
  iconElement,
  title,
  headingRef,
  status,
  description,
  metadata,
  actions,
}: {
  icon: LucideIcon;
  iconElement?: ReactNode;
  title: string;
  headingRef?: Ref<HTMLHeadingElement>;
  status?: ReactNode;
  description?: string;
  metadata?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header className="alauda-entity-header">
      {iconElement ?? <Icon className="alauda-entity-icon" aria-hidden="true" />}
      <div className="alauda-entity-heading">
        <div className="alauda-entity-title">
          <Tooltip label={title}>
            <h2 className="alauda-truncate" ref={headingRef} tabIndex={-1}>
              {title}
            </h2>
          </Tooltip>
          {status}
        </div>
        {description ? (
          <p className="alauda-entity-description">{description}</p>
        ) : null}
        {metadata ? <p className="alauda-entity-meta">{metadata}</p> : null}
      </div>
      {actions ? <div className="alauda-entity-actions">{actions}</div> : null}
    </header>
  );
}

export function EntitySummary({
  label,
  items,
}: {
  label: string;
  items: ReadonlyArray<{ label: string; value: number }>;
}) {
  return (
    <div role="group" aria-label={label}>
      <dl className="alauda-entity-summary">
        {items.map((item) => (
          <div key={item.label}>
            <dt>{item.label}</dt>
            <dd>{item.value}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
