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
import { listHealthProviders, serviceTechnologyMetadataKey, type ServiceCategory, type ServiceTechnology } from "../api";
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
  DefinitionList,
  Inline,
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
  handleUpdateInstance: (event: FormEvent<HTMLFormElement>) => void;
  handleDeleteInstance: (instance: ServiceInstance) => void;
  savingRuntimeEdit: boolean;
  editingEndpointId: string;
  addingEndpointInstanceId: string;
  startAddEndpoint: (instance: ServiceInstance) => void;
  startEditEndpoint: (endpoint: Endpoint) => void;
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

function InstanceConfiguration({ value, onChange, environments, instances, instance, disabled, canAssignPrimary }: {
  value: InstanceEditForm;
  onChange: (changes: Partial<InstanceEditForm>) => void;
  environments: Environment[];
  instances: ServiceInstance[];
  instance?: ServiceInstance;
  disabled: boolean;
  canAssignPrimary: boolean;
}) {
  const selected = environments.filter(({ id }) => value.environmentIds.includes(id));
  const existing = value.environmentIds.filter((id) => instance?.primaryEnvironmentIds?.includes(id));
  const partial = value.primary === null && existing.length > 0 && existing.length < value.environmentIds.length;
  const checked = value.primary ?? (existing.length > 0 && existing.length === value.environmentIds.length);
  const selectedNames = selected.map(({ name }) => name).join(", ");
  const replacements = selected.flatMap(({ id, name }) => {
    const incumbent = instances.find((item) => item.id !== instance?.id && item.primaryEnvironmentIds?.includes(id));
    return incumbent ? [name + " (" + incumbent.name + ")"] : [];
  });
  return (
    <div className="instance-config-columns">
      <div className="instance-config-fields">
        <h3 className="font-medium">General information</h3>
        <FormField label="Instance name">
          <Input required autoFocus disabled={disabled} value={value.name}
            pattern={value.name === instance?.name ? undefined : "[A-Za-z0-9._\\-]{1,128}"}
            title="Use 1 to 128 letters, digits, dots, underscores or hyphens."
            onChange={(event) => onChange({ name: event.target.value })} />
        </FormField>
        <FormField label="Address / hostname">
          <Input required disabled={disabled} value={value.address}
            onChange={(event) => onChange({ address: event.target.value })} />
        </FormField>
      </div>
      <div className="instance-config-fields">
        <h3 className="font-medium">Instance settings</h3>
        <FormField label="Description" hint="Optional">
          <Textarea rows={2} disabled={disabled} value={value.description}
            onChange={(event) => onChange({ description: event.target.value })} />
        </FormField>
        <InstanceEnvironmentPicker environments={environments} value={value.environmentIds}
          disabled={disabled} onChange={(environmentIds) => onChange({ environmentIds })} />
        <div className="instance-config-switches">
          {canAssignPrimary && (
            <FormField label="Primary instance" hint={partial
              ? "Partially primary in " + selected.filter(({ id }) => existing.includes(id)).map(({ name }) => name).join(", ") + ". Changing the switch applies to all selected environments."
              : "Applies to all selected environments on save."}>
              <Switch checked={checked} disabled={disabled || !value.environmentIds.length}
                onCheckedChange={(primary) => onChange({ primary })} />
            </FormField>
          )}
          <FormField label="Instance enabled">
            <Switch checked={value.enabled} disabled={disabled}
              onCheckedChange={(enabled) => onChange({ enabled })} />
          </FormField>
        </div>
        {value.primary !== null && selected.length > 0 && (
          <p className="text-sm text-[var(--text-muted)]" role="status">
            {value.primary
              ? "Saving replaces any current primary in " + selectedNames + "." +
                (replacements.length > 0 ? " Current assignments: " + replacements.join(", ") + "." : "")
              : "Saving clears this instance's primary assignments in " + selectedNames + "."}
          </p>
        )}
      </div>
    </div>
  );
}

function InstanceDetails(props: InstanceWorkspaceProps & { instance: ServiceInstance; onClose: () => void }) {
  const [tab, setTab] = useState("endpoints");
  const initialInstance = useRef("");
  const endpointTrigger = useRef<HTMLElement | null>(null);
  const [initialEndpoint, setInitialEndpoint] = useState({ key: "", value: "" });
  const instance = props.instance;
  const endpoints = props.endpoints.filter((endpoint) => endpoint.instanceId === instance.id);
  const checks = props.healthChecks.filter((check) => check.instanceId === instance.id);
  const environmentIds = environmentIdsForInstance(instance, props.deployments);
  const editing = props.editingInstanceId === instance.id;
  const addingEndpoint = props.addingEndpointInstanceId === instance.id;
  const endpointKey = addingEndpoint ? "new" : endpoints.find(({ id }) => id === props.editingEndpointId)?.id ?? "";
  const endpointValue = JSON.stringify(props.endpointEditForm);
  useEffect(() => {
    if (initialEndpoint.key !== endpointKey) setInitialEndpoint({ key: endpointKey, value: endpointValue });
    if (!endpointKey && endpointTrigger.current) {
      endpointTrigger.current.focus();
      endpointTrigger.current = null;
    }
  }, [endpointKey, endpointValue, initialEndpoint.key]);
  const instanceDirty = editing && JSON.stringify(props.instanceEditForm) !== initialInstance.current;
  const endpointDirty = !!endpointKey && initialEndpoint.key === endpointKey && initialEndpoint.value !== endpointValue;

  function closeEditor() {
    props.setEditingEndpointId("");
    props.setAddingEndpointInstanceId("");
    props.setError("");
  }
  function editInstance() {
    props.setError("");
    const initial: InstanceEditForm = {
      environmentIds,
      name: instance.name,
      address: instance.address,
      description: instance.description ?? "",
      enabled: instance.enabled,
      primary: null,
    };
    initialInstance.current = JSON.stringify(initial);
    props.setInstanceEditForm(initial);
    props.setEditingInstanceId(instance.id);
    setTab("endpoints");
  }
  function configureHealth() {
    props.onClose();
    props.setServiceTab("health");
    props.onConfigureInstance?.(instance);
    props.setHealthTargetInstanceId(instance.id);
    props.setEditingHealthCheckId("new");
  }
  return (
    <Dialog open onOpenChange={(open) => { if (!open) props.onClose(); }}>
      <DialogContent className="instance-config-dialog" dismissDirty={instanceDirty || endpointDirty}
        dismissLocked={props.savingRuntimeEdit} onEscapeKeyDown={(event) => {
          if (endpointKey) {
            event.preventDefault();
            closeEditor();
          }
        }}>
        <DialogHeader>
          <DialogTitle>{editing ? "Edit instance" : instance.name}</DialogTitle>
          <DialogDescription>{editing ? instance.name : instance.address}</DialogDescription>
          {!editing && props.explorer.canWrite && (
            <div className="instance-config-actions">
              <Button size="sm" variant="ghost" onClick={editInstance} disabled={!!endpointKey}>Edit instance</Button>
              <ActionMenu label="Instance actions" items={[{
                label: "Remove instance", icon: Trash2, destructive: true,
                disabled: props.savingRuntimeEdit || !!endpointKey, onSelect: () => props.handleDeleteInstance(instance),
              }]} />
            </div>
          )}
        </DialogHeader>
        <DialogBody className="instance-config-body">
          {props.error && !endpointKey && <DialogFeedback title="Instance operation failed" message={props.error} />}
          {editing ? (
            <form id="edit-service-instance" onSubmit={(event) => {
              if (endpointKey) event.preventDefault();
              else props.handleUpdateInstance(event);
            }}>
              <InstanceConfiguration value={props.instanceEditForm}
                onChange={(changes) => props.setInstanceEditForm((current) => ({ ...current, ...changes }))}
                environments={props.environments} instances={props.instances} instance={instance}
                disabled={props.savingRuntimeEdit} canAssignPrimary={props.canAssignInstancePrimary} />
            </form>
          ) : (
            <div className="instance-config-columns">
              <div>{instance.description}</div>
              <DefinitionList>
                <dt>Environments</dt>
                <dd><InstanceEnvironmentTags ids={environmentIds} environments={props.environments} expanded /></dd>
                <dt>Status</dt>
                <dd><StatusIndicator domain="configuration" status={instance.enabled ? "enabled" : "disabled"} /></dd>
              </DefinitionList>
            </div>
          )}
          <Tabs value={tab} onValueChange={(value) => { if (!endpointKey) setTab(value); }}>
            <TabsList aria-label="Instance sections">
              <TabsTrigger value="endpoints">Endpoints</TabsTrigger>
              <TabsTrigger value="monitoring" aria-disabled={!!endpointKey}>Monitoring</TabsTrigger>
            </TabsList>
            <TabsContent value="endpoints">
              <InstanceEndpoints rows={endpoints.map((endpoint) => ({ key: endpoint.id, endpoint }))}
                canWrite={props.explorer.canWrite} busy={!!endpointKey || props.savingRuntimeEdit}
                onAdd={(trigger) => {
                  endpointTrigger.current = trigger;
                  props.setError("");
                  props.startAddEndpoint(instance);
                }}
                onEdit={(index, trigger) => {
                  endpointTrigger.current = trigger;
                  props.startEditEndpoint(endpoints[index]);
                }}
                onRemove={(index) => props.handleDeleteEndpoint(endpoints[index])}>
                {endpointKey && (
                  <EndpointInlineEditor title={addingEndpoint ? "Add endpoint" : "Edit endpoint"}
                    value={props.endpointEditForm} onChange={(value) => {
                      props.setEndpointEditForm(value);
                      if (props.error) props.setError("");
                    }}
                    existingNames={endpoints.filter(({ id }) => id !== endpointKey).map(({ name }) => name)}
                    error={props.error} saving={props.savingRuntimeEdit} persistsImmediately={editing}
                    onSubmit={props.handleUpdateEndpoint} onCancel={closeEditor} />
                )}
              </InstanceEndpoints>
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
                    <DialogCancel
                      size="sm"
                      variant="link"
                      onClick={() => {
                        props.onClose();
                        props.setServiceTab("health");
                      }}
                    >
                      View service health
                    </DialogCancel>
                  </>
                ) : (
                  <EmptyState
                    variant="section"
                    title="No monitoring configured"
                    description="Create a health check to monitor this instance."
                    action={
                      <DialogCancel size="sm" onClick={configureHealth}>
                        <Plus size={16} aria-hidden="true" />
                        Create health check
                      </DialogCancel>
                    }
                  />
                )}
              </Section>
            </TabsContent>
          </Tabs>
        </DialogBody>
        <DialogFooter>
          {editing ? (
            <>
              <DialogCancel type="button" variant="ghost" disabled={props.savingRuntimeEdit} onClick={() => {
                closeEditor();
                props.setEditingInstanceId("");
              }}>Cancel</DialogCancel>
              <Button type="submit" form="edit-service-instance" variant="primary" loading={props.savingRuntimeEdit}
                disabled={!!endpointKey || !props.instanceEditForm.environmentIds.length}>Save changes</Button>
            </>
          ) : (
            <DialogCancel type="button" disabled={props.savingRuntimeEdit} onClick={props.onClose}>Done</DialogCancel>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function InstanceEndpoints({ rows, canWrite, busy, onAdd, onEdit, onRemove, children }: {
  rows: { key: string | number; endpoint: Pick<EndpointFormValue, "name" | "kind" | "port" | "path" | "primary" | "enabled"> }[];
  canWrite: boolean;
  busy: boolean;
  onAdd: (trigger: HTMLElement) => void;
  onEdit: (index: number, trigger: HTMLElement) => void;
  onRemove: (index: number) => void;
  children?: React.ReactNode;
}) {
  return (
    <Section title="Endpoints" divider={false} action={canWrite && (
      <Button type="button" size="sm" disabled={busy} onClick={(event) => onAdd(event.currentTarget)}>
        <Plus size={16} aria-hidden="true" /> Add endpoint
      </Button>
    )}>
      {rows.length > 0 ? (
        <Table aria-label="Instance endpoints">
          <TableHeader><TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Type</TableHead>
            <TableHead>Port</TableHead>
            <TableHead>Path</TableHead>
            <TableHead>Status</TableHead>
            {canWrite && <TableHead>Actions</TableHead>}
          </TableRow></TableHeader>
          <TableBody>
            {rows.map(({ key, endpoint }, index) => (
              <TableRow key={key}>
                <TableCell>
                  <div className="font-medium">{endpoint.name}</div>
                  {endpoint.primary && <div className="text-xs text-[var(--text-muted)]">Primary endpoint</div>}
                </TableCell>
                <TableCell>{formatEndpointType(endpoint.kind)}</TableCell>
                <TableCell>:{endpoint.port}</TableCell>
                <TableCell>{endpointPath(endpoint.kind, endpoint.path) || "-"}</TableCell>
                <TableCell><StatusIndicator domain="configuration" status={endpoint.enabled ? "enabled" : "disabled"} /></TableCell>
                {canWrite && <TableCell><Inline>
                  <IconButton type="button" label={"Edit endpoint " + endpoint.name} variant="ghost" disabled={busy}
                    onClick={(event) => onEdit(index, event.currentTarget)}><Pencil size={14} /></IconButton>
                  <IconButton type="button" label={"Remove endpoint " + endpoint.name} variant="ghost" disabled={busy}
                    onClick={() => onRemove(index)}><Trash2 size={14} /></IconButton>
                </Inline></TableCell>}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      ) : (
        <EmptyState variant="section" title="No endpoints yet" description={canWrite ? "Add an endpoint for this instance." : "This instance has no registered endpoints."} />
      )}
      {children}
    </Section>
  );
}

function EndpointInlineEditor({ title, value, onChange, existingNames, error, saving, primaryLocked, persistsImmediately, onSubmit, onCancel }: {
  title: string;
  value: EndpointFormValue;
  onChange: (value: EndpointFormValue) => void;
  existingNames: string[];
  error?: string;
  saving: boolean;
  primaryLocked?: boolean;
  persistsImmediately?: boolean;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  onCancel: () => void;
}) {
  const heading = useId();
  const form = useRef<HTMLFormElement>(null);
  const nameError = error?.startsWith("An endpoint named") && error.includes('"' + value.name.trim() + '"') ? error : undefined;
  const invalid = Object.keys(validateEndpoint(value, existingNames)).length > 0;
  useEffect(() => {
    if (nameError) form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [nameError]);
  return (
    <form ref={form} aria-labelledby={heading} className="instance-endpoint-editor" onSubmit={(event) => {
      if (invalid || saving) event.preventDefault();
      else onSubmit(event);
    }}>
      <h4 id={heading} className="font-medium">{title}</h4>
      {error && !nameError && <Alert title="Unable to save endpoint" tone="danger">{error}</Alert>}
      <EndpointEditor value={value} onChange={onChange} existingNames={existingNames}
        errors={nameError ? { name: nameError } : undefined} primaryLocked={primaryLocked} autoFocus disabled={saving} />
      <div className="instance-endpoint-actions">
        {persistsImmediately && <p className="mr-auto self-center text-sm text-[var(--text-muted)]">Endpoint changes save separately.</p>}
        <Button type="button" size="sm" variant="ghost" disabled={saving} onClick={onCancel}>Cancel endpoint</Button>
        <Button type="submit" size="sm" variant="primary" disabled={invalid} loading={saving}>Save endpoint</Button>
      </div>
    </form>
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

function AddInstanceDialog(props: ServicesWorkspaceProps & { service: Service }) {
  const [pending, setPending] = useState<{ index: number | null; value: EndpointFormValue; initial: EndpointFormValue }>();
  const trigger = useRef<HTMLElement | null>(null);
  const endpoints = props.registrationForm.endpoints;
  const editorOpen = !!pending;
  useEffect(() => {
    if (!editorOpen && trigger.current) {
      trigger.current.focus();
      trigger.current = null;
    }
  }, [editorOpen, endpoints]);
  const initial = useRef(JSON.stringify(props.registrationForm));
  const technologyId = props.service.metadata?.[serviceTechnologyMetadataKey];
  const endpointTouched = useRef(false);
  const setDraft = props.setRegistrationForm;
  useEffect(() => {
    if (!technologyId) return;
    const controller = new AbortController();
    void listHealthProviders(controller.signal).then(({ technologies }) => {
      const technology = technologies?.find(({ id }) => id === technologyId);
      const port = technology?.suggestedPorts?.[0];
      if (!port || controller.signal.aborted) return;
      const provider = technology.providers?.find((id) => endpointKinds.some(([kind]) => kind === id.toUpperCase()));
      const kind = provider?.toUpperCase() ?? "TCP";
      setDraft((current) => {
        if (endpointTouched.current || current.endpoints.length !== 1) return current;
        const next = { ...current, endpoints: [{ ...current.endpoints[0], kind, port, path: endpointPath(kind, current.endpoints[0].path) }] };
        if (JSON.stringify(current) === initial.current) initial.current = JSON.stringify(next);
        return next;
      });
    }).catch(() => {});
    return () => controller.abort();
  }, [technologyId, setDraft]);
  function openEndpoint(index: number | null, element: HTMLElement) {
    endpointTouched.current = true;
    trigger.current = element;
    const value = index === null ? newEndpoint(endpoints.map(({ name }) => name)) : endpoints[index];
    setPending({ index, value, initial: value });
  }
  function saveEndpoint(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!pending) return;
    const value = { ...pending.value, name: pending.value.name.trim() };
    setDraft((current) => {
      const next = current.endpoints.map((endpoint, index) =>
        index === pending.index ? value : value.primary ? { ...endpoint, primary: false } : endpoint,
      );
      if (pending.index === null) next.push(value);
      return { ...current, endpoints: next };
    });
    setPending(undefined);
  }
  function removeEndpoint(index: number) {
    endpointTouched.current = true;
    setDraft((current) => {
      const next = current.endpoints.filter((_, other) => other !== index);
      return { ...current, endpoints: next.length === 1 ? [{ ...next[0], primary: true }] : next };
    });
  }
  return (
    <Dialog open={props.showAddRuntime} onOpenChange={(open) => { if (!open) props.closeRuntimeDialog(); }}>
      <DialogContent className="instance-config-dialog"
        dismissDirty={JSON.stringify(props.registrationForm) !== initial.current || !!pending && JSON.stringify(pending.value) !== JSON.stringify(pending.initial)}
        dismissLocked={props.savingRegistration} onEscapeKeyDown={(event) => {
          if (pending) {
            event.preventDefault();
            setPending(undefined);
          }
        }}>
        <DialogHeader>
          <DialogTitle>Add instance</DialogTitle>
          <DialogDescription>{props.service.displayName || props.service.name}</DialogDescription>
        </DialogHeader>
        <DialogBody className="instance-config-body">
          {props.error && <DialogFeedback title="Unable to register instance" message={props.error} />}
          <form id="create-service-instance" onSubmit={(event) => {
            if (pending) event.preventDefault();
            else props.handleRegisterInstance(event);
          }}>
            <InstanceConfiguration value={props.registrationForm}
              onChange={(changes) => setDraft((current) => ({ ...current, ...changes }))}
              environments={props.environments}
              instances={props.instances.filter((instance) => instance.serviceId === props.service.id ||
                props.deployments.some(({ id, serviceId }) => serviceId === props.service.id && id === instance.deploymentId))}
              disabled={props.savingRegistration} canAssignPrimary={props.canAssignInstancePrimary} />
          </form>
          <InstanceEndpoints rows={endpoints.map((endpoint, index) => ({ key: index, endpoint }))}
            canWrite busy={editorOpen || props.savingRegistration}
            onAdd={(element) => openEndpoint(null, element)} onEdit={openEndpoint} onRemove={removeEndpoint}>
            {pending && (
              <EndpointInlineEditor title={pending.index === null ? "Add endpoint" : "Edit endpoint"}
                value={pending.value} onChange={(value) => setPending({ ...pending, value })}
                existingNames={endpoints.filter((_, index) => index !== pending.index).map(({ name }) => name)}
                saving={props.savingRegistration} primaryLocked={pending.index !== null && endpoints.length === 1}
                onSubmit={saveEndpoint} onCancel={() => setPending(undefined)} />
            )}
          </InstanceEndpoints>
        </DialogBody>
        <DialogFooter>
          <DialogCancel onClick={props.closeRuntimeDialog} type="button" variant="ghost" disabled={props.savingRegistration}>Cancel</DialogCancel>
          <Button disabled={editorOpen || props.savingRegistration || !props.registrationForm.environmentIds.length}
            loading={props.savingRegistration} form="create-service-instance" type="submit" variant="primary">
            Add instance
          </Button>
        </DialogFooter>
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
