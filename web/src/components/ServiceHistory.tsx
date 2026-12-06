import { useEffect, useState } from "react";
import {
  listEvents,
  listIncidents,
  type EventRecord,
  type Incident,
} from "../api";
import { filterEvents, filterIncidents } from "../lib/activity-filters";
import {
  OperationalWorkspace,
  type OperationalWorkspaceProps,
} from "./OperationalWorkspace";
import { Alert, Button, LoadingState } from "./ui";

export function ServiceHistory({
  section,
  serviceId,
  environmentId,
  refreshVersion,
  operationalProps,
  onVerifyIncident,
  canResolveIncidents,
}: {
  section: "incidents" | "events";
  serviceId: string;
  environmentId: string;
  refreshVersion: number;
  operationalProps: Omit<OperationalWorkspaceProps, "view">;
  onVerifyIncident: (id: string) => Promise<void>;
  canResolveIncidents: boolean;
}) {
  const [snapshot, setSnapshot] = useState<{
    events: EventRecord[];
    incidents: Incident[];
  }>();
  const [error, setError] = useState(false);
  const [retry, setRetry] = useState(0);
  const [selected, setSelected] = useState("");
  const [incidentSearch, setIncidentSearch] = useState("");
  const [incidentState, setIncidentState] = useState("all");
  const [eventSearch, setEventSearch] = useState("");
  const [eventType, setEventType] = useState("");
  const [eventResource, setEventResource] = useState("all");
  const refresh = () => setRetry((value) => value + 1);

  useEffect(() => {
    const controller = new AbortController();
    const scope = { serviceId, environmentId: environmentId || undefined };
    const inScope = (item: { serviceId?: string; environmentId?: string }) =>
      item.serviceId === serviceId &&
      (!environmentId || item.environmentId === environmentId);
    const request =
      section === "incidents"
        ? listIncidents(scope, controller.signal).then((items) => ({
            incidents: items.filter(inScope),
            events: [],
          }))
        : listEvents(scope, 100, controller.signal).then((items) => ({
            events: items.filter(inScope),
            incidents: [],
          }));
    request
      .then((data) => {
        if (!controller.signal.aborted) {
          setSnapshot(data);
          setError(false);
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setSnapshot(undefined);
          setError(true);
        }
      });
    return () => controller.abort();
  }, [section, serviceId, environmentId, refreshVersion, retry]);

  if (error)
    return (
      <Alert
        tone="danger"
        title={
          section === "incidents"
            ? "Unable to load incidents"
            : "Unable to load events"
        }
      >
        <Button size="sm" onClick={refresh}>
          Retry
        </Button>
      </Alert>
    );
  if (!snapshot)
    return (
      <LoadingState
        label={section === "incidents" ? "Loading incidents" : "Loading events"}
      />
    );
  const { incidents, events } = snapshot;

  return (
    <OperationalWorkspace
      {...operationalProps}
      view={section}
      serviceScoped
      canResolveIncidents={canResolveIncidents}
      incidents={incidents}
      selectedIncident={incidents.find((incident) => incident.id === selected)}
      onSelectedIncident={setSelected}
      onVerifyIncident={(id) => void onVerifyIncident(id).then(refresh)}
      onResolveIncidentManually={async (id, note) => {
        const success = await operationalProps.onResolveIncidentManually(
          id,
          note,
        );
        if (success) refresh();
        return success;
      }}
      incidentSearch={incidentSearch}
      incidentStateFilter={incidentState}
      onIncidentSearch={setIncidentSearch}
      onIncidentStateFilter={setIncidentState}
      filteredIncidents={filterIncidents(
        incidents,
        incidentState,
        incidentSearch,
      )}
      events={events}
      filteredEvents={filterEvents(
        events,
        eventType,
        eventResource,
        eventSearch,
      )}
      eventSearch={eventSearch}
      eventTypeFilter={eventType}
      eventResourceFilter={eventResource}
      eventTypes={[...new Set(events.map(({ type }) => type))].sort()}
      eventResourceTypes={[
        ...new Set(events.map(({ resourceType }) => resourceType)),
      ].sort()}
      onEventSearch={setEventSearch}
      onEventResourceFilter={setEventResource}
      onEventTypeFilter={setEventType}
    />
  );
}
