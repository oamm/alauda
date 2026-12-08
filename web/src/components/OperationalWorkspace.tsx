import { MetricCard } from "./Cards";
import { FormEvent, useState } from "react";
import {
  Activity,
  Bell,
  Boxes,
  Server,
  TriangleAlert,
  Plus,
  ChevronRight,
} from "lucide-react";
import { EnvironmentsWorkspace } from "./EnvironmentsWorkspace";
import {
  AlertPolicy,
  AvailabilitySummary,
  Environment,
  EventRecord,
  Incident,
  HealthCheck,
  HealthStateView,
  NotificationChannel,
  ServiceDeployment,
  ServiceInstance,
  Service,
} from "../api";
import { ServiceCategoryIcon,ServiceIdentity } from "./ServiceCategoryIcon";
import {
  formatActivityTimestamp,
  formatAvailability,
  formatDuration,
  formatEventType,
  formatTimestamp,
} from "../utils/format";
import { ActionMenu } from "./ui/action-menu";
import { Badge } from "./ui/badge";
import { HealthStatus, StatusIndicator } from "./ui/status-indicator";
import { Button } from "./ui/button";
import { ContextualAction } from "./ui/contextual-actions";
import {
  Card,
  EmptyState,
  FilterBar,
  SectionHeader,
  ActivityList,
} from "./ui/layout";
import {
  DialogFeedback,
  Dialog,
  DialogCancel,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "./ui/dialog";
import { FormField, Input, SearchInput, Textarea } from "./ui/form";
import { Checkbox, Select } from "./ui/controls";
import { DefinitionList } from "./ui/navigation";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "./ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";

type PolicyFormValues = {
  environmentId: string;
  deploymentId: string;
  notifyOn: string;
  cooldownMinutes: number;
  sendRecoveryNotification: boolean;
  channelIds: string;
};
type ChannelFormValues = {
  type: string;
  name: string;
  description: string;
  url: string;
  smtpHost: string;
  smtpPort: string;
  from: string;
  to: string;
};

export type OperationalWorkspaceProps = {
 canDeleteEnvironment?:boolean;
 onEnvironmentDeleted?:(id:string)=>Promise<void>;
  view: "dashboard" | "environments" | "incidents" | "alerts" | "events";
  loading: boolean;
  environments: Environment[];
  services: Service[];
  deployments: ServiceDeployment[];
  instances: ServiceInstance[];
  incidents: Incident[];
  filteredIncidents: Incident[];
  selectedIncident?: Incident;
  events: EventRecord[];
  filteredEvents: EventRecord[];
  availability: {
    availability24h?: AvailabilitySummary;
    availability7d?: AvailabilitySummary;
    availability30d?: AvailabilitySummary;
  };
  healthChecksCount: number;
  healthChecks: HealthCheck[];
  healthStates?: HealthStateView[];
  instanceCounts?: ReadonlyMap<string,number>;
  alertPolicies: AlertPolicy[];
  notificationChannels: NotificationChannel[];
  selectedEnvironmentId: string;
  incidentStateFilter: string;
  incidentSearch: string;
  eventTypeFilter: string;
  eventResourceFilter: string;
  eventSearch: string;
  eventTypes: string[];
  eventResourceTypes: string[];
  alertsSection: "policies" | "channels";
  policyForm: PolicyFormValues;
  channelForm: ChannelFormValues;
  editingPolicyId: string;
  editingChannelId: string;
  savingPolicy: boolean;
  savingChannel: boolean;
  testingChannelId: string;
  resolvingIncidentId: string;
  canResolveIncidents?: boolean;
  serviceScoped?: boolean;
  incidentActionMessage?: string;
  error?: string;
  onIncidentStateFilter: (value: string) => void;
  onIncidentSearch: (value: string) => void;
  onEventTypeFilter: (value: string) => void;
  onEventResourceFilter: (value: string) => void;
  onEventSearch: (value: string) => void;
  onAlertsSection: (value: "policies" | "channels") => void;
  onEnvironmentSaved: (
    environment: Environment,
    created: boolean,
  ) => Promise<void>;
  onViewEnvironmentServices: (environmentId: string) => void;
  onPolicyForm: (value: PolicyFormValues) => void;
  onChannelForm: (value: ChannelFormValues) => void;
  onCreatePolicy: (event: FormEvent<HTMLFormElement>) => Promise<boolean>;
  onCreateChannel: (event: FormEvent<HTMLFormElement>) => Promise<boolean>;
  onCancelPolicy: () => void;
  onCancelChannel: () => void;
  onEditPolicy: (policy: AlertPolicy) => void;
  onEditChannel: (channel: NotificationChannel) => void;
  onTestChannel: (id: string) => void;
  onVerifyIncident: (id: string) => void;
  onResolveIncidentManually: (id: string, note: string) => Promise<boolean>;
  onSelectedIncident: (id: string) => void;
  onViewChange: (
    view: "environments" | "services" | "incidents" | "alerts" | "events",
  ) => void;
  onSelectService: (id: string) => void;
};

const fieldClass = "grid gap-1.5 text-sm font-medium text-[var(--text)]";
const muted = "text-xs text-[var(--text-muted)]";

export function OperationalWorkspace(props: OperationalWorkspaceProps) {
  if (props.view === "dashboard") return <Dashboard {...props} />;
  if (props.view === "environments")
    return (
      <EnvironmentsWorkspace
        environments={props.environments}
        loading={props.loading}
        selectedEnvironmentId={props.selectedEnvironmentId}
        onSaved={props.onEnvironmentSaved}
        canDelete={props.canDeleteEnvironment}
        onDeleted={props.onEnvironmentDeleted}
        onViewServices={props.onViewEnvironmentServices}
      />
    );
  if (props.view === "incidents") return <Incidents {...props} />;
  if (props.view === "alerts") return <Alerts {...props} />;
  return <Events {...props} />;
}

function Dashboard({
  services,
  instances,
  incidents,
  events,
  availability,
  alertPolicies,
  onViewChange,
  onSelectedIncident,
  deployments,
  healthStates,
  instanceCounts,
}: OperationalWorkspaceProps) {
  const open = incidents.filter(
    (incident) => incident.state === "INCIDENT_STATE_OPEN",
  );
  const states = { healthy: 0, degraded: 0, unhealthy: 0, unknown: 0 };
  for (const service of services) {
    const status = service.healthStatus?.toLowerCase();
    if (status === "healthy" || status === "degraded" || status === "unhealthy")
      states[status]++;
    else states.unknown++;
  }

  return (
    <div className="grid min-w-0 gap-4">
      <div className="alauda-metrics" role="group" aria-label="Global metrics">
        <MetricCard label="Services" value={services.length} icon={Boxes} />
        <MetricCard label="Instances" value={instances.length} icon={Server} />
        <MetricCard
          label="Open incidents"
          value={open.length}
          icon={TriangleAlert}
        />
        <MetricCard
          label="Alert policies"
          value={alertPolicies.length}
          icon={Bell}
        />
      </div>
      <Card aria-label="Health summary">
        <SectionHeader
          title="Health summary"
          description={
            services.length > states.unknown || incidents.length
              ? `24-hour availability · ${formatAvailability(availability.availability24h?.observedAvailabilityPercent)}`
              : "Service states in the selected environment scope."
          }
        />
        <div className="alauda-health-summary">
          {Object.entries(states).map(([state, count]) => (
            <div key={state}>
              <HealthStatus variant="badge" status={state} />
              <strong>{count}</strong>
            </div>
          ))}
        </div>
      </Card>
      <CategoryHealthSummary services={services} deployments={deployments} instances={instances} healthStates={healthStates}
        instanceCounts={instanceCounts} />
      <Card>
        <SectionHeader
          title="Active incidents"
          action={
            <Button variant="link" onClick={() => onViewChange("incidents")}>
              View incidents
            </Button>
          }
        />
        {!open.length ? (
          <EmptyState
            title="No active incidents"
            description="No open incidents have been recorded in this scope."
          />
        ) : (
          <Table aria-label="Active incidents">
            <TableHeader>
              <TableRow>
                <TableHead>State</TableHead>
                <TableHead>Reason</TableHead>
                <TableHead>Service</TableHead>
                <TableHead>Opened</TableHead>
                <TableHead>Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {open.slice(0, 6).map((incident) => {
                const service = services.find(
                  (item) => item.id === incident.serviceId,
                );
                return (
                  <TableRow key={incident.id}>
                    <TableCell>
                      <StatusIndicator domain="incident" status="open" />
                    </TableCell>
                    <TableCell>{incident.reason || "Open incident"}</TableCell>
                    <TableCell>
                      <ServiceIdentity service={service} fallback={incident.serviceId || incident.instanceId} />
                    </TableCell>
                    <TableCell className="alauda-timestamp">
                      {formatTimestamp(incident.openedAt)}
                    </TableCell>
                    <TableCell>
                      <Button
                        variant="link"
                        onClick={() => {
                          onSelectedIncident(incident.id);
                          onViewChange("incidents");
                        }}
                      >
                        Details
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Card>
      <Card>
        <SectionHeader
          title="Recent events"
          action={
            <Button variant="link" onClick={() => onViewChange("events")}>
              View events
            </Button>
          }
        />
        {!events.length ? (
          <EmptyState
            title="No recent activity"
            description="No registry events have been recorded for this scope."
          />
        ) : (
          <ActivityList
            items={events.slice(0, 8).map((event) => ({
              id: event.id,
              time: formatActivityTimestamp(event.timestamp),
              event: formatEventType(event.type),
              context: event.message,
            }))}
          />
        )}
      </Card>
    </div>
  );
}

function Incidents({
  filteredIncidents,
  selectedIncident,
  incidentStateFilter,
  incidentSearch,
  onIncidentStateFilter,
  onIncidentSearch,
  onSelectedIncident,
  onVerifyIncident,
  onResolveIncidentManually,
  resolvingIncidentId,
  canResolveIncidents = true,
  serviceScoped,
  incidentActionMessage,
  error,
  services,
  environments,
  instances,
  healthChecks,
  onSelectService,
}: OperationalWorkspaceProps) {
  const [manualIncident, setManualIncident] = useState<Incident>();
  const [manualNote, setManualNote] = useState("");

  return (
    <div className="grid min-w-0 gap-4">
      {incidentActionMessage ? (
        <div className="text-sm text-[var(--text-muted)]" role="status">
          {incidentActionMessage}
        </div>
      ) : null}
      <Card>
        <FilterBar>
          <label className={fieldClass}>
            State
            <Select
              value={incidentStateFilter}
              onChange={(event) => onIncidentStateFilter(event.target.value)}
            >
              <option value="all">All incidents</option>
              <option value="open">Open</option>
              <option value="resolved">Resolved</option>
            </Select>
          </label>
          <label className={`${fieldClass} min-w-60`}>
            Search
            <SearchInput
              value={incidentSearch}
              onChange={(event) => onIncidentSearch(event.target.value)}
              placeholder="Search incidents"
            />
          </label>
          <span className={`ml-auto ${muted}`}>
            {filteredIncidents.length} shown
          </span>
        </FilterBar>
        {filteredIncidents.length === 0 ? (
          <EmptyState
            title="No incidents match"
            description="No incidents match the current state and search filters."
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Status</TableHead>
                <TableHead>Severity</TableHead>
                <TableHead>Reason</TableHead>
                {!serviceScoped && <TableHead>Service</TableHead>}
                <TableHead>Environment</TableHead>
                <TableHead>Started</TableHead>
                <TableHead>Duration</TableHead>
                <TableHead>Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredIncidents.map((incident) => {
                const canVerify = Boolean(
                  incident.metadata?.health_check_id &&
                  healthChecks.some(
                    (check) =>
                      check.id === incident.metadata?.health_check_id &&
                      check.enabled,
                  ),
                );
                return (
                  <TableRow key={incident.id}>
                    <TableCell>
                      <StatusIndicator domain="incident"
                        status={incident.state}
                      />
                    </TableCell>
                    <TableCell>
                      {incident.metadata?.severity ? (
                        <StatusIndicator domain="severity" status={incident.metadata.severity} />
                      ) : (
                        <span className={muted}>—</span>
                      )}
                    </TableCell>
                    <TableCell>
                      <strong className="font-medium">
                        {incident.reason || "No reason recorded"}
                      </strong>
                      <div className={muted}>
                        {incident.impactSummary || "Impact not recorded"}
                      </div>
                    </TableCell>
                    {!serviceScoped && <TableCell>
                      <Button
                        variant="link"
                        size="sm"
                        onClick={() => {
                          onSelectService(incident.serviceId);
                        }}
                      >
                        <ServiceIdentity service={services.find(({id})=>id===incident.serviceId)}
                          fallback={incident.serviceId || incident.instanceId} />
                      </Button>
                    </TableCell>}
                    <TableCell className={muted}>
                      {environments.find(
                        (environment) =>
                          environment.id === incident.environmentId,
                      )?.name || incident.environmentId}
                    </TableCell>
                    <TableCell className={muted}>
                      {formatTimestamp(incident.openedAt)}
                    </TableCell>
                    <TableCell className={muted}>
                      {incident.resolvedAt
                        ? formatDuration(incident.durationSeconds)
                        : "Open"}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap gap-2">
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => onSelectedIncident(incident.id)}
                        >
                          Details
                        </Button>
                        {canResolveIncidents && incident.state === "INCIDENT_STATE_OPEN" ? (
                          <>
                            {canVerify ? (
                              <Button
                                size="sm"
                                variant="secondary"
                                disabled={resolvingIncidentId === incident.id}
                                onClick={() => onVerifyIncident(incident.id)}
                              >
                                {resolvingIncidentId === incident.id
                                  ? "Checking..."
                                  : "Verify recovery"}
                              </Button>
                            ) : null}
                            <Button
                              size="sm"
                              variant="ghost"
                              disabled={resolvingIncidentId === incident.id}
                              onClick={() => {
                                setManualIncident(incident);
                                setManualNote("");
                              }}
                            >
                              Resolve manually
                            </Button>
                          </>
                        ) : null}
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Card>
      <Dialog
        open={Boolean(selectedIncident)}
        onOpenChange={(open) => {
          if (!open) onSelectedIncident("");
        }}
      >
        <DialogContent size="md" density="compact">
          <DialogHeader>
            <DialogTitle>Incident Detail</DialogTitle>
            <DialogDescription>
              Review impact, recovery, and associated resources.
            </DialogDescription>
          </DialogHeader>
          {selectedIncident ? (
            <DialogBody>
              <DefinitionList>
                <dt className={muted}>Status</dt>
                <dd>
                  <StatusIndicator domain="incident" variant="badge"
                    status={selectedIncident.state}
                  />
                </dd>
                <dt className={muted}>Reason</dt>
                <dd>{selectedIncident.reason || "None"}</dd>
                <dt className={muted}>Impact</dt>
                <dd>{selectedIncident.impactSummary || "None"}</dd>
                <dt className={muted}>Service</dt>
                <dd>
                  <Button
                    variant="link"
                    size="sm"
                    className="alauda-detail-text-link"
                    onClick={() => {
                      onSelectService(selectedIncident.serviceId);
                      onSelectedIncident("");
                    }}
                  >
                    {services.find(
                      (service) => service.id === selectedIncident.serviceId,
                    )?.displayName ||
                      services.find(
                        (service) => service.id === selectedIncident.serviceId,
                      )?.name ||
                      selectedIncident.serviceId}
                  </Button>
                </dd>
                <dt className={muted}>Environment</dt>
                <dd>
                  {environments.find(
                    (environment) =>
                      environment.id === selectedIncident.environmentId,
                  )?.name || selectedIncident.environmentId}
                </dd>
                <dt className={muted}>Instance</dt>
                <dd>
                  {instances.find(
                    (instance) => instance.id === selectedIncident.instanceId,
                  )?.name || selectedIncident.instanceId}
                </dd>
                <dt className={muted}>Health Check</dt>
                <dd>
                  {healthChecks.find(
                    (check) =>
                      check.id === selectedIncident.metadata?.health_check_id,
                  )?.name ||
                    (selectedIncident.metadata?.health_check_id
                      ? "Health Check"
                      : "Not verifiable")}
                </dd>
                <dt className={muted}>Opened</dt>
                <dd>{formatTimestamp(selectedIncident.openedAt)}</dd>
                <dt className={muted}>Resolved</dt>
                <dd>{formatTimestamp(selectedIncident.resolvedAt)}</dd>
                {selectedIncident.resolutionMethod ? (
                  <>
                    <dt className={muted}>Resolution method</dt>
                    <dd>{selectedIncident.resolutionMethod}</dd>
                    <dt className={muted}>Resolution note</dt>
                    <dd>{selectedIncident.resolutionNote || "None"}</dd>
                    <dt className={muted}>Resolved by</dt>
                    <dd>{selectedIncident.resolvedBy || "None"}</dd>
                    <dt className={muted}>Evidence</dt>
                    <dd>
                      {selectedIncident.resolutionEvidenceHealthResultId
                        ? `${healthChecks.find((check) => check.id === selectedIncident.metadata?.health_check_id)?.name || "Health Check"} succeeded`
                        : "None"}
                    </dd>
                  </>
                ) : null}
              </DefinitionList>
            </DialogBody>
          ) : null}
          {canResolveIncidents && selectedIncident?.state === "INCIDENT_STATE_OPEN" ? (
            <DialogFooter>
              {selectedIncident.metadata?.health_check_id &&
              healthChecks.some(
                (check) =>
                  check.id === selectedIncident.metadata?.health_check_id &&
                  check.enabled,
              ) ? (
                <Button
                  size="sm"
                  variant="secondary"
                  disabled={resolvingIncidentId === selectedIncident.id}
                  onClick={() => onVerifyIncident(selectedIncident.id)}
                >
                  {resolvingIncidentId === selectedIncident.id
                    ? "Checking..."
                    : "Verify recovery"}
                </Button>
              ) : null}
              <Button
                size="sm"
                variant="ghost"
                disabled={resolvingIncidentId === selectedIncident.id}
                onClick={() => {
                  setManualIncident(selectedIncident);
                  setManualNote("");
                }}
              >
                Resolve manually
              </Button>
            </DialogFooter>
          ) : null}
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(manualIncident)}
        onOpenChange={(open) => {
          if (!open && resolvingIncidentId !== manualIncident?.id)
            setManualIncident(undefined);
        }}
      >
        <DialogContent size="sm" dismissDirty={Boolean(manualNote)} dismissLocked={resolvingIncidentId === manualIncident?.id}>
          <DialogHeader>
            <DialogTitle>Resolve incident manually</DialogTitle>
            <DialogDescription>
              {manualIncident?.reason ||
                "Record a resolution for the selected incident."}
            </DialogDescription>
          </DialogHeader>
          <DialogBody className="grid gap-4">
            {error ? (
              <DialogFeedback title="Incident operation failed" message={error} />
            ) : null}
            <p className="m-0 text-sm text-[var(--text-muted)]">
              The original condition has not been verified as recovered.
            </p>
            <FormField label="Reason / note">
              <Textarea
                value={manualNote}
                onChange={(event) => setManualNote(event.target.value)}
                placeholder="Describe why this incident is being closed manually"
                rows={4}
              />
            </FormField>
          </DialogBody>
          <DialogFooter>
            <DialogCancel
              variant="ghost"
              onClick={() => setManualIncident(undefined)}
            >
              Cancel
            </DialogCancel>
            <Button
              variant="danger"
              disabled={
                !manualNote.trim() || resolvingIncidentId === manualIncident?.id
              }
              onClick={async () => {
                if (!manualIncident) return;
                if (
                  await onResolveIncidentManually(
                    manualIncident.id,
                    manualNote.trim(),
                  )
                )
                  setManualIncident(undefined);
              }}
            >
              {manualIncident && resolvingIncidentId === manualIncident.id
                ? "Resolving..."
                : "Resolve manually"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function Alerts({
  services,
  deployments,
  alertPolicies,
  notificationChannels,
  alertsSection,
  onAlertsSection,
  policyForm,
  channelForm,
  onPolicyForm,
  onChannelForm,
  editingPolicyId,
  editingChannelId,
  savingPolicy,
  savingChannel,
  testingChannelId,
  onCreatePolicy,
  onCreateChannel,
  onCancelPolicy,
  onCancelChannel,
  onEditPolicy,
  onEditChannel,
  onTestChannel,
  environments,
  selectedEnvironmentId,
  error,
}: OperationalWorkspaceProps) {
  const [createForm, setCreateForm] = useState<"policy" | "channel">();
  const editor = editingPolicyId
    ? "policy"
    : editingChannelId
      ? "channel"
      : createForm;
  function closeEditor() {
    setCreateForm(undefined);
    if (editor === "policy") onCancelPolicy();
    if (editor === "channel") onCancelChannel();
  }
  return (
    <div className="grid min-w-0 gap-4">
      <ContextualAction
        label={alertsSection === "policies" ? "Create policy" : "Create channel"}
        icon={Plus}
        onClick={() => {
          if (alertsSection === "policies") onCancelPolicy();
          else onCancelChannel();
          setCreateForm(alertsSection === "policies" ? "policy" : "channel");
        }}
      />
      <Tabs
        value={alertsSection}
        onValueChange={(value) =>
          onAlertsSection(value as "policies" | "channels")
        }
      >
        <TabsList aria-label="Alert sections">
          <TabsTrigger value="policies">
            Policies ({alertPolicies.length})
          </TabsTrigger>
          <TabsTrigger value="channels">
            Channels ({notificationChannels.length})
          </TabsTrigger>
        </TabsList>
        <TabsContent value="policies" className="mt-4">
          <Card>
            <SectionHeader
              title="Alert policies"
              description="Route health transitions to notification channels."
            />
            {alertPolicies.length === 0 ? (
              <EmptyState
                title="No alert policies"
                description="Create a policy to route health transitions or incident changes to a notification channel."
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Scope</TableHead>
                    <TableHead>Triggers</TableHead>
                    <TableHead numeric>Cooldown</TableHead>
                    <TableHead numeric>Channels</TableHead>
                    <TableHead>Status</TableHead>
                    <TableHead>Actions</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {alertPolicies.map((policy) => (
                    <TableRow key={policy.id}>
                      <TableCell>
                        <ServiceIdentity service={services.find(({id})=>id===deployments.find((d)=>d.id===policy.deploymentId)?.serviceId)}
                          fallback={policy.deploymentId || policy.environmentId || "Global"} />
                      </TableCell>
                      <TableCell className={muted}>
                        {policy.notifyOn?.join(", ") || "No triggers"}
                      </TableCell>
                      <TableCell numeric>{policy.cooldownMinutes}m</TableCell>
                      <TableCell numeric>
                        {policy.channelIds?.length ?? 0}
                      </TableCell>
                      <TableCell>
                        <StatusIndicator domain="configuration"
                          status={policy.enabled ? "enabled" : "disabled"}
                        />
                      </TableCell>
                      <TableCell>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => onEditPolicy(policy)}
                        >
                          Edit
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </Card>
        </TabsContent>
        <TabsContent value="channels" className="mt-4">
          <Card>
            <SectionHeader
              title="Notification channels"
              description="Destinations available to alert policies."
            />
            {notificationChannels.length === 0 ? (
              <EmptyState
                title="No notification channels"
                description="Add a webhook or email destination before assigning policies."
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Name</TableHead>
                    <TableHead>Type</TableHead>
                    <TableHead>Status</TableHead>
                    <TableHead>Actions</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {notificationChannels.map((channel) => (
                    <TableRow key={channel.id}>
                      <TableCell>
                        <strong className="font-medium">{channel.name}</strong>
                        <div className={muted}>
                          {channel.description || "No description"}
                        </div>
                      </TableCell>
                      <TableCell>{channel.type}</TableCell>
                      <TableCell>
                        <StatusIndicator domain="configuration"
                          status={channel.enabled ? "enabled" : "disabled"}
                        />
                      </TableCell>
                      <TableCell>
                        <ActionMenu
                          label={`Actions for ${channel.name}`}
                          items={[
                            {
                              label: "Edit",
                              onSelect: () => onEditChannel(channel),
                            },
                            {
                              label:
                                testingChannelId === channel.id
                                  ? "Testing"
                                  : channel.enabled
                                    ? "Test"
                                    : "Test (channel disabled)",
                              disabled:
                                !channel.enabled ||
                                testingChannelId === channel.id,
                              onSelect: () => onTestChannel(channel.id),
                            },
                          ]}
                        />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </Card>
        </TabsContent>
      </Tabs>
      {editor ? (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !savingPolicy && !savingChannel) closeEditor();
          }}
        >
          <DialogContent size="md">
            <DialogHeader>
              <DialogTitle>
                {editor === "policy"
                  ? editingPolicyId
                    ? "Edit alert policy"
                    : "Create alert policy"
                  : editingChannelId
                    ? "Edit notification channel"
                    : "Create notification channel"}
              </DialogTitle>
              <DialogDescription>
                {editor === "policy"
                  ? "Set the scope, triggers, and delivery channels."
                  : "Configure a destination for health notifications."}
              </DialogDescription>
            </DialogHeader>
            {editor === "policy" ? (
              <PolicyForm
                {...{
                  policyForm,
                  onPolicyForm,
                  editingPolicyId,
                  savingPolicy,
                  onCreatePolicy: async (event) => {
                    const saved = await onCreatePolicy(event);
                    if (saved) setCreateForm(undefined);
                    return saved;
                  },
                  onCancelPolicy: closeEditor,
                  error,
                  environments,
                  selectedEnvironmentId,
                }}
              />
            ) : (
              <ChannelForm
                {...{
                  channelForm,
                  onChannelForm,
                  editingChannelId,
                  savingChannel,
                  onCreateChannel: async (event) => {
                    const saved = await onCreateChannel(event);
                    if (saved) setCreateForm(undefined);
                    return saved;
                  },
                  onCancelChannel: closeEditor,
                  error,
                }}
              />
            )}
          </DialogContent>
        </Dialog>
      ) : null}
    </div>
  );
}

function PolicyForm({
  policyForm,
  onPolicyForm,
  editingPolicyId,
  savingPolicy,
  onCreatePolicy,
  onCancelPolicy,
  error,
  environments,
  selectedEnvironmentId,
}: { error?: string } & Pick<
  OperationalWorkspaceProps,
  | "policyForm"
  | "onPolicyForm"
  | "editingPolicyId"
  | "savingPolicy"
  | "onCreatePolicy"
  | "onCancelPolicy"
  | "environments"
  | "selectedEnvironmentId"
>) {
  return (
    <form
      className="alauda-settings-form sm:grid-cols-2"
      onSubmit={(event) => void onCreatePolicy(event)}
    >
      <DialogBody className="grid gap-4 sm:grid-cols-2">
        {error ? (
          <DialogFeedback title="Unable to save policy" message={error} />
        ) : null}

        <FormField label="Environment">
          <Select
            value={policyForm.environmentId || selectedEnvironmentId}
            onChange={(event) =>
              onPolicyForm({ ...policyForm, environmentId: event.target.value })
            }
          >
            <option value="">Select environment</option>
            {environments.map((environment) => (
              <option key={environment.id} value={environment.id}>
                {environment.name}
              </option>
            ))}
          </Select>
        </FormField>
        <FormField label="Environment scope reference">
          <Input
            value={policyForm.deploymentId}
            onChange={(event) =>
              onPolicyForm({ ...policyForm, deploymentId: event.target.value })
            }
          />
        </FormField>
        <FormField label="Notify on" hint="Comma-separated transitions">
          <Input
            required
            value={policyForm.notifyOn}
            onChange={(event) =>
              onPolicyForm({ ...policyForm, notifyOn: event.target.value })
            }
          />
        </FormField>
        <FormField label="Channel IDs" hint="Comma-separated channel IDs">
          <Input
            required
            value={policyForm.channelIds}
            onChange={(event) =>
              onPolicyForm({ ...policyForm, channelIds: event.target.value })
            }
          />
        </FormField>
        <FormField label="Cooldown minutes">
          <Input
            min="0"
            type="number"
            value={policyForm.cooldownMinutes}
            onChange={(event) =>
              onPolicyForm({
                ...policyForm,
                cooldownMinutes: Number(event.target.value),
              })
            }
          />
        </FormField>
        <label className="flex items-center gap-2 text-sm">
          <Checkbox
            checked={policyForm.sendRecoveryNotification}
            onCheckedChange={(checked) =>
              onPolicyForm({
                ...policyForm,
                sendRecoveryNotification: checked === true,
              })
            }
          />
          Send recovery notification
        </label>
      </DialogBody>
      <DialogFooter>
        <DialogCancel onClick={onCancelPolicy} disabled={savingPolicy}>
          Cancel
        </DialogCancel>
        <Button type="submit" variant="primary" loading={savingPolicy}>
          {savingPolicy
            ? "Saving"
            : editingPolicyId
              ? "Save policy"
              : "Create policy"}
        </Button>
      </DialogFooter>
    </form>
  );
}

function ChannelForm({
  channelForm,
  onChannelForm,
  editingChannelId,
  savingChannel,
  onCreateChannel,
  onCancelChannel,
  error,
}: { error?: string } & Pick<
  OperationalWorkspaceProps,
  | "channelForm"
  | "onChannelForm"
  | "editingChannelId"
  | "savingChannel"
  | "onCreateChannel"
  | "onCancelChannel"
>) {
  return (
    <form
      className="alauda-settings-form sm:grid-cols-2"
      onSubmit={(event) => void onCreateChannel(event)}
    >
      <DialogBody className="grid gap-4 sm:grid-cols-2">
        {error ? (
          <DialogFeedback title="Unable to save channel" message={error} />
        ) : null}

        <FormField label="Type">
          <Select
            value={channelForm.type}
            onChange={(event) =>
              onChannelForm({ ...channelForm, type: event.target.value })
            }
          >
            <option value="webhook">Webhook</option>
            <option value="email">Email</option>
          </Select>
        </FormField>
        <FormField label="Name">
          <Input
            required
            value={channelForm.name}
            onChange={(event) =>
              onChannelForm({ ...channelForm, name: event.target.value })
            }
          />
        </FormField>
        <FormField label="Description">
          <Textarea
            value={channelForm.description}
            onChange={(event) =>
              onChannelForm({ ...channelForm, description: event.target.value })
            }
          />
        </FormField>
        {channelForm.type === "webhook" ? (
          <FormField label="Webhook URL">
            <Input
              required
              value={channelForm.url}
              onChange={(event) =>
                onChannelForm({ ...channelForm, url: event.target.value })
              }
            />
          </FormField>
        ) : (
          <>
            <FormField label="SMTP host">
              <Input
                required
                value={channelForm.smtpHost}
                onChange={(event) =>
                  onChannelForm({
                    ...channelForm,
                    smtpHost: event.target.value,
                  })
                }
              />
            </FormField>
            <FormField label="SMTP port">
              <Input
                required
                value={channelForm.smtpPort}
                onChange={(event) =>
                  onChannelForm({
                    ...channelForm,
                    smtpPort: event.target.value,
                  })
                }
              />
            </FormField>
            <FormField label="From">
              <Input
                required
                value={channelForm.from}
                onChange={(event) =>
                  onChannelForm({ ...channelForm, from: event.target.value })
                }
              />
            </FormField>
            <FormField label="To">
              <Input
                required
                value={channelForm.to}
                onChange={(event) =>
                  onChannelForm({ ...channelForm, to: event.target.value })
                }
              />
            </FormField>
          </>
        )}
      </DialogBody>
      <DialogFooter>
        <DialogCancel onClick={onCancelChannel} disabled={savingChannel}>
          Cancel
        </DialogCancel>
        <Button type="submit" variant="primary" loading={savingChannel}>
          {savingChannel
            ? "Saving"
            : editingChannelId
              ? "Save channel"
              : "Create channel"}
        </Button>
      </DialogFooter>
    </form>
  );
}

function Events({
  services,
  events,
  filteredEvents,
  eventTypeFilter,
  eventResourceFilter,
  eventSearch,
  eventTypes,
  eventResourceTypes,
  onEventTypeFilter,
  onEventResourceFilter,
  onEventSearch,
}: OperationalWorkspaceProps) {
  return (
    <div className="grid min-w-0 gap-4">
      <Card>
        <FilterBar>
          <label className={fieldClass}>
            Type
            <Select
              value={eventTypeFilter}
              onChange={(event) => onEventTypeFilter(event.target.value)}
            >
              <option value="">All event types</option>
              {eventTypes.map((type) => (
                <option key={type} value={type}>
                  {formatEventType(type)}
                </option>
              ))}
            </Select>
          </label>
          <label className={fieldClass}>
            Resource
            <Select
              value={eventResourceFilter}
              onChange={(event) => onEventResourceFilter(event.target.value)}
            >
              <option value="all">All resources</option>
              {eventResourceTypes.map((type) => (
                <option key={type} value={type}>
                  {type}
                </option>
              ))}
            </Select>
          </label>
          <label className={`${fieldClass} min-w-60`}>
            Search
            <SearchInput
              value={eventSearch}
              onChange={(event) => onEventSearch(event.target.value)}
              placeholder="Search events"
            />
          </label>
          <span className={`ml-auto ${muted}`}>
            {filteredEvents.length} shown
          </span>
        </FilterBar>
        {filteredEvents.length === 0 ? (
          <EmptyState
            title={events.length ? "No events match" : "No events recorded"}
            description={
              events.length
                ? "No registry events match the current filters."
                : "Registry activity will appear here as it is recorded."
            }
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Time</TableHead>
                <TableHead>Event</TableHead>
                <TableHead>Resource</TableHead>
                <TableHead>Actor</TableHead>
                <TableHead>Message</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredEvents.map((event) => (
                <TableRow key={event.id}>
                  <TableCell
                    className="alauda-timestamp"
                    title={formatTimestamp(event.timestamp)}
                  >
                    {formatActivityTimestamp(event.timestamp)}
                  </TableCell>
                  <TableCell>
                    <Badge>
                      <Activity size={14} aria-hidden="true" />
                      {formatEventType(event.type)}
                      <span className="sr-only">{event.type}</span>
                    </Badge>
                  </TableCell>
                  <TableCell>
                    <span>{event.resourceType}</span>
                    <br />
                    <ServiceIdentity service={event.resourceType.toLowerCase()==="service"
                      ? services.find(({id})=>id===event.resourceId) : undefined}
                      fallback={<code>{event.resourceId}</code>} />
                  </TableCell>
                  <TableCell className={muted}>{event.actor}</TableCell>
                  <TableCell>
                    {event.message.length > 120 ? (
                      <details className="alauda-event-details">
                        <summary>
                          <ChevronRight size={16} aria-hidden="true" />
                          <span
                            className="alauda-truncate"
                            title={event.message}
                          >
                            {event.message || "Event details"}
                          </span>
                        </summary>
                        <p>{event.message}</p>
                      </details>
                    ) : (
                      event.message
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>
    </div>
  );
}

function CategoryHealthSummary({
  services,deployments,instances,healthStates,instanceCounts,
}: Pick<OperationalWorkspaceProps,"services"|"deployments"|"instances"|"healthStates"|"instanceCounts">) {
  const stateByInstance=new Map((healthStates ?? []).map((state)=>[state.instanceId,state.monitored]));
  const serviceByDeployment=new Map(deployments.map((deployment)=>[deployment.id,deployment.serviceId]));
  const monitoring=new Map<string,{known:number;enabled:number;total:number}>();
  for (const instance of instances) {
    const id=serviceByDeployment.get(instance.deploymentId);
    if (!id) continue;
    const state=monitoring.get(id) ?? {known:0,enabled:0,total:0};
    const monitored=stateByInstance.get(instance.id);
    state.total++;
    if (monitored!==undefined) state.known++;
    if (monitored) state.enabled++;
    monitoring.set(id,state);
  }
  const summary=new Map<string,{category:NonNullable<Service["category"]>;healthy:number;degraded:number;unhealthy:number;unknown:number;unmonitored:number;disabled:number}>();
  for (const service of services) {
    const {category}=service;
    if (!category) continue;
    const row=summary.get(category.id) ?? {category,healthy:0,degraded:0,unhealthy:0,unknown:0,unmonitored:0,disabled:0};
    const status=service.healthStatus?.toLowerCase();
    const checks=monitoring.get(service.id);
    if (status==="healthy" || status==="degraded" || status==="unhealthy" || status==="disabled") row[status]++;
    else if (instanceCounts?.get(service.id)===0 || checks && checks.known===checks.total && !checks.enabled) row.unmonitored++;
    else row.unknown++;
    summary.set(category.id,row);
  }
  if (!summary.size) return null;
  return <Card>
    <SectionHeader title="Health by category" />
    <Table aria-label="Health by category">
      <TableHeader><TableRow><TableHead>Category</TableHead>
        {["Healthy","Degraded","Unhealthy","Unknown","Not monitored","Disabled"].map((label)=><TableHead key={label} numeric>{label}</TableHead>)}
      </TableRow></TableHeader>
      <TableBody>{[...summary.values()].sort((a,b)=>Number(a.category.key==="uncategorized")-Number(b.category.key==="uncategorized") || a.category.name.localeCompare(b.category.name))
        .map(({category,healthy,degraded,unhealthy,unknown,unmonitored,disabled})=><TableRow key={category.id}>
          <TableCell><span className="service-category-label"><ServiceCategoryIcon category={category} />{category.name}</span></TableCell>
          {[healthy,degraded,unhealthy,unknown,unmonitored,disabled].map((count,index)=><TableCell key={index} numeric>{count.toLocaleString()}</TableCell>)}
        </TableRow>)}</TableBody>
    </Table>
  </Card>;
}
