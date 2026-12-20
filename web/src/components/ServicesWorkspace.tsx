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
  validateEndpointCollection,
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
  ActionGroup,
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
  FormSection,
  IconButton,
  Input,
  Select,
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

type RegistrationFormState = {
  environmentIds: string[];
  instanceName: string;
  address: string;
  description: string;
  endpoints: EndpointFormValue[];
  primary: boolean;
};
type ServiceForm = { name: string; displayName: string; description: string; categoryId: string | undefined; technologyId: string };
type InstanceEditForm = {
  environmentIds: string[];
  address: string;
  description: string;
  enabled: boolean;
  primaryEnvironmentId: string;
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
  const environmentIds = environmentIdsForInstance(instance, props.deployments);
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
      environmentIds,
      address: instance.address,
      description: instance.description ?? "",
      enabled: instance.enabled,
      primaryEnvironmentId: "",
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
        formKey={editorOpen ? props.editingEndpointId || "new-endpoint" : props.editingInstanceId || "instance-details"}
        dismissLocked={props.savingRuntimeEdit}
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
            {editorOpen ? instance.name : instance.address}
          </DialogDescription>
        </DialogHeader>
        {editorOpen ? (
          <EndpointForm {...props} onClose={closeEditor} />
        ) : (
          <DialogBody>
            {props.error ? <DialogFeedback title="Instance operation failed" message={props.error} /> : null}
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
                      <Button
                        size="sm"
                        variant="primary"
                        onClick={() => {
                          props.setError("");
                          props.startAddEndpoint(instance);
                        }}
                      >
                        <Plus size={16} aria-hidden="true" />
                        Add endpoint
                      </Button>
                    }
                  >
                    {endpoints.length ? (
                      <Table aria-label="Instance endpoints">
                        <TableHeader>
                          <TableRow>
                            <TableHead>Name</TableHead>
                            <TableHead>Type</TableHead>
                            <TableHead>Port</TableHead>
                            <TableHead>Path</TableHead>
                            <TableHead>Status</TableHead>
                            <TableHead>Actions</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {endpoints.map((endpoint) => (
                            <TableRow key={endpoint.id}>
                              <TableCell>
                                <div className="font-medium">{endpoint.name}</div>
                                {endpoint.primary && (
                                  <div className="text-xs text-[var(--text-muted)]">Primary</div>
                                )}
                              </TableCell>
                              <TableCell>{formatEndpointType(endpoint.kind)}</TableCell>
                              <TableCell>:{endpoint.port}</TableCell>
                              <TableCell>
                                {endpointPath(endpoint.kind, endpoint.path) ||
                                  "-"}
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
                                    onClick={() => props.startEditEndpoint(endpoint)}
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
                        description="Create a health check to monitor this instance."
                        action={
                          <Button size="sm" onClick={configureHealth}>
                            <Plus size={16} aria-hidden="true" />
                            Create health check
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
                        id="edit-service-instance"
                        onSubmit={props.handleUpdateInstance}
                      >
                        <InstanceEnvironmentPicker environments={props.environments} value={props.instanceEditForm.environmentIds}
                          disabled={props.savingRuntimeEdit} onChange={(environmentIds) => props.setInstanceEditForm((current) => ({
                            ...current,
                            environmentIds,
                            primaryEnvironmentId: environmentIds.includes(current.primaryEnvironmentId) ? current.primaryEnvironmentId : "",
                          }))} />
                        {props.canAssignInstancePrimary && (
                          <FormField label="Primary instance" hint="Making this instance primary replaces the assignment only in the selected environment.">
                            <Select
                              disabled={props.savingRuntimeEdit}
                              value={props.instanceEditForm.primaryEnvironmentId}
                              onChange={(event) => props.setInstanceEditForm((current) => ({
                                ...current,
                                primaryEnvironmentId: event.target.value,
                              }))}
                            >
                              <option value="">Keep current assignments</option>
                              {props.environments.filter(({ id }) => props.instanceEditForm.environmentIds.includes(id)).map(({ id, name }) => (
                                <option value={id} key={id}>
                                  {instance.primaryEnvironmentIds?.includes(id) ? "Clear primary in" : "Make primary in"} {name}
                                </option>
                              ))}
                            </Select>
                          </FormField>
                        )}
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
                      </form>
                    ) : (
                      <DefinitionList>
                        <dt>Address</dt>
                        <dd className="break-all">{instance.address}</dd>
                        <dt>Description</dt>
                        <dd>{instance.description || "No description"}</dd>
                        <dt>Environments</dt>
                        <dd><InstanceEnvironmentTags ids={environmentIds} environments={props.environments} expanded /></dd>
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
          </DialogBody>
        )}
        {!editorOpen ? (
          <DialogFooter>
            {props.editingInstanceId === instance.id && tab === "details" && (
              <>
                <Button variant="ghost" onClick={() => props.setEditingInstanceId("")}>Cancel</Button>
                <Button type="submit" form="edit-service-instance" variant="primary" loading={props.savingRuntimeEdit}>
                  Save instance
                </Button>
              </>
            )}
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
    <form onSubmit={props.handleUpdateEndpoint}>
      <DialogBody className="grid gap-3">
        {props.error ? <DialogFeedback title="Unable to save endpoint" message={nameError ? "Review the highlighted endpoint name." : props.error} focusInvalid={!!nameError} /> : null}
        <EndpointEditor
        value={props.endpointEditForm}
        onChange={props.setEndpointEditForm}
        existingNames={existingNames}
        errors={nameError ? { name: nameError } : {}}
        autoFocus
        disabled={props.savingRuntimeEdit}
        />
      </DialogBody>
      <DialogFooter>
        <DialogCancel onClick={props.onClose} type="button" variant="ghost">
          Cancel
        </DialogCancel>
        <Button
          disabled={props.savingRuntimeEdit}
          type="submit"
          variant="primary"
        >
          Save
        </Button>
      </DialogFooter>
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

function AddInstanceDialog(
  props: ServicesWorkspaceProps & { service: Service },
) {
  const initial = useRef(JSON.stringify(props.registrationForm));
  const technologyId = props.service.metadata?.[serviceTechnologyMetadataKey];
  const initialEndpoints = useRef(JSON.stringify(props.registrationForm.endpoints));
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
        if (current.endpoints.length !== 1 || JSON.stringify(current.endpoints) !== initialEndpoints.current) return current;
        const next = { ...current, endpoints: [{ ...current.endpoints[0], kind, port, path: endpointPath(kind, current.endpoints[0].path) }] };
        if (JSON.stringify(current) === initial.current) initial.current = JSON.stringify(next);
        return next;
      });
    }).catch(() => {});
    return () => controller.abort();
  }, [technologyId, setDraft]);
  return (
    <Dialog
      open={props.showAddRuntime}
      onOpenChange={(value) => !value && props.closeRuntimeDialog()}
    >
      <DialogContent size="lg" dismissDirty={JSON.stringify(props.registrationForm) !== initial.current} dismissLocked={props.savingRegistration}>
        <DialogHeader>
          <DialogTitle>Add instance</DialogTitle>
          <DialogDescription>
            {props.service.displayName || props.service.name} · add an
            environment instance and its endpoints.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={props.handleRegisterInstance}>
          <DialogBody>
            {props.error ? <DialogFeedback title="Unable to register instance" message={props.error} /> : null}
            <div className="form-stack-new">
              <InstanceEnvironmentPicker environments={props.environments} value={props.registrationForm.environmentIds}
                disabled={props.savingRegistration} onChange={(environmentIds) => props.setRegistrationForm((current) => ({
                  ...current,
                  environmentIds,
                  primary: environmentIds[0] === current.environmentIds[0] && current.primary,
                }))} />
              {props.canAssignInstancePrimary && props.registrationForm.environmentIds[0] && (
                <FormField
                  label={`Primary instance in ${props.environments.find(({ id }) => id === props.registrationForm.environmentIds[0])?.name ?? "the registration environment"}`}
                  hint="This replaces the current primary assignment in that environment."
                >
                  <Switch
                    disabled={props.savingRegistration}
                    checked={props.registrationForm.primary}
                    onCheckedChange={(primary) => props.setRegistrationForm((current) => ({ ...current, primary }))}
                  />
                </FormField>
              )}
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
            <DialogCancel
              onClick={props.closeRuntimeDialog}
              type="button"
              variant="ghost"
            >
              Cancel
            </DialogCancel>
            <Button
              disabled={props.savingRegistration || !props.registrationForm.environmentIds.length}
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
