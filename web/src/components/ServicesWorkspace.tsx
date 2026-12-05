import { ServiceExplorer, type ServiceExplorerProps } from "./ServiceExplorer";
import { ServiceDiscoveryInsights } from "./ServiceDiscoveryInsights";
import "./services.css";
import { FormEvent, useId, useRef, useState, type CSSProperties } from "react";
import { ServiceHealthView } from "./ServiceHealthView";
import { HealthCheckForm } from "./HealthCheckForm";
import { EndpointEditor } from "./EndpointEditor";
import type { ServiceCategory } from "../api";
import { ServiceCategoryIcon } from "./ServiceCategoryIcon";
import { ServiceCategoryPicker } from "./ServiceCategoryPicker";
import {
  validateEndpointCollection,
  endpointPath,
  getEndpointKindCapabilities,
  type EndpointFormValue,
} from "../lib/endpoint-form";
import {
  ArrowLeft,
  Boxes,
  ChevronRight,
  Clock,
  Copy,
  Plus,
  Trash2,
  Pencil,
} from "lucide-react";

import {
  AvailabilitySummary,
  Endpoint,
  Environment,
  EventRecord,
  HealthCheck,
  HealthStateView,
  Incident,
  Service,
  ServiceDeployment,
  ServiceInstance,
} from "../api";
import {
  formatActivityTimestamp,
  formatEventType,
  formatTimestamp,
  pluralize,
} from "../utils/format";
import {
  ActionGroup,
  ActionMenu,
  notify,
  Button,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Alert,
  EmptyState,
  EntityDetailHeader,
  EntitySummary,
  FormField,
  FormSection,
  IconButton,
  Input,
  Section,
  Workspace,
  ActivityList,
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
  DefinitionList,
  Inline,
  ContextualAction,
  Select,
  SectionHeader,
  StatusIndicator,
  HealthStatus,
  Switch,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Textarea,
} from "./ui";

type RegistrationFormState = {
  environmentId: string;
  instanceName: string;
  address: string;
  description: string;
  endpoints: EndpointFormValue[];
};
type ServiceForm = { name: string; displayName: string; description: string; categoryId: string | undefined };
type InstanceEditForm = {
  address: string;
  description: string;
  enabled: boolean;
};
type EndpointEditForm = EndpointFormValue;

type ServicesWorkspaceProps = {
  categories: ServiceCategory[];
  categoriesError: string;
  canAssignCategory: boolean;
  onHealthSaved: () => Promise<void>;
  onHealthResults: (serviceId?: string, checkId?: string) => void;
  onHealthChecks?: (serviceId: string) => void;
  onConfigureInstance?: (instance: ServiceInstance) => void;
  error: string;
  environments: Environment[];
  services: Service[];
  deployments: ServiceDeployment[];
  instances: ServiceInstance[];
  endpoints: Endpoint[];
  healthChecks: HealthCheck[];
  healthStates: HealthStateView[];
  incidents: Incident[];
  events: EventRecord[];
  availability: {
    availability24h?: AvailabilitySummary;
    availability7d?: AvailabilitySummary;
    availability30d?: AvailabilitySummary;
  };
  selectedEnvironmentId: string;
  selectedServiceId: string;
  onSelectService: (id: string) => void;
  detailOpen: boolean;
  onBackToServices: () => void;
  explorer: Omit<
    ServiceExplorerProps,
    "id" | "headingRef" | "selectedId" | "onNavigate"
  >;
  serviceTab: string;
  setServiceTab: (value: string) => void;
  serviceForm: ServiceForm;
  setServiceForm: React.Dispatch<React.SetStateAction<ServiceForm>>;
  showCreateService: boolean;
  setShowCreateService: (value: boolean) => void;
  handleCreateService: (event: FormEvent<HTMLFormElement>) => void;
  editingServiceId: string;
  setEditingServiceId: (value: string) => void;
  serviceEditForm: ServiceForm;
  setServiceEditForm: React.Dispatch<React.SetStateAction<ServiceForm>>;
  handleUpdateService: (event: FormEvent<HTMLFormElement>) => void;
  handleDeleteService: (service: Service) => void;
  savingService: boolean;
  showAddRuntime: boolean;
  setShowAddRuntime: (value: boolean) => void;
  registrationForm: RegistrationFormState;
  setRegistrationForm: React.Dispatch<
    React.SetStateAction<RegistrationFormState>
  >;
  registrationSuccess: string;
  savingRegistration: boolean;
  addRegistrationEndpoint: () => void;
  removeRegistrationEndpoint: (index: number) => void;
  setPrimaryRegistrationEndpoint: (index: number) => void;
  updateRegistrationEndpoint: (
    index: number,
    updates: Partial<RegistrationFormState["endpoints"][number]>,
  ) => void;
  handleRegisterInstance: (event: FormEvent<HTMLFormElement>) => void;
  closeRuntimeDialog: () => void;
  registeredRuntime?: {
    instanceId: string;
    name: string;
    address: string;
    endpoints: Endpoint[];
  };
  editingInstanceId: string;
  setEditingInstanceId: (value: string) => void;
  instanceEditForm: InstanceEditForm;
  setInstanceEditForm: React.Dispatch<React.SetStateAction<InstanceEditForm>>;
  handleUpdateInstance: (event: FormEvent<HTMLFormElement>) => void;
  handleDeleteInstance: (instance: ServiceInstance) => void;
  savingRuntimeEdit: boolean;
  editingEndpointId: string;
  addingEndpointInstanceId: string;
  startAddEndpoint: (instance: ServiceInstance) => void;
  setEditingEndpointId: (value: string) => void;
  setAddingEndpointInstanceId: (value: string) => void;
  endpointEditForm: EndpointEditForm;
  setEndpointEditForm: React.Dispatch<React.SetStateAction<EndpointEditForm>>;
  handleUpdateEndpoint: (event: FormEvent<HTMLFormElement>) => void;
  handleDeleteEndpoint: (endpoint: Endpoint) => void;
  editingHealthCheckId: string;
  setEditingHealthCheckId: (value: string) => void;
  healthTargetInstanceId: string;
  setHealthTargetInstanceId: (id: string) => void;
  handleDeleteHealthCheck: (check: HealthCheck) => void;
  savingHealthCheck: boolean;
  handleRunHealthCheck: (id: string) => Promise<void>;
  startEditHealthCheck: (check: HealthCheck) => void;
  setError: (value: string) => void;
};

export function ServicesWorkspace(props: ServicesWorkspaceProps) {
  const [healthInstanceContext, setHealthInstanceContext] = useState<string>();
  const catalogId = useId();
  const listHeading = useRef<HTMLHeadingElement>(null);
  const detailHeading = useRef<HTMLHeadingElement>(null);
  const drag = useRef<{ x: number; width: number }>();
  const [catalogWidth, setCatalogWidth] = useState<number>(
    () =>
      Math.round(Number(localStorage.getItem("alauda.service-list-width"))) ||
      0,
  );
  const [resizing, setResizing] = useState(false);
  const selectedService = props.services.find(
    (service) => service.id === props.selectedServiceId,
  );
  const selectedDeployments = props.deployments.filter(
    (deployment) => deployment.serviceId === selectedService?.id,
  );
  const deploymentIds = new Set(
    selectedDeployments.map((deployment) => deployment.id),
  );
  const selectedInstances = props.instances.filter((instance) =>
    deploymentIds.has(instance.deploymentId),
  );
  function bounds() {
    const style = getComputedStyle(document.documentElement);
    return {
      min: parseInt(style.getPropertyValue("--service-list-min"), 10) || 280,
      max: parseInt(style.getPropertyValue("--service-list-max"), 10) || 480,
    };
  }

  function resize(width: number, persist: boolean) {
    const { min, max } = bounds();
    const next = Math.min(max, Math.max(min, width));
    setCatalogWidth(next);
    if (persist)
      localStorage.setItem("alauda.service-list-width", String(next));
  }

  function focusOnCompactScreen(target: HTMLHeadingElement | null) {
    if (window.innerWidth < 1200) requestAnimationFrame(() => target?.focus());
  }
  const instanceIds = new Set(selectedInstances.map((instance) => instance.id));
  const selectedEndpoints = props.endpoints.filter((endpoint) =>
    instanceIds.has(endpoint.instanceId),
  );
  const selectedHealthChecks = props.healthChecks.filter((check) =>
    instanceIds.has(check.instanceId),
  );
  const selectedEvents = props.events.filter(
    (event) => event.serviceId === props.selectedServiceId,
  );
  const status = selectedService ? serviceStatus(selectedService) : "unknown";
  const environmentCount = new Set(
    selectedDeployments.map((deployment) => deployment.environmentId),
  ).size;
  const counts = [
    { label: "Environments", value: environmentCount },
    { label: "Instances", value: selectedInstances.length },
    { label: "Endpoints", value: selectedEndpoints.length },
  ];

  return (
    <section className="services-workspace-new">
      <ContextualAction
        label="Create service"
        icon={Plus}
        onClick={() => {
          props.setError("");
          props.setShowCreateService(true);
        }}
      />
      <div
        className="services-layout-new"
        data-detail-open={props.detailOpen && Boolean(selectedService)}
        data-resizing={resizing || undefined}
        style={
          catalogWidth
            ? ({
                "--service-catalog-width": `${catalogWidth}px`,
              } as CSSProperties)
            : undefined
        }
      >
        <ServiceExplorer
          {...props.explorer}
          id={catalogId}
          headingRef={listHeading}
          selectedId={props.selectedServiceId}
          onNavigate={(id) => {
            props.onSelectService(id);
            requestAnimationFrame(() =>
              focusOnCompactScreen(detailHeading.current),
            );
          }}
        />
        <div
          className="service-resize"
          role="separator"
          aria-label="Resize service list"
          aria-orientation="vertical"
          aria-controls={catalogId}
          aria-valuemin={280}
          aria-valuemax={480}
          aria-valuenow={Math.min(480, Math.max(280, catalogWidth || 360))}
          tabIndex={0}
          onKeyDown={(event) => {
            const current =
              event.currentTarget.previousElementSibling?.getBoundingClientRect()
                .width || 360;
            const { min, max } = bounds();
            const target = {
              ArrowLeft: current - 8,
              ArrowRight: current + 8,
              Home: min,
              End: max,
            }[event.key];
            if (target === undefined) return;
            event.preventDefault();
            resize(target, true);
          }}
          onPointerDown={(event) => {
            if (event.button !== 0) return;
            drag.current = {
              x: event.clientX,
              width:
                event.currentTarget.previousElementSibling?.getBoundingClientRect()
                  .width || 360,
            };
            event.currentTarget.setPointerCapture(event.pointerId);
            setResizing(true);
          }}
          onPointerMove={(event) => {
            if (drag.current)
              resize(
                drag.current.width + event.clientX - drag.current.x,
                false,
              );
          }}
          onPointerUp={(event) => {
            if (drag.current)
              resize(drag.current.width + event.clientX - drag.current.x, true);
            drag.current = undefined;
            setResizing(false);
          }}
          onLostPointerCapture={() => {
            drag.current = undefined;
            setResizing(false);
          }}
        />
        <Workspace
          className="service-detail-new alauda-entity-details"
          aria-label="Service details"
        >
          {selectedService ? (
            <>
              <Button
                className="service-back"
                variant="ghost"
                onClick={() => {
                  props.onBackToServices();
                  focusOnCompactScreen(listHeading.current);
                }}
              >
                <ArrowLeft size={16} aria-hidden="true" /> Back to services
              </Button>
              <EntityDetailHeader
                icon={Boxes}
                iconElement={selectedService.category && <ServiceCategoryIcon category={selectedService.category} size={22} />}
                title={selectedService.displayName || selectedService.name}
                headingRef={detailHeading}
                status={<HealthStatus variant="badge" status={selectedService.healthStatus} />}
                description={selectedService.description}
                metadata={
                  [
                    selectedService.category?.name,
                    ...(props.serviceTab === "overview" ? [] : [
                        pluralize(environmentCount, "environment"),
                        pluralize(selectedInstances.length, "instance"),
                        pluralize(selectedEndpoints.length, "endpoint"),
                    ]),
                  ].filter(Boolean).join(" · ") || undefined
                }
                actions={
                  <>
                    <IconButton
                      label="Edit service"
                      variant="ghost"
                      onClick={() => {
                        props.setError("");
                        props.setEditingServiceId(selectedService.id);
                        props.setServiceEditForm({
                          name: selectedService.name,
                          displayName:
                            selectedService.displayName || selectedService.name,
                          description: selectedService.description ?? "",
                          categoryId: selectedService.categoryId ?? selectedService.category?.id,
                        });
                      }}
                    >
                      <Pencil size={16} aria-hidden="true" />
                    </IconButton>
                    <ActionMenu
                      label="Service actions"
                      items={[
                        {
                          label: "Copy ID",
                          onSelect: () =>
                            navigator.clipboard
                              .writeText(selectedService.id)
                              .then(() => notify.success("Service ID copied."))
                              .catch(() =>
                                props.setError("Failed to copy service ID."),
                              ),
                        },
                        {
                          label: "Delete service",
                          onSelect: () =>
                            props.handleDeleteService(selectedService),
                          destructive: true,
                        },
                      ]}
                    />
                  </>
                }
              />
              <Tabs
                value={props.serviceTab}
                onValueChange={props.setServiceTab}
              >
                <TabsList aria-label="Service sections">
                  <TabsTrigger value="overview">Overview</TabsTrigger>
                  <TabsTrigger value="instances">Instances</TabsTrigger>
                  <TabsTrigger value="health">Health</TabsTrigger>
                  <TabsTrigger value="incidents">Incidents</TabsTrigger>
                  <TabsTrigger value="events">Events</TabsTrigger>
                </TabsList>
                <TabsContent value="overview">
                  <ServiceOverview
                    counts={counts}
                    discoveryInsights={selectedService.discoveryInsights}
                    discoveryNow={props.explorer.discoveryNow}
                    service={selectedService}
                    discoveryEnvironment={props.environments.find(({ id }) => id === props.selectedEnvironmentId)?.key}
                    onNavigate={props.onSelectService}
                    healthChecks={selectedHealthChecks}
                    availability={props.availability}
                    events={selectedEvents}
                  />
                </TabsContent>
                <TabsContent value="instances">
                  <ServiceInstances
                    {...props}
                    service={selectedService}
                    onConfigureInstance={(instance) =>
                      setHealthInstanceContext(instance.id)
                    }
                    deployments={selectedDeployments}
                    instances={selectedInstances}
                    endpoints={selectedEndpoints}
                    healthChecks={selectedHealthChecks}
                    environments={props.environments}
                  />
                </TabsContent>
                <TabsContent value="health">
                  <ServiceHealthView
                    status={status}
                    serviceKey={selectedService.name}
                    environmentKey={props.environments.find(({ id }) => id === props.selectedEnvironmentId)?.key}
                    key={selectedService.id}
                    onResults={(checkId) =>
                      props.onHealthResults(selectedService.id, checkId)
                    }
                    onChecks={() => props.onHealthChecks?.(selectedService.id)}
                    checks={selectedHealthChecks}
                    states={props.healthStates}
                    instances={selectedInstances}
                    endpoints={selectedEndpoints}
                    availability={props.availability}
                    error={props.error}
                    saving={props.savingHealthCheck}
                    onInstances={() => props.setServiceTab("instances")}
                    onEdit={props.startEditHealthCheck}
                    onDelete={props.handleDeleteHealthCheck}
                    onRun={props.handleRunHealthCheck}
                    onSaved={props.onHealthSaved}
                    onConfigure={(instance) => {
                      setHealthInstanceContext(undefined);
                      props.onConfigureInstance?.(instance);
                      props.setEditingHealthCheckId("new");
                      props.setHealthTargetInstanceId(instance.id);
                    }}
                  />
                </TabsContent>
                <TabsContent value="incidents">
                  <ServiceIncidents
                    incidents={props.incidents.filter(
                      (incident) => incident.serviceId === selectedService.id,
                    )}
                  />
                </TabsContent>
                <TabsContent value="events">
                  <ServiceEvents events={selectedEvents} />
                </TabsContent>
              </Tabs>
            </>
          ) : (
            <EmptyState
              variant="section"
              title="Select a service"
              description="Choose a service from the catalog to inspect its configuration and operational state."
            />
          )}
        </Workspace>
      </div>
      <ServiceFormDialog
        open={props.showCreateService}
        title="Create service"
        error={props.error}
        form={props.serviceForm}
        setForm={props.setServiceForm}
        saving={props.savingService}
        onClose={() => props.setShowCreateService(false)}
        onSubmit={props.handleCreateService}
        categories={props.canAssignCategory ? props.categories : undefined}
        categoriesError={props.canAssignCategory ? props.categoriesError : undefined}
      />
      {props.editingServiceId ? (
        <ServiceFormDialog
          open
          title="Edit service"
          error={props.error}
          form={props.serviceEditForm}
          setForm={props.setServiceEditForm}
          saving={props.savingService}
          onClose={() => props.setEditingServiceId("")}
          onSubmit={props.handleUpdateService}
          categories={props.canAssignCategory ? props.categories : undefined}
          categoriesError={props.canAssignCategory ? props.categoriesError : undefined}
        />
      ) : null}
      {selectedService && props.showAddRuntime && !props.registeredRuntime ? (
        <AddInstanceDialog {...props} service={selectedService} />
      ) : null}
      {selectedService && props.showAddRuntime && props.registeredRuntime ? (
        <RegisteredInstanceSuccess {...props} service={selectedService} />
      ) : null}
      {props.editingHealthCheckId ? (
        <HealthDialog
          {...props}
          instances={selectedInstances}
          lockedInstanceId={healthInstanceContext}
          endpoints={selectedEndpoints}
        />
      ) : null}
    </section>
  );
}

function ServiceOverview({
  counts,
  discoveryInsights,
  discoveryNow,
  service,
  discoveryEnvironment,
  onNavigate,
  healthChecks,
  availability,
  events,
}: {
  counts: React.ComponentProps<typeof EntitySummary>["items"];
  discoveryInsights?: Service["discoveryInsights"];
  discoveryNow: number;
  service: Service;
  discoveryEnvironment?: string;
  onNavigate: (id: string) => void;
  healthChecks: HealthCheck[];
  availability: ServicesWorkspaceProps["availability"];
  events: EventRecord[];
}) {
  const windows: Array<[string, AvailabilitySummary | undefined]> = [
    ["24 hours", availability.availability24h],
    ["7 days", availability.availability7d],
    ["30 days", availability.availability30d],
  ];
  return (
    <div className="alauda-detail-stack">
      <EntitySummary label="Service summary" items={counts} />
      {discoveryInsights && (
        <ServiceDiscoveryInsights
          key={JSON.stringify([service.id, discoveryEnvironment])}
          insights={discoveryInsights}
          now={discoveryNow}
          service={service.name}
          environment={discoveryEnvironment}
          onNavigate={onNavigate}
        />
      )}
      <div className="alauda-overview-columns">
        <Section title="Availability" divider={false}>
          <dl className="alauda-overview-availability">
            {windows.map(([label, summary]) => {
              const observed = summary?.observedAvailabilityPercent;
              const coverage = summary?.monitoringCoveragePercent;
              return (
                <div key={label}>
                  <dt>{label}</dt>
                  <dd data-no-data={observed == null || undefined}>
                    {observed != null
                      ? `${observed.toFixed(2)}%`
                      : "No data"}
                  </dd>
                  {coverage != null && <dd className="text-xs text-[var(--text-muted)]">{coverage.toFixed(1)}% coverage</dd>}
                </div>
              );
            })}
          </dl>
        </Section>
        <Section title="Monitoring" divider={false}>
          {healthChecks.length ? (
            <div className="compact-list-new">
              {healthChecks.slice(0, 4).map((check) => (
                <div key={check.id}>
                  <strong>{check.name}</strong>
                  <StatusIndicator domain="configuration"
                    status={check.enabled ? "enabled" : "disabled"}
                  />
                </div>
              ))}
            </div>
          ) : (
            <EmptyState variant="inline" text="No health checks configured." />
          )}
        </Section>
      </div>
      <Section
        title="Recent activity"
        divider={false}
        className="alauda-overview-recent"
      >
        {events.length ? (
          <ActivityList
            items={events.slice(0, 5).map((event) => ({
              id: event.id,
              time: formatActivityTimestamp(event.timestamp),
              event: formatEventType(event.type),
              context: event.message,
            }))}
          />
        ) : (
          <EmptyState
            variant="inline"
            icon={Clock}
            text="No events recorded for this service in the selected scope."
          />
        )}
      </Section>
    </div>
  );
}

type InstanceWorkspaceProps = ServicesWorkspaceProps & {
  service: Service;
  deployments: ServiceDeployment[];
  instances: ServiceInstance[];
  endpoints: Endpoint[];
  healthChecks: HealthCheck[];
  environments: Environment[];
};

function ServiceInstances(props: InstanceWorkspaceProps) {
  const [selectedId, setSelectedId] = useState("");
  const [collapsed, setCollapsed] = useState<string[]>([]);
  const selected = props.instances.find(
    (instance) => instance.id === selectedId,
  );
  function closeInstance() {
    props.setEditingInstanceId("");
    props.setEditingEndpointId("");
    props.setAddingEndpointInstanceId("");
    setSelectedId("");
  }
  function openInstance(instance: ServiceInstance) {
    closeInstance();
    props.setError("");
    setSelectedId(instance.id);
  }
  return (
    <div className="service-section-new">
      <SectionHeader
        title="Instances"
        action={
          <Button
            onClick={() => {
              props.setError("");
              props.setShowAddRuntime(true);
            }}
            variant="primary"
          >
            <Plus size={16} /> Add instance
          </Button>
        }
      />
      {props.instances.length === 0 ? (
        <EmptyState
          variant="section"
          title="No instances yet"
          description="Add an instance to register service addresses and endpoints."
        />
      ) : (
        <div className="grid gap-4">
          {props.environments.map((environment) => {
            const deployments = new Set(
              props.deployments
                .filter((item) => item.environmentId === environment.id)
                .map((item) => item.id),
            );
            const instances = props.instances.filter((instance) =>
              deployments.has(instance.deploymentId),
            );
            if (!instances.length) return null;
            const expanded = !collapsed.includes(environment.id);
            const groupId = `instances-${environment.id}`;
            return (
              <section key={environment.id} className="service-instance-group">
                <h4 className="alauda-detail-subsection">
                  <button
                    type="button"
                    aria-expanded={expanded}
                    aria-controls={groupId}
                    onClick={() =>
                      setCollapsed((current) =>
                        expanded
                          ? [...current, environment.id]
                          : current.filter((id) => id !== environment.id),
                      )
                    }
                  >
                    <ChevronRight size={16} aria-hidden="true" />
                    <span className="alauda-truncate" title={environment.name}>
                      {environment.name}
                    </span>
                    <span>{pluralize(instances.length, "instance")}</span>
                  </button>
                </h4>
                <div id={groupId} hidden={!expanded}>
                  <Table
                    className="service-instance-table"
                    aria-label={`Instances in ${environment.name}`}
                  >
                    <colgroup>
                      <col />
                      <col />
                      <col />
                      <col />
                      <col />
                    </colgroup>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Instance</TableHead>
                        <TableHead>Address</TableHead>
                        <TableHead numeric>Endpoints</TableHead>
                        <TableHead>Monitoring</TableHead>
                        <TableHead>Status</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {instances.map((instance) => {
                        const checks = props.healthChecks.filter(
                          (check) => check.instanceId === instance.id,
                        );
                        const state = props.healthStates.find(
                          (item) => item.instanceId === instance.id,
                        );
                        const address = instance.port
                          ? `${instance.address}:${instance.port}`
                          : instance.address;
                        return (
                          <TableRow key={instance.id}>
                            <TableCell>
                              <Button
                                variant="link"
                                className="service-instance-link"
                                onClick={() => openInstance(instance)}
                                title={instance.name}
                                aria-label={`View details for ${instance.name}`}
                              >
                                <span className="alauda-truncate">
                                  {instance.name}
                                </span>
                              </Button>
                            </TableCell>
                            <TableCell>
                              <div className="service-address">
                                <code
                                  className="alauda-truncate"
                                  title={address}
                                >
                                  {address}
                                </code>
                                <IconButton
                                  variant="ghost"
                                  label={`Copy address for ${instance.name}`}
                                  onClick={async () => {
                                    try {
                                      await navigator.clipboard.writeText(
                                        address,
                                      );
                                      notify.success("Address copied", address);
                                    } catch {
                                      notify.error(
                                        "Unable to copy address",
                                        address,
                                      );
                                    }
                                  }}
                                >
                                  <Copy size={16} />
                                </IconButton>
                              </div>
                            </TableCell>
                            <TableCell numeric>
                              {
                                props.endpoints.filter(
                                  (endpoint) =>
                                    endpoint.instanceId === instance.id,
                                ).length
                              }
                            </TableCell>
                            <TableCell>
                              <StatusIndicator
                                domain="monitoring"
                                status={checks.length ? "configured" : "not configured"}
                                label={checks.length ? pluralize(checks.length, "health check") : undefined}
                              />
                            </TableCell>
                            <TableCell>
                              <HealthStatus
                                status={
                                  !instance.enabled
                                    ? "disabled"
                                    : state?.currentState
                                      ? state.currentState
                                      : undefined
                                }
                              />
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </div>
              </section>
            );
          })}
        </div>
      )}
      {selected ? (
        <InstanceDetails
          key={selected.id}
          {...props}
          instance={selected}
          onClose={closeInstance}
        />
      ) : null}
    </div>
  );
}

function InstanceDetails(
  props: InstanceWorkspaceProps & {
    instance: ServiceInstance;
    onClose: () => void;
  },
) {
  const [tab, setTab] = useState("endpoints");
  const instance = props.instance;
  const endpoints = props.endpoints.filter(
    (endpoint) => endpoint.instanceId === instance.id,
  );
  const checks = props.healthChecks.filter(
    (check) => check.instanceId === instance.id,
  );
  const deployment = props.deployments.find(
    (item) => item.id === instance.deploymentId,
  );
  const environment = deployment
    ? environmentName(props.environments, deployment.environmentId)
    : "Unknown environment";
  const editorOpen =
    props.addingEndpointInstanceId === instance.id ||
    endpoints.some((endpoint) => endpoint.id === props.editingEndpointId);
  function closeEditor() {
    props.setEditingEndpointId("");
    props.setAddingEndpointInstanceId("");
    props.setError("");
  }
  function editInstance() {
    props.setError("");
    props.setEditingInstanceId(instance.id);
    props.setInstanceEditForm({
      address: instance.address,
      description: instance.description ?? "",
      enabled: instance.enabled,
    });
    setTab("details");
  }
  function configureHealth() {
    props.onClose();
    props.setServiceTab("health");
    props.onConfigureInstance?.(instance);
    props.setHealthTargetInstanceId(instance.id);
    props.setEditingHealthCheckId("new");
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) {
          if (editorOpen) closeEditor();
          else props.onClose();
        }
      }}
    >
      <DialogContent
        size={editorOpen ? "md" : "lg"}
        density={
          editorOpen || props.editingInstanceId === instance.id
            ? undefined
            : "compact"
        }
      >
        <DialogHeader>
          <DialogTitle>
            {editorOpen
              ? props.addingEndpointInstanceId
                ? "Add endpoint"
                : "Edit endpoint"
              : instance.name}
          </DialogTitle>
          <DialogDescription>
            {editorOpen ? instance.name : instance.address} · {environment}
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
          {props.error &&
          !(editorOpen && props.error.startsWith("An endpoint named")) ? (
            <Alert tone="danger" title={props.error} />
          ) : null}
          {editorOpen ? (
            <EndpointForm {...props} onClose={closeEditor} />
          ) : (
            <>
              <Inline>
                <StatusIndicator domain="configuration" variant="badge"
                  status={instance.enabled ? "enabled" : "disabled"}
                />
                <Button size="sm" variant="ghost" onClick={editInstance}>
                  Edit instance
                </Button>
              </Inline>
              <Tabs value={tab} onValueChange={setTab}>
                <TabsList aria-label="Instance sections">
                  <TabsTrigger value="endpoints">Endpoints</TabsTrigger>
                  <TabsTrigger value="monitoring">Monitoring</TabsTrigger>
                  <TabsTrigger value="details">Details</TabsTrigger>
                </TabsList>
                <TabsContent value="endpoints">
                  <Section
                    title="Endpoints"
                    divider={false}
                    action={
                      endpoints.length ? (
                        <Button
                          size="sm"
                          onClick={() => {
                            props.setError("");
                            props.startAddEndpoint(instance);
                          }}
                        >
                          <Plus size={14} />
                          Add endpoint
                        </Button>
                      ) : undefined
                    }
                  >
                    {endpoints.length ? (
                      <Table aria-label="Instance endpoints">
                        <TableHeader>
                          <TableRow>
                            <TableHead>kind</TableHead>
                            <TableHead>Port</TableHead>
                            <TableHead>Path</TableHead>
                            <TableHead>Primary</TableHead>
                            <TableHead>Status</TableHead>
                            <TableHead>Actions</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {endpoints.map((endpoint) => (
                            <TableRow key={endpoint.id}>
                              <TableCell>{formatKind(endpoint.kind)}</TableCell>
                              <TableCell>:{endpoint.port}</TableCell>
                              <TableCell>
                                {endpointPath(endpoint.kind, endpoint.path) ||
                                  "-"}
                              </TableCell>
                              <TableCell>
                                {endpoint.primary ? "Primary" : "-"}
                              </TableCell>
                              <TableCell>
                                <StatusIndicator domain="configuration"
                                  status={
                                    endpoint.enabled ? "enabled" : "disabled"
                                  }
                                />
                              </TableCell>
                              <TableCell>
                                <Inline>
                                  <IconButton
                                    label={`Edit endpoint ${endpoint.name}`}
                                    variant="ghost"
                                    onClick={() => {
                                      props.setError("");
                                      props.setAddingEndpointInstanceId("");
                                      props.setEditingEndpointId(endpoint.id);
                                      props.setEndpointEditForm({
                                        name: endpoint.name,
                                        kind: endpoint.kind,
                                        port: endpoint.port,
                                        path: endpointPath(
                                          endpoint.kind,
                                          endpoint.path,
                                        ),
                                        primary: endpoint.primary,
                                        enabled: endpoint.enabled,
                                      });
                                    }}
                                  >
                                    <Pencil size={14} />
                                  </IconButton>
                                  <IconButton
                                    label={`Remove endpoint ${endpoint.name}`}
                                    disabled={props.savingRuntimeEdit}
                                    variant="ghost"
                                    onClick={() =>
                                      props.handleDeleteEndpoint(endpoint)
                                    }
                                  >
                                    <Trash2 size={14} />
                                  </IconButton>
                                </Inline>
                              </TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    ) : (
                      <EmptyState
                        variant="section"
                        title="No endpoints yet"
                        description="Add an endpoint for this instance."
                        action={
                          <Button
                            size="sm"
                            onClick={() => {
                              props.setError("");
                              props.startAddEndpoint(instance);
                            }}
                          >
                            <Plus size={14} />
                            Add endpoint
                          </Button>
                        }
                      />
                    )}
                  </Section>
                </TabsContent>
                <TabsContent value="monitoring">
                  <Section title="Monitoring" divider={false}>
                    {checks.length ? (
                      <>
                        <p className="text-sm">
                          {pluralize(checks.length, "health check")} configured
                          · {checks.filter((check) => check.enabled).length}{" "}
                          enabled
                        </p>
                        <Button
                          size="sm"
                          variant="link"
                          onClick={() => {
                            props.onClose();
                            props.setServiceTab("health");
                          }}
                        >
                          View service health
                        </Button>
                      </>
                    ) : (
                      <EmptyState
                        variant="section"
                        title="No monitoring configured"
                        description="Configure a health check for this instance."
                        action={
                          <Button size="sm" onClick={configureHealth}>
                            Configure health
                          </Button>
                        }
                      />
                    )}
                  </Section>
                </TabsContent>
                <TabsContent value="details">
                  <Section title="Details" divider={false}>
                    {props.editingInstanceId === instance.id ? (
                      <form
                        className="grid gap-3"
                        onSubmit={props.handleUpdateInstance}
                      >
                        <FormField label="Address">
                          <Input
                            required
                            value={props.instanceEditForm.address}
                            autoFocus
                            onChange={(event) =>
                              props.setInstanceEditForm((current) => ({
                                ...current,
                                address: event.target.value,
                              }))
                            }
                          />
                        </FormField>
                        <FormField label="Description">
                          <Textarea
                            value={props.instanceEditForm.description}
                            onChange={(event) =>
                              props.setInstanceEditForm((current) => ({
                                ...current,
                                description: event.target.value,
                              }))
                            }
                          />
                        </FormField>
                        <FormField label="Enabled">
                          <Switch
                            checked={props.instanceEditForm.enabled}
                            onCheckedChange={(enabled) =>
                              props.setInstanceEditForm((current) => ({
                                ...current,
                                enabled,
                              }))
                            }
                          />
                        </FormField>
                        <ActionGroup>
                          <Button
                            variant="ghost"
                            onClick={() => props.setEditingInstanceId("")}
                          >
                            Cancel
                          </Button>
                          <Button
                            type="submit"
                            variant="primary"
                            disabled={props.savingRuntimeEdit}
                          >
                            Save instance
                          </Button>
                        </ActionGroup>
                      </form>
                    ) : (
                      <DefinitionList>
                        <dt>Address</dt>
                        <dd className="break-all">{instance.address}</dd>
                        <dt>Description</dt>
                        <dd>{instance.description || "No description"}</dd>
                        <dt>Environment</dt>
                        <dd>{environment}</dd>
                      </DefinitionList>
                    )}
                    <div className="mt-4 border-t border-[var(--border)] pt-3">
                      <Button
                        size="sm"
                        variant="danger"
                        disabled={props.savingRuntimeEdit}
                        onClick={() => props.handleDeleteInstance(instance)}
                      >
                        Remove instance
                      </Button>
                    </div>
                  </Section>
                </TabsContent>
              </Tabs>
            </>
          )}
        </DialogBody>
        {!editorOpen ? (
          <DialogFooter>
            <Button onClick={props.onClose}>Done</Button>
          </DialogFooter>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

function EndpointForm(
  props: ServicesWorkspaceProps & {
    onClose: () => void;
    endpoints: Endpoint[];
  },
) {
  const instanceId =
    props.addingEndpointInstanceId ||
    props.endpoints.find((endpoint) => endpoint.id === props.editingEndpointId)
      ?.instanceId;
  const existingNames = props.endpoints
    .filter(
      (endpoint) =>
        endpoint.instanceId === instanceId &&
        endpoint.id !== props.editingEndpointId,
    )
    .map((endpoint) => endpoint.name);
  const nameError =
    props.error.startsWith("An endpoint named") &&
    props.error.includes(`"${props.endpointEditForm.name.trim()}"`)
      ? props.error
      : undefined;
  return (
    <form className="grid gap-3" onSubmit={props.handleUpdateEndpoint}>
      <EndpointEditor
        value={props.endpointEditForm}
        onChange={props.setEndpointEditForm}
        existingNames={existingNames}
        errors={nameError ? { name: nameError } : {}}
        autoFocus
        disabled={props.savingRuntimeEdit}
      />
      <ActionGroup>
        <Button onClick={props.onClose} type="button" variant="ghost">
          Cancel
        </Button>
        <Button
          disabled={props.savingRuntimeEdit}
          type="submit"
          variant="primary"
        >
          Save
        </Button>
      </ActionGroup>
    </form>
  );
}

function ServiceIncidents({ incidents }: { incidents: Incident[] }) {
  return (
    <div className="service-section-new">
      <SectionHeader
        title="Incidents"
        description="Operational incidents associated with this service."
      />
      {incidents.length ? (
        <div className="compact-list-new">
          {incidents.map((incident) => (
            <div key={incident.id}>
              <strong>{incident.reason}</strong>
              <StatusIndicator domain="incident"
                status={incident.state}
              />
            </div>
          ))}
        </div>
      ) : (
        <EmptyState
          variant="section"
          title="No incidents"
          description="No incidents have been recorded for this service in the selected scope."
        />
      )}
    </div>
  );
}
function ServiceEvents({ events }: { events: EventRecord[] }) {
  return (
    <div className="service-section-new">
      <SectionHeader
        title="Events"
        description="Historical activity for this service."
      />
      {events.length ? (
        <div className="compact-list-new">
          {events.map((event) => (
            <div key={event.id}>
              <span>{formatTimestamp(event.timestamp)}</span>
              <strong>{formatEventType(event.type)}</strong>
              <small>{event.message}</small>
            </div>
          ))}
        </div>
      ) : (
        <EmptyState
          variant="section"
          title="No events"
          description="No service events have been recorded in the selected scope."
        />
      )}
    </div>
  );
}

function ServiceFormDialog({
  open,
  title,
  error,
  form,
  setForm,
  saving,
  onClose,
  onSubmit,
  categories,
  categoriesError,
}: {
  open: boolean;
  title: string;
  error: string;
  form: ServiceForm;
  setForm: React.Dispatch<React.SetStateAction<ServiceForm>>;
  saving: boolean;
  onClose: () => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  categories?: ServiceCategory[];
  categoriesError?: string;
}) {
  return (
    <Dialog open={open} onOpenChange={(value) => !value && onClose()}>
      <DialogContent size="md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            Keep catalog identity and description clear for operators.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={onSubmit}>
          <DialogBody>
            {error ? <Alert tone="danger" title={error} /> : null}
            <div className="form-stack-new">
              <FormField label="Name">
                <Input
                  required
                  value={form.name}
                  onChange={(event) =>
                    setForm((current) => ({
                      ...current,
                      name: event.target.value,
                    }))
                  }
                />
              </FormField>
              <FormField label="Display name">
                <Input
                  required
                  value={form.displayName}
                  onChange={(event) =>
                    setForm((current) => ({
                      ...current,
                      displayName: event.target.value,
                    }))
                  }
                />
              </FormField>
              <FormField label="Description">
                <Textarea
                  value={form.description}
                  onChange={(event) =>
                    setForm((current) => ({
                      ...current,
                      description: event.target.value,
                    }))
                  }
                />
              </FormField>
              {categories?.length ? <ServiceCategoryPicker categories={categories}
                value={form.categoryId ?? categories.find(({key})=>key==="uncategorized")?.id ?? ""}
                onChange={(categoryId)=>setForm((value)=>({...value,categoryId}))} disabled={saving} />
                : categoriesError ? <p role="status" className="service-category-muted">Categories are unavailable. Existing category settings will be preserved.</p> : null}
            </div>
          </DialogBody>
          <DialogFooter>
            <Button onClick={onClose} type="button" variant="ghost">
              Cancel
            </Button>
            <Button
              disabled={saving}
              loading={saving}
              type="submit"
              variant="primary"
            >
              {title.startsWith("Edit") ? "Save service" : "Create service"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function AddInstanceDialog(
  props: ServicesWorkspaceProps & { service: Service },
) {
  return (
    <Dialog
      open={props.showAddRuntime}
      onOpenChange={(value) => !value && props.closeRuntimeDialog()}
    >
      <DialogContent size="lg">
        <DialogHeader>
          <DialogTitle>Add instance</DialogTitle>
          <DialogDescription>
            {props.service.displayName || props.service.name} · add an
            environment instance and its endpoints.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={props.handleRegisterInstance}>
          <DialogBody>
            {props.error ? <Alert tone="danger" title={props.error} /> : null}
            <div className="form-stack-new">
              <FormField label="Environment">
                <Select
                  aria-label="Environment"
                  required
                  value={props.registrationForm.environmentId}
                  onChange={(event) =>
                    props.setRegistrationForm((current) => ({
                      ...current,
                      environmentId: event.target.value,
                    }))
                  }
                >
                  <option value="">Select environment</option>
                  {props.environments.map((environment) => (
                    <option key={environment.id} value={environment.id}>
                      {environment.name}
                    </option>
                  ))}
                </Select>
              </FormField>
              <div className="service-form-grid">
                <FormField label="Instance name">
                  <Input
                    required
                    value={props.registrationForm.instanceName}
                    onChange={(event) =>
                      props.setRegistrationForm((current) => ({
                        ...current,
                        instanceName: event.target.value,
                      }))
                    }
                  />
                </FormField>
                <FormField label="Address / hostname">
                  <Input
                    required
                    value={props.registrationForm.address}
                    onChange={(event) =>
                      props.setRegistrationForm((current) => ({
                        ...current,
                        address: event.target.value,
                      }))
                    }
                  />
                </FormField>
              </div>
              <FormField label="Description">
                <Textarea
                  value={props.registrationForm.description}
                  onChange={(event) =>
                    props.setRegistrationForm((current) => ({
                      ...current,
                      description: event.target.value,
                    }))
                  }
                />
              </FormField>
              <FormSection
                title="Endpoints"
                description="Names are unique within this instance. At most one endpoint can be primary."
              >
                <div className="endpoint-editor-section-new">
                  <ActionGroup>
                    <Button
                      onClick={props.addRegistrationEndpoint}
                      size="sm"
                      type="button"
                    >
                      <Plus size={14} />
                      Add endpoint
                    </Button>
                  </ActionGroup>
                  {props.registrationForm.endpoints.map((endpoint, index) => (
                    <fieldset
                      className="min-w-0 border-t border-[var(--border)] pt-3"
                      key={index}
                      aria-label={`Endpoint ${index + 1}`}
                    >
                      <EndpointEditor
                        value={endpoint}
                        labelPrefix={
                          props.registrationForm.endpoints.length > 1
                            ? `Endpoint ${index + 1}`
                            : ""
                        }
                        existingNames={props.registrationForm.endpoints
                          .filter((_, other) => other !== index)
                          .map((value) => value.name.trim())}
                        errors={
                          validateEndpointCollection(
                            props.registrationForm.endpoints,
                          )[index]
                        }
                        disabled={props.savingRegistration}
                        primaryLocked={
                          props.registrationForm.endpoints.length === 1
                        }
                        onChange={(value) =>
                          props.updateRegistrationEndpoint(index, value)
                        }
                        onRemove={() => props.removeRegistrationEndpoint(index)}
                      />
                    </fieldset>
                  ))}
                </div>
              </FormSection>
              {props.registrationSuccess ? (
                <p className="form-success-new" role="status">
                  {props.registrationSuccess}
                </p>
              ) : null}
              {props.registeredRuntime ? (
                <p className="form-success-new" role="status">
                  Instance added. Health monitoring can be configured from
                  Health.
                </p>
              ) : null}
            </div>
          </DialogBody>
          <DialogFooter>
            <Button
              onClick={props.closeRuntimeDialog}
              type="button"
              variant="ghost"
            >
              Cancel
            </Button>
            <Button
              disabled={props.savingRegistration}
              loading={props.savingRegistration}
              type="submit"
              variant="primary"
            >
              Add instance
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function RegisteredInstanceSuccess(
  props: ServicesWorkspaceProps & { service: Service },
) {
  const [configuring, setConfiguring] = useState(false);
  const [configured, setConfigured] = useState(false);
  const runtime = props.registeredRuntime;
  if (!runtime) return null;
  const instance = props.instances.find((i) => i.id === runtime.instanceId) || {
    id: runtime.instanceId,
    name: runtime.name,
    address: runtime.address,
    deploymentId: "",
    port: runtime.endpoints[0]?.port || 0,
    enabled: true,
  };
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.closeRuntimeDialog();
      }}
    >
      <DialogContent size="lg">
        <DialogHeader>
          <DialogTitle>Instance added</DialogTitle>
          <DialogDescription>
            {runtime.name} · {runtime.address}
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
          {!configuring ? (
            <div className="grid gap-2">
              <strong>Endpoints</strong>
              {runtime.endpoints.map((e) => (
                <span key={e.id}>
                  {e.name} · {formatKind(e.kind)} :{e.port}
                  {e.path || ""}
                </span>
              ))}
              <p role="status">
                {configured
                  ? "Health monitoring configured."
                  : "Health monitoring is not configured."}
              </p>
            </div>
          ) : (
            <HealthCheckForm
              instances={[instance]}
              endpoints={runtime.endpoints}
              instanceId={instance.id}
              endpointId={
                runtime.endpoints.find((e) => e.primary)?.id ||
                runtime.endpoints[0]?.id
              }
              onCancel={() => setConfiguring(false)}
              onSaved={async () => {
                setConfigured(true);
                setConfiguring(false);
                await props.onHealthSaved();
              }}
            />
          )}
        </DialogBody>
        {!configuring ? (
          <DialogFooter>
            {!configured ? (
              <Button onClick={() => setConfiguring(true)}>
                Configure health
              </Button>
            ) : null}
            <Button variant="primary" onClick={props.closeRuntimeDialog}>
              Done
            </Button>
          </DialogFooter>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

function HealthDialog(
  props: ServicesWorkspaceProps & { lockedInstanceId?: string },
) {
  const check = props.healthChecks.find(
    (c) => c.id === props.editingHealthCheckId,
  );
  const service = props.services.find((item) => item.id === props.selectedServiceId);
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.setEditingHealthCheckId("");
      }}
    >
      <DialogContent size="lg" className="health-check-dialog">
        <DialogHeader>
          <DialogTitle>
            {check ? "Edit health check" : "Configure health check"}
          </DialogTitle>
          <DialogDescription>
            Define how Alauda monitors this service.
            {service && <span className="block truncate" title={service.name}>{service.displayName || service.name}</span>}
          </DialogDescription>
        </DialogHeader>
        <HealthCheckForm
          inDialog
          key={props.editingHealthCheckId}
          check={check}
          instances={props.instances}
          endpoints={props.endpoints}
          services={props.services}
          deployments={props.deployments}
          serviceId={props.selectedServiceId}
          initialInstanceId={props.healthTargetInstanceId}
          instanceId={props.lockedInstanceId}
          environmentId={props.selectedEnvironmentId}
          onCancel={() => props.setEditingHealthCheckId("")}
          onSaved={async () => {
            props.setEditingHealthCheckId("");
            await props.onHealthSaved();
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
function serviceStatus(service: Service) {
  return (service.healthStatus || "Unknown").toLowerCase();
}
function environmentName(environments: Environment[], id: string) {
  return (
    environments.find((environment) => environment.id === id)?.name ||
    "Unknown environment"
  );
}
function formatKind(value: string) {
  return getEndpointKindCapabilities(value)?.displayName ?? value;
}
