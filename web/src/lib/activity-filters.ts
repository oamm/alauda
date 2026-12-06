import type { EventRecord, Incident } from "../api";

function formatIncidentState(value: string) {
  return value.replace("INCIDENT_STATE_", "").toLowerCase();
}

export function filterIncidents(
  incidents: Incident[],
  incidentStateFilter: string,
  incidentSearch: string,
) {
  const query = incidentSearch.trim().toLowerCase();
  return incidents.filter((incident) => {
    if (
      incidentStateFilter !== "all" &&
      formatIncidentState(incident.state) !== incidentStateFilter
    ) {
      return false;
    }
    if (!query) {
      return true;
    }
    return [
      incident.id,
      incident.reason,
      incident.impactSummary,
      incident.instanceId,
      incident.deploymentId,
      incident.serviceId,
      incident.environmentId,
    ]
      .join(" ")
      .toLowerCase()
      .includes(query);
  });
}

export function filterEvents(
  events: EventRecord[],
  eventTypeFilter: string,
  eventResourceFilter: string,
  eventSearch: string,
) {
  const query = eventSearch.trim().toLowerCase();
  return events.filter((event) => {
    if (eventTypeFilter && event.type !== eventTypeFilter) {
      return false;
    }
    if (
      eventResourceFilter !== "all" &&
      event.resourceType !== eventResourceFilter
    ) {
      return false;
    }
    if (!query) {
      return true;
    }
    return [
      event.type,
      event.message,
      event.actor,
      event.resourceType,
      event.resourceId,
    ]
      .join(" ")
      .toLowerCase()
      .includes(query);
  });
}
