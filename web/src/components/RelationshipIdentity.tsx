import type { ConsumerRelationship } from "../api";
import { ServiceCategoryIcon } from "./ServiceCategoryIcon";

export type RelationshipDirection = "consumers" | "dependencies";

export function RelationshipIdentity({
  item,
  direction,
  onNavigate,
  serviceHref,
}: {
  item: ConsumerRelationship;
  direction: RelationshipDirection;
  onNavigate: (id: string) => void;
  serviceHref?: (id: string) => string;
}) {
  const incoming = direction === "consumers";
  const id = incoming ? item.registeredServiceId : item.serviceId;
  const canonical = incoming ? item.consumerName : item.serviceName;
  const name = item.displayName || canonical;
  const fullName = [canonical || name, item.consumerNamespace]
    .filter(Boolean)
    .join(" · ");
  return (
    <span className="cockpit-identity">
      <ServiceCategoryIcon category={item.category} />
      {id ? (
        <a
          href={
            serviceHref?.(id) ?? `/services/${encodeURIComponent(id)}/overview`
          }
          title={fullName}
          onClick={(event) => {
            if (
              event.ctrlKey ||
              event.metaKey ||
              event.altKey ||
              event.shiftKey
            )
              return;
            event.preventDefault();
            onNavigate(id);
          }}
        >
          {name}
        </a>
      ) : (
        <span title={fullName} tabIndex={0}>
          {name}
        </span>
      )}
    </span>
  );
}
