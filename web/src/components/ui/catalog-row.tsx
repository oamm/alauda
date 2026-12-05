import { Check } from "lucide-react";
import { useId } from "react";
import type { Service } from "../../api";
import { discoveryRowText } from "../../lib/discovery-insights";
import { cn } from "../../lib/utils";
import { formatTimestamp } from "../../utils/format";
import { Tooltip } from "./tooltip";
import { HealthStatus, resolveStatus } from "./status-indicator";
import { ServiceCategoryIcon } from "../ServiceCategoryIcon";

export function CatalogRow({
  id,
  name,
  qualifier,
  category,
  instanceCount,
  status,
  discoveryInsights,
  discoveryNow = Date.now(),
  selected,
  bulkChecked,
  tabIndex,
  onSelect,
  onToggle,
  onFocus,
}: {
  id: string;
  name: string;
  qualifier?: string;
  category?: Service["category"];
  instanceCount?: number;
  status?: Service["healthStatus"];
  discoveryInsights?: Service["discoveryInsights"];
  discoveryNow?: number;
  selected: boolean;
  bulkChecked?: boolean;
  tabIndex: number;
  onSelect: () => void;
  onToggle: () => void;
  onFocus: () => void;
}) {
  const descriptionId = useId();
  const health = resolveStatus("health", status).label;
  const label = qualifier ? `${name} · ${qualifier}` : name;
  const countsLabel =
    instanceCount === undefined
      ? "Instance count unavailable"
      : `${instanceCount} ${instanceCount === 1 ? "instance" : "instances"}`;
  const selecting = bulkChecked !== undefined;
  const discoveryText = discoveryInsights && discoveryRowText(discoveryInsights, discoveryNow);
  const discoveryTimestamp = discoveryInsights?.lastDiscoveredAt
    ? formatTimestamp(discoveryInsights.lastDiscoveredAt)
    : undefined;
  const discoveryDescription = [discoveryText, discoveryTimestamp].filter(Boolean).join(", ");
  const tooltip = [label, countsLabel, health, discoveryDescription].filter(Boolean).join(" · ");

  return (
    <li className={cn("alauda-catalog-row", selected && "is-selected")} data-discovery={Boolean(discoveryText)}>
      <Tooltip label={tooltip}>
        <button
          type="button"
          className="alauda-catalog-link"
          data-service-id={id}
          role={selecting ? "checkbox" : undefined}
          aria-checked={bulkChecked}
          aria-current={selected ? true : undefined}
          aria-label={label}
          aria-describedby={descriptionId}
          tabIndex={tabIndex}
          onFocus={onFocus}
          onClick={selecting ? onToggle : onSelect}
          onKeyDown={(event) => {
            if (selecting && event.key === "Enter") {
              event.preventDefault();
              onSelect();
            }
          }}
        >
          <span className="alauda-catalog-symbol" aria-hidden="true">
            {selecting ? (
              <span className="alauda-catalog-check" data-checked={bulkChecked}>
                {bulkChecked ? <Check size={12} /> : null}
              </span>
            ) : (
              <ServiceCategoryIcon category={category} />
            )}
          </span>
          <span className="alauda-catalog-label">
            <span className="alauda-catalog-identity alauda-truncate">{name}</span>
            {discoveryText && (
              <span className="alauda-catalog-discovery alauda-truncate">
                {discoveryText}
              </span>
            )}
          </span>
          <Tooltip label={countsLabel}>
            <span className="alauda-catalog-count" aria-hidden="true">
              {instanceCount?.toLocaleString() ?? "—"}
            </span>
          </Tooltip>
          <HealthStatus status={status} variant="icon" className="alauda-catalog-health" />
          <span id={descriptionId} className="sr-only">
            {[category?.name, countsLabel, health, discoveryDescription].filter(Boolean).join(", ")}
          </span>
        </button>
      </Tooltip>
    </li>
  );
}
