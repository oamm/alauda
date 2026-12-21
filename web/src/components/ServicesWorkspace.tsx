import { InstanceEnvironmentPicker, InstanceEnvironmentTags } from "./InstanceEnvironments";
import { environmentIdsForInstance } from "../lib/instance-environments";
import { ServiceHistory } from "./ServiceHistory";
import type { OperationalWorkspaceProps } from "./OperationalWorkspace";
import { ServiceExplorer, type ServiceExplorerProps } from "./ServiceExplorer";
import { ServiceCockpit } from "./ServiceCockpit";
import type { RelationshipDirection } from "./RelationshipIdentity";
import "./services.css";
import { FormEvent, lazy, Suspense, useEffect, useId, useRef, useState, type CSSProperties } from "react";
import { ServiceHealthView } from "./ServiceHealthView";
import { HealthCheckDialog } from "./HealthCheckForm";
import { EndpointEditor } from "./EndpointEditor";
import { currentState, monitorType, useMonitorData } from "../views/monitor-ui";
import { listHealthProviders, queryHealthChecks, type InstanceEndpointChange, serviceTechnologyMetadataKey, type ServiceCategory, type ServiceTechnology } from "../api";
import { ServiceCategoryIcon } from "./ServiceCategoryIcon";
import { ScrollArea } from "./ui/scroll-area";
import { SelectList } from "./ui/select-list";
import { ServiceCategoryPicker } from "./ServiceCategoryPicker";
import {
  endpointKinds,
  newEndpoint,
  validateEndpoint,
  endpointPath,
  formatEndpointLabel,
  formatEndpointType,
  type EndpointFormValue,
} from "../lib/endpoint-form";
import {
  ArrowLeft,
  Boxes,
  List,
  ArrowUpRight,
  Layers,
  Server,
  Plug,
  Copy,
  Plus,
  Trash2,
  Pencil,
} from "lucide-react";

import {
  AvailabilitySummary,
  Endpoint,
  Environment,
  HealthCheck,
  HealthStateView,
  Service,
  ServiceDeployment,
  ServiceInstance,
} from "../api";
import {
  pluralize,
} from "../utils/format";
import {
  DialogFeedback,
  ActionMenu,
  notify,
  Button,
  Dialog,
  DialogCancel,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Alert,
  EmptyState,
  EntityDetailHeader,
  FormField,
  IconButton,
  Input,
  Section,
  Workspace,
  LoadingState,
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
  ContextualAction,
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

const TopologyView = lazy(() => import("./ServiceTopologyDialog").then(({ ServiceTopologyView }) => ({ default: ServiceTopologyView })));
const RelationshipsPanel = lazy(() => import("./ServiceRelationshipsPanel").then(({ ServiceRelationshipsPanel }) => ({ default: ServiceRelationshipsPanel })));

export const serviceSections = {
  overview: "Overview",
  instances: "Instances",
  relationships: "Relationships",
  topology: "Topology",
  health: "Health",
  incidents: "Incidents",
  events: "Events",
};
export type ServiceSection = keyof typeof serviceSections;

type InstanceEditForm = {
  environmentIds: string[];
  name: string;
  address: string;
  description: string;
  enabled: boolean;
  primary: boolean | null;
};
type RegistrationFormState = InstanceEditForm & { endpoints: EndpointFormValue[] };
type ServiceForm = { name: string; displayName: string; description: string; categoryId: string | undefined; technologyId: string };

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
  healthChecksLoading: boolean;
  healthChecksError?: string;
  healthStates: HealthStateView[];
  operationalProps: Omit<OperationalWorkspaceProps, "view">;
  onVerifyIncident: (id: string) => Promise<void>;
  canResolveIncidents: boolean;
  availability: {
    availability24h?: AvailabilitySummary;
    availability7d?: AvailabilitySummary;
    availability30d?: AvailabilitySummary;
  };
  availabilityState: "loading" | "ready" | "error";
  onRetryAvailability: () => void;
  selectedEnvironmentId: string;
  selectedServiceId: string;
  onSelectService: (id: string) => void;
  serviceHref: (id?: string, section?: ServiceSection) => string;
  catalogReady: boolean;
  catalogError: string;
  onNavigateToService: (id: string) => void;
  canConfigureHealth: boolean;
  refreshVersion: number;
  detailOpen: boolean;
  onBackToServices: () => void;
  explorer: Omit<
    ServiceExplorerProps,
    "id" | "headingRef" | "selectedId" | "onNavigate" | "scrollState"
  >;
  serviceTab: ServiceSection;
  setServiceTab: (value: ServiceSection, direction?: RelationshipDirection) => void;
  relationshipDirection: RelationshipDirection;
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
  savingRegistration: boolean;
  handleRegisterInstance: (event: FormEvent<HTMLFormElement>) => void;
  closeRuntimeDialog: () => void;
  registeredRuntime?: {
    instanceId: string;
    name: string;
    address: string;
    enabled: boolean;
    endpoints: Endpoint[];
  };
  editingInstanceId: string;
  canAssignInstancePrimary: boolean;
  setEditingInstanceId: (value: string) => void;
  instanceEditForm: InstanceEditForm;
  setInstanceEditForm: React.Dispatch<React.SetStateAction<InstanceEditForm>>;
  handleUpdateInstance: (event: FormEvent<HTMLFormElement>, changes?: InstanceEndpointChange[]) => void;
  handleDeleteInstance: (instance: ServiceInstance) => void;
  savingRuntimeEdit: boolean;
  saveRegisteredEndpoint: (instanceId: string, value: EndpointFormValue, id?: string) => Promise<void>;
  onViewInstanceMonitor: (id: string) => void;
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
  const scrollState = useRef({ key: "", top: 0, revealedSelection: "" });
  const [showCatalog, setShowCatalog] = useState(true);
  const detailHeading = useRef<HTMLHeadingElement>(null);
  const catalogToggle = useRef<HTMLButtonElement>(null);
  const priorDetailService = useRef("");
  useEffect(() => {
    const detailService = props.detailOpen ? props.selectedServiceId : "";
    if (detailService && detailService !== priorDetailService.current) {
      detailHeading.current?.focus({ preventScroll: true });
    }
    priorDetailService.current = detailService;
  }, [props.detailOpen, props.selectedServiceId]);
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
    instance.serviceId ? instance.serviceId === selectedService?.id : deploymentIds.has(instance.deploymentId),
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
    if (window.innerWidth < 900) requestAnimationFrame(() => target?.focus());
  }
  const instanceIds = new Set(selectedInstances.map((instance) => instance.id));
  const selectedEndpoints = props.endpoints.filter((endpoint) =>
    instanceIds.has(endpoint.instanceId),
  );
  const selectedHealthChecks = props.healthChecks.filter((check) =>
    instanceIds.has(check.instanceId),
  );
  const status = selectedService ? serviceStatus(selectedService) : "unknown";
  const environmentCount = new Set(
    selectedDeployments.map((deployment) => deployment.environmentId),
  ).size;
  const discoveryEnvironment = props.environments.find(({ id }) => id === props.selectedEnvironmentId)?.key;
  const scopeKey = JSON.stringify([props.selectedServiceId, props.selectedEnvironmentId]);
  const section = props.detailOpen ? props.serviceTab : "overview";

  return (
    <section className="services-workspace-new">
      {!props.detailOpen && props.explorer.canWrite && <ContextualAction
        label="Create service"
        icon={Plus}
        onClick={() => {
          props.setError("");
          props.setShowCreateService(true);
        }}
      />}
      <div
        className="services-layout-new"
        data-detail-open={props.detailOpen}
        data-resizing={resizing || undefined}
        style={
          catalogWidth
            ? ({
                "--service-catalog-width": `${catalogWidth}px`,
              } as CSSProperties)
            : undefined
        }
      >
        {!props.detailOpen && <>
        <Button
          className="service-catalog-toggle"
          ref={catalogToggle}
          variant="secondary"
          aria-expanded={showCatalog}
          aria-controls={catalogId}
          onClick={() => setShowCatalog((visible) => !visible)}
        >
          <List size={16} aria-hidden="true" /> Service catalog
        </Button>
        <div className="service-explorer-slot" data-compact-open={showCatalog}>
        <ServiceExplorer
          {...props.explorer}
          id={catalogId}
          headingRef={listHeading}
          selectedId={props.selectedServiceId}
          scrollState={scrollState.current}
          onNavigate={(id) => {
            props.onSelectService(id);
            if (window.innerWidth < 900) setShowCatalog(false);
            requestAnimationFrame(() =>
              focusOnCompactScreen(detailHeading.current),
            );
          }}
        />
        </div>
        <div
          className="service-resize"
          role="separator"
          aria-label="Resize service list"
          aria-orientation="vertical"
          aria-controls={catalogId}
          aria-valuemin={280}
          aria-valuemax={480}
          aria-valuenow={Math.min(480, Math.max(280, catalogWidth || 320))}
          tabIndex={0}
          onKeyDown={(event) => {
            const current =
              event.currentTarget.previousElementSibling?.getBoundingClientRect()
                .width || 320;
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
                  .width || 320,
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
        </>}
        <Workspace
          className="service-detail-new alauda-entity-details"
          aria-label={props.detailOpen ? "Service details" : "Service summary"}
        >
          {props.detailOpen && (
            <Button
              className="service-back"
              variant="ghost"
              onClick={() => {
                props.onBackToServices();
                requestAnimationFrame(() => {
                  const focus = window.innerWidth < 900 ? catalogToggle.current : listHeading.current;
                  focus?.focus({ preventScroll: true });
                });
              }}
            >
              <ArrowLeft size={16} aria-hidden="true" /> Back to services
            </Button>
          )}
          {selectedService ? (
            <>
              <EntityDetailHeader
                icon={Boxes}
                iconElement={<ServiceCategoryIcon category={selectedService.category} size={20} />}
                title={selectedService.displayName || selectedService.name}
                headingRef={detailHeading}
                status={<HealthStatus variant="badge" status={selectedService.monitoring?.state ?? selectedService.healthStatus} />}
                description={selectedService.description}
                compactDescription
                metadata={<span className="service-cockpit-metadata" role="group" aria-label="Service scope">
                  {selectedService.category?.name && <><span>{selectedService.category.name}</span><span aria-hidden="true">·</span></>}
                  <span><Layers size={14} aria-hidden="true" />{pluralize(environmentCount, "environment")}</span><span aria-hidden="true">·</span>
                  <Button size="sm" variant="link" className="cockpit-meta-link" onClick={() => props.setServiceTab("instances")}><Server size={14} aria-hidden="true" />{pluralize(selectedInstances.length,"instance")}</Button><span aria-hidden="true">·</span>
                  <Button size="sm" variant="link" className="cockpit-meta-link" onClick={() => props.setServiceTab("instances")}><Plug size={14} aria-hidden="true" />{pluralize(selectedEndpoints.length,"endpoint")}</Button>
                </span>}
                actions={
                  <>
                    {!props.detailOpen && (
                      <Button variant="primary" size="sm" onClick={() => props.setServiceTab("overview")}>
                        Open service details <ArrowUpRight size={15} aria-hidden="true" />
                      </Button>
                    )}
                    {props.explorer.canWrite && <IconButton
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
                          technologyId: selectedService.metadata?.[serviceTechnologyMetadataKey] ?? "",
                        });
                      }}
                    >
                      <Pencil size={16} aria-hidden="true" />
                    </IconButton>}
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
                        ...(props.explorer.canWrite ? [{
                          label: "Delete service",
                          onSelect: () =>
                            props.handleDeleteService(selectedService),
                          destructive: true,
                        }] : []),
                      ]}
                    />
                  </>
                }
              />
              {props.detailOpen && (
                <nav className="service-section-nav" aria-label="Service sections">
                  {Object.entries(serviceSections).map(([key, name]) => {
                    const destination = key as ServiceSection;
                    return (
                      <a
                        key={destination}
                        href={props.serviceHref(selectedService.id, destination)}
                        aria-current={section === destination ? "page" : undefined}
                        onClick={(event) => {
                          if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                          event.preventDefault();
                          props.setServiceTab(destination);
                        }}
                      >
                        {name}
                      </a>
                    );
                  })}
                </nav>
              )}
                {section === "topology" ? (
                  <div className="cockpit-topology-tab">
                    <Suspense fallback={<LoadingState label="Loading topology" />}>
                      <TopologyView key={scopeKey} service={selectedService.name} environment={discoveryEnvironment} onNavigate={props.onNavigateToService} endpoints={props.endpoints} />
                    </Suspense>
                  </div>
                ) : (
                  <ScrollArea key={section + scopeKey} className="service-detail-scroll" viewportClassName="service-detail-viewport" tabIndex={0}>
                  <div className="service-section-content">
                {section === "overview" && (
                  <ServiceCockpit
                    key={scopeKey}
                    now={props.explorer.discoveryNow}
                    service={selectedService}
                    environmentKey={discoveryEnvironment}
                    environmentId={props.selectedEnvironmentId}
                    onNavigate={props.onNavigateToService}
                    serviceHref={props.serviceHref}
                    onRelationships={(direction) => props.setServiceTab("relationships", direction)}
                    onTopology={() => props.setServiceTab("topology")}
                    onHealth={() => props.setServiceTab("health")}
                    onEvents={() => props.setServiceTab("events")}
                    onConfigure={props.canConfigureHealth && selectedInstances.length ? () => {
                      setHealthInstanceContext(undefined);
                      props.setHealthTargetInstanceId(selectedInstances[0].id);
                      props.setEditingHealthCheckId("new");
                    } : undefined}
                    availability={props.availability}
                    availabilityState={props.availabilityState}
                    onRetryAvailability={props.onRetryAvailability}
                    refreshVersion={props.refreshVersion}
                    expanded={props.detailOpen}
                    inventory={{ environments: environmentCount, instances: selectedInstances.length, endpoints: selectedEndpoints.length }}
                    onInstances={() => props.setServiceTab("instances")}
                    onIncidents={() => props.setServiceTab("incidents")}
                  />
                )}
                {section === "relationships" && (
                  <Suspense fallback={<LoadingState label="Loading discovery relationships" />}>
                    <RelationshipsPanel
                      key={scopeKey}
                      service={selectedService.name}
                      environment={discoveryEnvironment}
                      insights={selectedService.discoveryInsights}
                      now={props.explorer.discoveryNow}
                      refreshVersion={props.refreshVersion}
                      direction={props.relationshipDirection}
                      onDirection={(direction) => props.setServiceTab("relationships", direction)}
                      onNavigate={props.onNavigateToService}
                    serviceHref={props.serviceHref}
                      onTopology={() => props.setServiceTab("topology")}
                    />
                  </Suspense>
                )}
                {section === "instances" && (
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
                )}
                {section === "health" && (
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
                    checksLoading={props.healthChecksLoading}
                    checksError={props.healthChecksError}
                    states={props.healthStates}
                    instances={selectedInstances}
                    endpoints={selectedEndpoints}
                    availability={props.availability}
                    availabilityState={props.availabilityState}
                    onRetryAvailability={props.onRetryAvailability}
                    error={props.error}
                    saving={props.savingHealthCheck}
                    onInstances={() => props.setServiceTab("instances")}
                    onEdit={props.startEditHealthCheck}
                    onDelete={props.handleDeleteHealthCheck}
                    onRun={props.handleRunHealthCheck}
                    onSaved={props.onHealthSaved}
                    onConfigure={props.canConfigureHealth ? (instance) => {
                      setHealthInstanceContext(undefined);
                      props.onConfigureInstance?.(instance);
                      props.setEditingHealthCheckId("new");
                      props.setHealthTargetInstanceId(instance.id);
                    } : undefined}
                  />
                )}
                {(section === "incidents" || section === "events") && (
                  <ServiceHistory
                    key={scopeKey}
                    section={section}
                    serviceId={selectedService.id}
                    environmentId={props.selectedEnvironmentId}
                    refreshVersion={props.refreshVersion}
                    operationalProps={props.operationalProps}
                    onVerifyIncident={props.onVerifyIncident}
                    canResolveIncidents={props.canResolveIncidents}
                  />
                )}
                  </div>
                </ScrollArea>
                )}
            </>
          ) : props.catalogError ? (
            props.detailOpen ? (
              <Alert tone="danger" title="Unable to load the service catalog">
                <Button variant="link" onClick={props.explorer.onRetry}>Retry</Button>
              </Alert>
            ) : null
          ) : !props.catalogReady ? (
            <LoadingState label="Loading service catalog" />
          ) : props.detailOpen ? (
            <EmptyState
              variant="section"
              title="Service unavailable"
              description="The service may have been removed or may be outside your current access or environment."
            />
          ) : (
            <EmptyState
              variant="section"
              title="Select a service"
              description="Choose a service from the catalog to view its summary."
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
        onClose={() => {
          props.setShowCreateService(false);
          props.setServiceForm({ name: "", displayName: "", description: "", categoryId: undefined, technologyId: "" });
        }}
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
  const selected = props.instances.find(
    (instance) => instance.id === selectedId,
  );
  function closeInstance() {
    props.setEditingInstanceId("");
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
                  <Table
                    className="service-instance-table"
                    aria-label="Instances"
                  >
                    <TableHeader>
                      <TableRow>
                        <TableHead>Instance</TableHead>
                        <TableHead>Address</TableHead>
                        <TableHead>Environments</TableHead>
                        <TableHead numeric>Endpoints</TableHead>
                        <TableHead>Monitoring</TableHead>
                        <TableHead>Status</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {props.instances.map((instance) => {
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
                              {instance.primaryEnvironmentIds?.some((id) => !props.selectedEnvironmentId || id === props.selectedEnvironmentId) && (
                                <div className="text-xs text-[var(--text-muted)]">
                                  Primary instance
                                  {!props.selectedEnvironmentId && <> · {instance.primaryEnvironmentIds.map((id) => props.environments.find((environment) => environment.id === id)?.name ?? id).join(", ")}</>}
                                </div>
                              )}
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
                            <TableCell><InstanceEnvironmentTags ids={environmentIdsForInstance(instance, props.deployments)} environments={props.environments} /></TableCell>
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

function InstanceConfiguration({
  value,
  onChange,
  environments,
  instances,
  instance,
  disabled,
  canAssignPrimary,
}: {
  value: InstanceEditForm;
  onChange: (changes: Partial<InstanceEditForm>) => void;
  environments: Environment[];
  instances: ServiceInstance[];
  instance?: ServiceInstance;
  disabled: boolean;
  canAssignPrimary: boolean;
}) {
  const generalHeading = useId();
  const settingsHeading = useId();
  const primaryHelp = useId();
  const selected = environments.filter(({ id }) =>
    value.environmentIds.includes(id),
  );
  const assigned = selected.filter(({ id }) =>
    instance?.primaryEnvironmentIds?.includes(id),
  );
  const partial =
    value.primary === null &&
    assigned.length > 0 &&
    assigned.length < value.environmentIds.length;
  const checked =
    value.primary ??
    (assigned.length > 0 && assigned.length === value.environmentIds.length);
  const replacements =
    value.primary === true
      ? selected.flatMap(({ id, name }) => {
          const incumbent = instances.find(
            (item) =>
              item.id !== instance?.id &&
              item.primaryEnvironmentIds?.includes(id),
          );
          return incumbent ? [name + " (" + incumbent.name + ")"] : [];
        })
      : [];
  return (
    <div className="instance-config-columns">
      <div className="instance-config-fields" role="group" aria-labelledby={generalHeading}>
        <h3 id={generalHeading}>General information</h3>
        <FormField label="Instance name">
          <Input
            required
            autoFocus
            disabled={disabled}
            value={value.name}
            pattern={
              value.name === instance?.name
                ? undefined
                : "[A-Za-z0-9._\\-]{1,128}"
            }
            title="Use 1 to 128 letters, digits, dots, underscores or hyphens."
            onChange={(event) => onChange({ name: event.target.value })}
          />
        </FormField>
        <FormField label="Address / hostname">
          <Input
            required
            disabled={disabled}
            value={value.address}
            onChange={(event) => onChange({ address: event.target.value })}
          />
        </FormField>
        <InstanceEnvironmentPicker
          environments={environments}
          value={value.environmentIds}
          disabled={disabled}
          onChange={(environmentIds) => onChange({ environmentIds })}
        />
      </div>
      <div className="instance-config-fields" role="group" aria-labelledby={settingsHeading}>
        <h3 id={settingsHeading}>Instance settings</h3>
        <FormField label="Description (optional)">
          <Textarea
            className="instance-config-description"
            disabled={disabled}
            value={value.description}
            onChange={(event) => onChange({ description: event.target.value })}
          />
        </FormField>
        <div className="instance-primary-settings">
          <div className="instance-config-switches">
            {canAssignPrimary && (
              <FormField label="Primary instance">
                <Switch
                  checked={checked}
                  aria-describedby={primaryHelp}
                  disabled={disabled || !value.environmentIds.length}
                  onCheckedChange={(primary) => onChange({ primary })}
                />
              </FormField>
            )}
            <FormField label="Instance enabled">
              <Switch
                checked={value.enabled}
                disabled={disabled}
                onCheckedChange={(enabled) => onChange({ enabled })}
              />
            </FormField>
          </div>
          {canAssignPrimary && (
            <div id={primaryHelp} className="instance-secondary">
              <p>Applies to all selected environments.</p>
              {partial && (
                <p>
                  Partially primary in{" "}
                  {assigned.map(({ name }) => name).join(", ")}.
                </p>
              )}
              {value.primary === true && selected.length > 0 && (
                <p role="status">
                  {replacements.length > 0
                    ? "Replaces the current primary in " +
                      replacements.join(", ") +
                      "."
                    : "Saving replaces any current primary in " +
                      selected.map(({ name }) => name).join(", ") +
                      "."}
                </p>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

type InstanceFormContentProps = React.ComponentProps<
  typeof InstanceConfiguration
> & {
  serviceName: string;
  endpointCount: number;
  dirty: boolean;
  error: string;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  onCancel: () => void;
  children: React.ReactNode;
};

function InstanceFormContent({
  serviceName,
  endpointCount,
  dirty,
  error,
  onSubmit,
  onCancel,
  children,
  ...configuration
}: InstanceFormContentProps) {
  const id = useId();
  const editing = !!configuration.instance;
  return (
    <DialogContent
      className="instance-management-dialog instance-config-dialog"
      dismissDirty={dirty}
      dismissLocked={configuration.disabled}
    >
      <DialogHeader className="instance-management-header">
        <DialogTitle>{editing ? "Edit instance" : "Add instance"}</DialogTitle>
        <DialogDescription className="instance-secondary">
          {serviceName}
        </DialogDescription>
      </DialogHeader>
      <DialogBody className="instance-config-body">
        {error && (
          <DialogFeedback
            title={
              editing
                ? "Unable to save instance"
                : "Unable to register instance"
            }
            message={error}
          />
        )}
        <form id={id} onSubmit={onSubmit}>
          <InstanceConfiguration {...configuration} />
        </form>
        {children}
      </DialogBody>
      <DialogFooter className="instance-management-footer instance-form-footer">
        <span className="instance-secondary">
          {pluralize(configuration.value.environmentIds.length, "environment")}{" "}
          · {pluralize(endpointCount, "endpoint")}
        </span>
        <DialogCancel disabled={configuration.disabled} onClick={onCancel}>
          Cancel
        </DialogCancel>
        <Button
          type="submit"
          form={id}
          variant="primary"
          loading={configuration.disabled}
          disabled={!configuration.value.environmentIds.length}
        >
          {editing ? "Save changes" : "Add instance"}
        </Button>
      </DialogFooter>
    </DialogContent>
  );
}

type EndpointRow = {
  key: string | number;
  endpoint: EndpointFormValue;
  registeredId?: string;
};
type OpenEndpoint = { row?: EndpointRow; trigger: HTMLElement };

function asEndpointForm(endpoint: Endpoint): EndpointFormValue {
  const { name, kind, port, path, primary, enabled } = endpoint;
  return { name, kind, port, path: endpointPath(kind, path), primary, enabled };
}

function nextEndpointRows(
  rows: EndpointRow[],
  row: EndpointRow | undefined,
  value: EndpointFormValue,
) {
  const next = rows.map((item) =>
    item.key === row?.key
      ? { ...item, endpoint: value }
      : value.primary && item.endpoint.primary
        ? { ...item, endpoint: { ...item.endpoint, primary: false } }
        : item,
  );
  if (!row) next.push({ key: crypto.randomUUID(), endpoint: value });
  return next;
}

function InstanceDetails(
  props: InstanceWorkspaceProps & {
    instance: ServiceInstance;
    onClose: () => void;
  },
) {
  const { instance } = props;
  const [tab, setTab] = useState("endpoints");
  const [editor, setEditor] = useState<OpenEndpoint>();
  const [draft, setDraft] = useState<{
    rows: EndpointRow[];
    changes: InstanceEndpointChange[];
    initialPrimaryId?: string;
  }>();
  const initial = useRef<InstanceEditForm>();
  const editing = props.editingInstanceId === instance.id;
  const endpoints = props.endpoints.filter(
    (endpoint) => endpoint.instanceId === instance.id,
  );
  const checks = props.healthChecks.filter(
    (check) => check.instanceId === instance.id,
  );
  const environmentIds = environmentIdsForInstance(instance, props.deployments);
  const registered = endpoints.map((endpoint) => ({
    key: endpoint.id,
    registeredId: endpoint.id,
    endpoint: asEndpointForm(endpoint),
  }));
  const rows = editing && draft ? draft.rows : registered;
  const serviceName = props.service.displayName || props.service.name;
  const dirty =
    editing &&
    (JSON.stringify(props.instanceEditForm) !==
      JSON.stringify(initial.current) ||
      !!draft?.changes.length ||
      !!draft?.rows.some((row) => !row.registeredId) ||
      draft?.rows.find(({ endpoint }) => endpoint.primary)?.registeredId !==
        draft?.initialPrimaryId);

  function editInstance() {
    const values = {
      environmentIds,
      name: instance.name,
      address: instance.address,
      description: instance.description ?? "",
      enabled: instance.enabled,
      primary: null,
    };
    initial.current = values;
    props.setError("");
    props.setInstanceEditForm(values);
    setDraft({
      rows: registered,
      changes: [],
      initialPrimaryId: endpoints.find(({ primary }) => primary)?.id,
    });
    setTab("endpoints");
    props.setEditingInstanceId(instance.id);
  }
  function cancelEdit() {
    setDraft(undefined);
    props.setError("");
    props.setEditingInstanceId("");
  }
  function configureHealth() {
    props.onClose();
    props.setServiceTab("health");
    props.onConfigureInstance?.(instance);
    props.setHealthTargetInstanceId(instance.id);
    props.setEditingHealthCheckId("new");
  }
  function removeEndpoint(row: EndpointRow) {
    const registeredEndpoint = endpoints.find(
      ({ id }) => id === row.registeredId,
    );
    if (
      registeredEndpoint &&
      (!editing ||
        checks.some(({ endpointId }) => endpointId === registeredEndpoint.id))
    ) {
      props.handleDeleteEndpoint(registeredEndpoint);
      return;
    }
    setDraft(
      (current) =>
        current && {
          ...current,
          rows: current.rows.filter(({ key }) => key !== row.key),
          changes: row.registeredId
            ? [...current.changes, { remove: { id: row.registeredId } }]
            : current.changes,
        },
    );
  }
  async function saveEndpoint(value: EndpointFormValue) {
    const row = editor?.row;
    if (!editing) {
      await props.saveRegisteredEndpoint(instance.id, value, row?.registeredId);
      return;
    }
    const { name, kind, port, path, enabled } = value;
    const fields = { name, kind, port, path, enabled };
    setDraft(
      (current) =>
        current && {
          ...current,
          rows: nextEndpointRows(current.rows, row, value),
          changes:
            row?.registeredId &&
            JSON.stringify(row.endpoint) !== JSON.stringify(value)
              ? [
                  ...current.changes,
                  { update: { ...fields, id: row.registeredId } },
                ]
              : current.changes,
        },
    );
  }
  function submitInstance(event: FormEvent<HTMLFormElement>) {
    if (!draft || editor) {
      event.preventDefault();
      return;
    }
    const changes = [...draft.changes];
    const nextPrimary = draft.rows.find(({ endpoint }) => endpoint.primary);
    if (
      nextPrimary?.registeredId &&
      nextPrimary.registeredId !== draft.initialPrimaryId
    ) {
      changes.push({ update: { id: nextPrimary.registeredId, primary: true } });
    }
    if (
      !nextPrimary &&
      draft.initialPrimaryId &&
      draft.rows.some(
        ({ registeredId }) => registeredId === draft.initialPrimaryId,
      )
    ) {
      changes.push({ update: { id: draft.initialPrimaryId, primary: false } });
    }
    for (const row of draft.rows) {
      if (!row.registeredId) changes.push({ create: row.endpoint });
    }
    props.handleUpdateInstance(event, changes);
  }

  const endpointTable = (
    <InstanceEndpoints
      title={editing ? "Endpoints" : "Connection endpoints"}
      rows={rows}
      canWrite={props.explorer.canWrite}
      busy={props.savingRuntimeEdit}
      onAdd={(trigger) => setEditor({ trigger })}
      onEdit={(row, trigger) => setEditor({ row, trigger })}
      onRemove={removeEndpoint}
    />
  );
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) editing ? cancelEdit() : props.onClose();
        }}
      >
        {editing ? (
          <InstanceFormContent
            serviceName={serviceName}
            endpointCount={rows.length}
            dirty={dirty}
            error={props.error}
            value={props.instanceEditForm}
            onChange={(changes) =>
              props.setInstanceEditForm((current) => ({
                ...current,
                ...changes,
              }))
            }
            environments={props.environments}
            instances={props.instances}
            instance={instance}
            disabled={props.savingRuntimeEdit}
            canAssignPrimary={props.canAssignInstancePrimary}
            onSubmit={submitInstance}
            onCancel={cancelEdit}
          >
            {endpointTable}
          </InstanceFormContent>
        ) : (
          <DialogContent className="instance-management-dialog instance-details-dialog">
            <InstanceIdentityHeader
              instance={instance}
              service={props.service}
              canWrite={props.explorer.canWrite}
              onEdit={editInstance}
              onRemove={() => props.handleDeleteInstance(instance)}
            />
            <DialogBody className="instance-details-body">
              <InstanceMetadata
                instance={instance}
                environmentIds={environmentIds}
                environments={props.environments}
                count={checks.length}
                monitoringStatus={props.healthChecksLoading ? "Loading" : props.healthChecksError ? "Unavailable" : undefined}
                onMonitoring={() => setTab("monitoring")}
              />
              <Tabs value={tab} onValueChange={setTab}>
                <TabsList
                  aria-label="Instance sections"
                  className="instance-details-tabs"
                >
                  <TabsTrigger value="endpoints">Endpoints</TabsTrigger>
                  <TabsTrigger value="monitoring">Monitoring</TabsTrigger>
                </TabsList>
                <TabsContent
                  value="endpoints"
                  className="instance-details-panel"
                >
                  {endpointTable}
                </TabsContent>
                {tab === "monitoring" && (
                  <TabsContent
                    value="monitoring"
                    className="instance-details-panel"
                  >
                    <InstanceMonitoring
                      instanceId={instance.id}
                      checks={checks}
                      checksLoading={props.healthChecksLoading}
                      checksError={props.healthChecksError}
                      revision={props.refreshVersion}
                      onCreate={
                        props.canConfigureHealth ? configureHealth : undefined
                      }
                      onView={(id) => {
                        props.onClose();
                        props.onViewInstanceMonitor(id);
                      }}
                      onViewService={() => {
                        props.onClose();
                        props.setServiceTab("health");
                      }}
                    />
                  </TabsContent>
                )}
              </Tabs>
            </DialogBody>
            <DialogFooter className="instance-management-footer">
              <Button onClick={props.onClose}>Done</Button>
            </DialogFooter>
          </DialogContent>
        )}
      </Dialog>
      {editor && (
        <EndpointDialog
          editor={editor}
          rows={rows}
          serviceName={serviceName}
          instanceName={editing ? props.instanceEditForm.name : instance.name}
          defaultPort={
            rows.find(({ endpoint }) => endpoint.primary)?.endpoint.port ??
            rows[0]?.endpoint.port
          }
          onSave={saveEndpoint}
          onClose={() => setEditor(undefined)}
        />
      )}
    </>
  );
}

function InstanceIdentityHeader({
  instance,
  service,
  canWrite,
  onEdit,
  onRemove,
}: {
  instance: ServiceInstance;
  service: Service;
  canWrite: boolean;
  onEdit: () => void;
  onRemove: () => void;
}) {
  return (
    <DialogHeader className="instance-management-header instance-identity-header">
      <div className="instance-identity">
        <ServiceCategoryIcon category={service.category} size={32} />
        <div className="min-w-0">
          <div className="instance-identity-title">
            <DialogTitle>{instance.name}</DialogTitle>
            <StatusIndicator
              domain="configuration"
              variant="badge"
              status={instance.enabled ? "enabled" : "disabled"}
            />
          </div>
          <DialogDescription className="instance-secondary">
            {instance.address}
          </DialogDescription>
        </div>
      </div>
      {canWrite && (
        <div className="instance-identity-actions">
          <Button variant="secondary" onClick={onEdit}>
            <Pencil size={16} aria-hidden="true" /> Edit instance
          </Button>
          <ActionMenu
            label="Instance actions"
            items={[
              {
                label: "Remove instance",
                icon: Trash2,
                destructive: true,
                onSelect: onRemove,
              },
            ]}
          />
        </div>
      )}
    </DialogHeader>
  );
}

function InstanceMetadata({
  instance,
  environmentIds,
  environments,
  count,
  monitoringStatus,
  onMonitoring,
}: {
  instance: ServiceInstance;
  environmentIds: string[];
  environments: Environment[];
  count: number;
  monitoringStatus?: string;
  onMonitoring: () => void;
}) {
  const primaryIds = environmentIds.filter((id) =>
    instance.primaryEnvironmentIds?.includes(id),
  );
  const primary =
    primaryIds.length === 0
      ? "Not assigned"
      : primaryIds.length === environmentIds.length
        ? "All environments"
        : primaryIds
            .map(
              (id) =>
                environments.find((environment) => environment.id === id)
                  ?.name ?? id,
            )
            .join(", ");
  return (
    <div className="instance-metadata">
      <dl className="instance-metadata-grid">
        <div>
          <dt className="instance-secondary">Environments</dt>
          <dd>
            <InstanceEnvironmentTags
              ids={environmentIds}
              environments={environments}
              expanded
            />
          </dd>
        </div>
        <div>
          <dt className="instance-secondary">Primary assignment</dt>
          <dd>{primary}</dd>
        </div>
        <div>
          <dt className="instance-secondary">Monitoring</dt>
          <dd>
            {monitoringStatus ?? (count ? (
              <Button variant="link" size="sm" onClick={onMonitoring}>
                {pluralize(count, "health check")}
              </Button>
            ) : (
              "Not configured"
            ))}
          </dd>
        </div>
      </dl>
      {instance.description && (
        <p className="instance-secondary">{instance.description}</p>
      )}
    </div>
  );
}

function InstanceMonitoring({
  instanceId,
  checks,
  checksLoading,
  checksError,
  revision,
  onCreate,
  onView,
  onViewService,
}: {
  instanceId: string;
  checks: HealthCheck[];
  checksLoading: boolean;
  checksError?: string;
  revision: number;
  onCreate?: () => void;
  onView: (id: string) => void;
  onViewService: () => void;
}) {
  const monitors = useMonitorData(
    checks.length ? instanceId : "",
    (signal) =>
      queryHealthChecks(
        new URLSearchParams({ instanceId, pageSize: "100" }),
        signal,
      ),
    revision,
  );
  const records = new Map(monitors.data?.items.map((item) => [item.id, item]));
  return (
    <Section
      title="Monitoring"
      divider={false}
      className="instance-operational-section"
      action={
        checksLoading || checksError ? undefined : checks.length ? (
          <Button onClick={onViewService}>View service health</Button>
        ) : (
          onCreate && (
            <Button onClick={onCreate}>
              <Plus size={16} aria-hidden="true" /> Create health check
            </Button>
          )
        )
      }
    >
      {monitors.error && (
        <Alert title="Monitor status unavailable" tone="danger">
          {monitors.error}
        </Alert>
      )}
      {checksLoading ? <LoadingState label="Loading instance monitors" /> : checksError ?
        <Alert title="Instance monitors unavailable" tone="danger">{checksError}</Alert> : checks.length ? (
        <Table
          aria-label="Instance monitors"
          className="instance-monitor-table"
        >
          <TableHeader>
            <TableRow>
              <TableHead>Monitor</TableHead>
              <TableHead>Type</TableHead>
              <TableHead>Configuration</TableHead>
              <TableHead>Operational status</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {checks.map((check) => {
              const record = records.get(check.id);
              return (
                <TableRow key={check.id}>
                  <TableCell>
                    <Button
                      variant="link"
                      size="sm"
                      onClick={() => onView(check.id)}
                    >
                      {check.name}
                    </Button>
                  </TableCell>
                  <TableCell>{monitorType(check.type)}</TableCell>
                  <TableCell>
                    <StatusIndicator
                      domain="configuration"
                      status={check.enabled ? "enabled" : "disabled"}
                    />
                  </TableCell>
                  <TableCell>
                    {check.enabled ? (
                      <HealthStatus
                        status={record ? currentState(record) : "unknown"}
                      />
                    ) : (
                      "—"
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      ) : (
        <p className="instance-empty">No monitoring configured</p>
      )}
    </Section>
  );
}

function InstanceEndpoints({
  title,
  rows,
  canWrite,
  busy,
  onAdd,
  onEdit,
  onRemove,
}: {
  title: string;
  rows: EndpointRow[];
  canWrite: boolean;
  busy: boolean;
  onAdd: (trigger: HTMLElement) => void;
  onEdit: (row: EndpointRow, trigger: HTMLElement) => void;
  onRemove: (row: EndpointRow) => void;
}) {
  return (
    <Section
      title={title}
      divider={false}
      className="instance-operational-section"
      action={
        canWrite && (
          <Button
            disabled={busy}
            onClick={(event) => onAdd(event.currentTarget)}
          >
            <Plus size={16} aria-hidden="true" /> Add endpoint
          </Button>
        )
      }
    >
      {rows.length ? (
        <Table
          aria-label="Instance endpoints"
          className="instance-endpoint-table"
        >
          <colgroup>
            <col />
            <col />
            <col />
            <col />
            <col />
            {canWrite && <col />}
          </colgroup>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Type</TableHead>
              <TableHead>Port</TableHead>
              <TableHead>Path</TableHead>
              <TableHead>Status</TableHead>
              {canWrite && <TableHead>Actions</TableHead>}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.key}>
                <TableCell>
                  <div className="font-medium">{row.endpoint.name}</div>
                  {row.endpoint.primary && (
                    <div className="instance-secondary">Primary endpoint</div>
                  )}
                </TableCell>
                <TableCell>{formatEndpointType(row.endpoint.kind)}</TableCell>
                <TableCell>{row.endpoint.port}</TableCell>
                <TableCell>
                  {endpointPath(row.endpoint.kind, row.endpoint.path) || "—"}
                </TableCell>
                <TableCell>
                  <StatusIndicator
                    domain="configuration"
                    status={row.endpoint.enabled ? "enabled" : "disabled"}
                  />
                </TableCell>
                {canWrite && (
                  <TableCell>
                    <div className="instance-endpoint-row-actions">
                      <IconButton
                        label={"Edit endpoint " + row.endpoint.name}
                        variant="ghost"
                        disabled={busy}
                        onClick={(event) => onEdit(row, event.currentTarget)}
                      >
                        <Pencil size={14} />
                      </IconButton>
                      <IconButton
                        label={"Remove endpoint " + row.endpoint.name}
                        variant="ghost"
                        disabled={busy}
                        onClick={() => onRemove(row)}
                      >
                        <Trash2 size={14} />
                      </IconButton>
                    </div>
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      ) : (
        <p className="instance-empty">No endpoints yet</p>
      )}
    </Section>
  );
}

function EndpointDialog({
  editor,
  rows,
  serviceName,
  instanceName,
  defaultPort,
  primaryLocked,
  registering,
  onSave,
  onClose,
}: {
  editor: OpenEndpoint;
  rows: EndpointRow[];
  serviceName: string;
  instanceName: string;
  defaultPort?: number;
  primaryLocked?: boolean;
  registering?: boolean;
  onSave: (value: EndpointFormValue) => void | Promise<void>;
  onClose: () => void;
}) {
  const existingNames = rows
    .filter(({ key }) => key !== editor.row?.key)
    .map(({ endpoint }) => endpoint.name);
  const [value, setValue] = useState(
    () =>
      editor.row?.endpoint ??
      newEndpoint(existingNames, { port: defaultPort ?? 8080 }),
  );
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const id = useId();
  const form = useRef<HTMLFormElement>(null);
  const editing = !!editor.row;
  const savedNameError =
    error.startsWith("An endpoint named") &&
    error.includes('"' + value.name.trim() + '"')
      ? error
      : undefined;
  const registrationNameError =
    registering &&
    value.name.trim() &&
    !/^[A-Za-z0-9._-]{1,128}$/.test(value.name.trim())
      ? "Use 1 to 128 letters, digits, dots, underscores or hyphens."
      : undefined;
  const nameError = savedNameError || registrationNameError;
  const invalid =
    !!registrationNameError ||
    Object.keys(validateEndpoint(value, existingNames)).length > 0;
  useEffect(() => {
    if (savedNameError)
      form.current
        ?.querySelector<HTMLElement>('[aria-invalid="true"]')
        ?.focus();
  }, [savedNameError]);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (invalid || saving) return;
    setSaving(true);
    setError("");
    try {
      await onSave({ ...value, name: value.name.trim() });
      onClose();
    } catch (failure) {
      setError(
        failure instanceof Error ? failure.message : "Unable to save endpoint.",
      );
      setSaving(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        className="instance-management-dialog instance-endpoint-dialog"
        overlayClassName="instance-endpoint-overlay"
        dismissDirty={false}
        dismissLocked={saving}
        onKeyDownCapture={(event) => {
          if (event.key !== "Escape") return;
          event.preventDefault();
          event.stopPropagation();
          if (!saving) onClose();
        }}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          form.current
            ?.querySelector<HTMLInputElement>("input")
            ?.focus({ preventScroll: true });
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          editor.trigger.focus({ preventScroll: true });
        }}
      >
        <DialogHeader className="instance-management-header">
          <DialogTitle>
            {editing ? "Edit endpoint" : "Add endpoint"}
          </DialogTitle>
          <DialogDescription className="instance-secondary">
            {instanceName.trim()
              ? serviceName + " / " + instanceName.trim()
              : serviceName}
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
          <form
            ref={form}
            id={id}
            onSubmit={submit}
            className="instance-endpoint-form"
          >
            {error && !nameError && (
              <Alert title="Unable to save endpoint" tone="danger">
                {error}
              </Alert>
            )}
            <EndpointEditor
              value={value}
              onChange={(next) => {
                setValue(next);
                setError("");
              }}
              existingNames={existingNames}
              errors={nameError ? { name: nameError } : undefined}
              primaryLocked={primaryLocked}
              disabled={saving}
            />
          </form>
        </DialogBody>
        <DialogFooter className="instance-management-footer">
          <Button disabled={saving} onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="primary"
            form={id}
            loading={saving}
            disabled={invalid}
          >
            {editing ? "Save changes" : "Add endpoint"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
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
  const [technologies, setTechnologies] = useState<ServiceTechnology[]>([]);
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    listHealthProviders(controller.signal).then(({technologies}) => {
      if (!controller.signal.aborted) setTechnologies(technologies ?? []);
    }).catch(() => {
      if (!controller.signal.aborted) setTechnologies([]);
    });
    return () => controller.abort();
  }, [open]);
  const technologyGroups = [...new Set(technologies.map(({category}) => category))].map((category) => ({
    label: category,
    options: technologies.filter((item) => item.category === category).map(({id, name}) => ({value: id, label: name})),
  }));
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
            {error ? <DialogFeedback title="Unable to save service" message={error} /> : null}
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
              {technologies.length > 0 && <FormField label="Technology">
                <SelectList value={form.technologyId || "none"} disabled={saving} searchLabel="Search technologies"
                  placeholder={form.technologyId || "Unspecified"} options={[{value: "none", label: "Unspecified"}]}
                  groups={technologyGroups} onChange={(technologyId) => setForm((value) => ({...value, technologyId: technologyId === "none" ? "" : technologyId}))} />
              </FormField>}
              {categories?.length ? <ServiceCategoryPicker categories={categories}
                value={form.categoryId ?? categories.find(({key})=>key==="uncategorized")?.id ?? ""}
                onChange={(categoryId)=>setForm((value)=>({...value,categoryId}))} disabled={saving} />
                : categoriesError ? <p role="status" className="service-category-muted">Categories are unavailable. Existing category settings will be preserved.</p> : null}
            </div>
          </DialogBody>
          <DialogFooter>
            <DialogCancel onClick={onClose} type="button" variant="ghost">
              Cancel
            </DialogCancel>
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
  const [editor, setEditor] = useState<OpenEndpoint>();
  const endpoints = props.registrationForm.endpoints;
  const rows = endpoints.map((endpoint, key) => ({ key, endpoint }));
  const serviceName = props.service.displayName || props.service.name;
  const initial = useRef(JSON.stringify(props.registrationForm));
  const technologyId = props.service.metadata?.[serviceTechnologyMetadataKey];
  const endpointTouched = useRef(false);
  const setDraft = props.setRegistrationForm;
  useEffect(() => {
    if (!technologyId) return;
    const controller = new AbortController();
    void listHealthProviders(controller.signal)
      .then(({ technologies }) => {
        const technology = technologies?.find(({ id }) => id === technologyId);
        const port = technology?.suggestedPorts?.[0];
        if (!port || controller.signal.aborted) return;
        const provider = technology.providers?.find((id) =>
          endpointKinds.some(([kind]) => kind === id.toUpperCase()),
        );
        const kind = provider?.toUpperCase() ?? "TCP";
        setDraft((current) => {
          if (endpointTouched.current || current.endpoints.length !== 1)
            return current;
          const next = {
            ...current,
            endpoints: [
              {
                ...current.endpoints[0],
                kind,
                port,
                path: endpointPath(kind, current.endpoints[0].path),
              },
            ],
          };
          if (JSON.stringify(current) === initial.current)
            initial.current = JSON.stringify(next);
          return next;
        });
      })
      .catch(() => {});
    return () => controller.abort();
  }, [technologyId, setDraft]);
  function openEndpoint(trigger: HTMLElement, row?: EndpointRow) {
    endpointTouched.current = true;
    setEditor({ trigger, row });
  }
  function saveEndpoint(value: EndpointFormValue) {
    setDraft((current) => ({
      ...current,
      endpoints: nextEndpointRows(
        current.endpoints.map((endpoint, key) => ({ key, endpoint })),
        editor?.row,
        value,
      ).map(({ endpoint }) => endpoint),
    }));
  }
  function removeEndpoint(row: EndpointRow) {
    endpointTouched.current = true;
    setDraft((current) => {
      const next = current.endpoints.filter((_, index) => index !== row.key);
      return {
        ...current,
        endpoints: next.length === 1 ? [{ ...next[0], primary: true }] : next,
      };
    });
  }
  return (
    <>
      <Dialog
        open={props.showAddRuntime}
        onOpenChange={(open) => {
          if (!open) props.closeRuntimeDialog();
        }}
      >
        <InstanceFormContent
          serviceName={serviceName}
          endpointCount={endpoints.length}
          dirty={JSON.stringify(props.registrationForm) !== initial.current}
          error={props.error}
          value={props.registrationForm}
          onChange={(changes) =>
            setDraft((current) => ({ ...current, ...changes }))
          }
          environments={props.environments}
          instances={props.instances.filter(
            (instance) =>
              instance.serviceId === props.service.id ||
              props.deployments.some(
                ({ id, serviceId }) =>
                  serviceId === props.service.id &&
                  id === instance.deploymentId,
              ),
          )}
          disabled={props.savingRegistration}
          canAssignPrimary={props.canAssignInstancePrimary}
          onSubmit={props.handleRegisterInstance}
          onCancel={props.closeRuntimeDialog}
        >
          <InstanceEndpoints
            title="Endpoints"
            rows={rows}
            canWrite
            busy={props.savingRegistration}
            onAdd={openEndpoint}
            onEdit={(row, trigger) => openEndpoint(trigger, row)}
            onRemove={removeEndpoint}
          />
        </InstanceFormContent>
      </Dialog>
      {editor && (
        <EndpointDialog
          editor={editor}
          rows={rows}
          serviceName={serviceName}
          instanceName={props.registrationForm.name}
          registering
          primaryLocked={!!editor.row && rows.length === 1}
          onSave={saveEndpoint}
          onClose={() => setEditor(undefined)}
        />
      )}
    </>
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
    enabled: runtime.enabled,
  };
  if (configuring) {
    return (
      <HealthCheckDialog
        instances={[instance]}
        endpoints={runtime.endpoints}
        services={[props.service]}
        serviceId={props.service.id}
        instanceId={instance.id}
        endpointId={runtime.endpoints.find((e) => e.primary)?.id || runtime.endpoints[0]?.id}
        onCancel={() => setConfiguring(false)}
        onSaved={async () => {
          setConfigured(true);
          setConfiguring(false);
          await props.onHealthSaved();
        }}
      />
    );
  }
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
            <div className="grid gap-2">
              <strong>Endpoints</strong>
              {runtime.endpoints.map((e) => (
                <span key={e.id}>
                  {formatEndpointLabel(e)}
                </span>
              ))}
              <p role="status">
                {configured
                  ? "Health monitoring configured."
                  : "Health monitoring is not configured."}
              </p>
            </div>
        </DialogBody>
          <DialogFooter>
            {!configured ? (
              <Button onClick={() => setConfiguring(true)}>
                <Plus size={16} aria-hidden="true" />
                Create health check
              </Button>
            ) : null}
            <Button variant="primary" onClick={props.closeRuntimeDialog}>
              Done
            </Button>
          </DialogFooter>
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
  return (
        <HealthCheckDialog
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
  );
}
function serviceStatus(service: Service) {
  return (service.healthStatus || "Unknown").toLowerCase();
}
