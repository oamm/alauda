import type { Service } from "../api";

export const servicePageSize = 50;

export const serviceSortOptions = [
  { value: "name-asc", label: "Name A–Z" },
  { value: "name-desc", label: "Name Z–A" },
  { value: "health", label: "Health: unhealthy first" },
  { value: "instances-desc", label: "Instances: highest first" },
  { value: "instances-asc", label: "Instances: lowest first" },
  { value: "discovered-desc", label: "Recently discovered" },
  { value: "discovered-asc", label: "Least recently discovered" },
  { value: "discovery-count-desc", label: "Most discovered" },
  { value: "discovery-count-asc", label: "Least discovered" },
] as const;

export type ServiceSort = (typeof serviceSortOptions)[number]["value"];

export function isDiscoverySort(sort: ServiceSort) {
  return sort.startsWith("discovered-") || sort.startsWith("discovery-count-");
}

const names = new Intl.Collator(undefined, { sensitivity: "base" });
const healthRank = {
  Unhealthy: 0,
  Degraded: 1,
  Healthy: 2,
  Unknown: 3,
  Disabled: 4,
};

function compareName(left: Service, right: Service) {
  return (
    names.compare(
      left.displayName || left.name,
      right.displayName || right.name,
    ) || left.id.localeCompare(right.id)
  );
}

export function sortServices(
  services: Service[],
  sort: ServiceSort,
  counts: ReadonlyMap<string, number>,
): Service[] {
  return [...services].sort((left, right) => {
    if (sort === "name-desc") {
      return (
        names.compare(
          right.displayName || right.name,
          left.displayName || left.name,
        ) || left.id.localeCompare(right.id)
      );
    }
    if (sort === "health") {
      return (
        healthRank[left.healthStatus || "Unknown"] -
          healthRank[right.healthStatus || "Unknown"] ||
        compareName(left, right)
      );
    }
    if (sort === "instances-asc" || sort === "instances-desc") {
      const a = counts.get(left.id);
      const b = counts.get(right.id);
      if (a === undefined)
        return b === undefined ? compareName(left, right) : 1;
      if (b === undefined) return -1;
      const difference = sort === "instances-asc" ? a - b : b - a;
      return difference || compareName(left, right);
    }
    return compareName(left, right);
  });
}
