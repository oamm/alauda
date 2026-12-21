import { environmentIdsForInstance } from "./lib/instance-environments";
import { administrationRoute } from "./components/AdministrationLayout";
import { filterEvents, filterIncidents } from "./lib/activity-filters";
import {
  isDiscoverySort,
  servicePageSize,
  serviceSortOptions,
  sortServices,
  type ServiceSort,
} from "./lib/service-explorer";
import { FormEvent, lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";

import "./App.css";
import { ApplicationBuildProvider, webBuild } from "./components/ApplicationBuild";
import {
  newEndpoint,
  validateEndpointCollection,
  type EndpointFormValue,
} from "./lib/endpoint-form";
import "./components/ui/ui.css";
import "./components/ui/console.css";
import "./components/ui/compact-detail.css";
import "./components/ui/status-indicator.css";
import { AppShell } from "./components/AppShell";
import { SecurityAdministration, PolicyAccess } from "./components/NetworkSecurity";
import { Agents } from "./components/Agents";
import { ExecutionQueue } from "./components/ExecutionQueue";
import { PublicServiceStatus, publicStatusPagePath } from "./components/ServiceStatus";
import { ServiceStatusWorkspace } from "./components/ServiceStatusWorkspace";
import { ServerTLSActivationProvider } from "./components/ServerTLSActivation";
import { StatusAdministration } from "./components/StatusPublication";
import { SettingsWorkspace } from "./components/SettingsWorkspace";
import {
  FormField,
  Input,
  PasswordInput,
  Alert,
  ConfirmationDialog,
  LoadingState,
  Toaster,
  notify,
  Button as FormButton,
} from "./components/ui";
import { ActiveView } from "./types";
import { pluralize } from "./utils/format";
import { RuntimeTopology } from "./components/RuntimeTopology";
import { HealthNavigation, HealthWorkspace, type HealthView } from "./views/HealthWorkspace";
import { ServicesWorkspace, serviceSections, type ServiceSection as ServiceTabPath } from "./components/ServicesWorkspace";
import type { RelationshipDirection } from "./components/RelationshipIdentity";
import { CategoriesWorkspace, type CategoryPermissions } from "./components/CategoriesWorkspace";
import { OperationalWorkspace, type OperationalWorkspaceProps } from "./components/OperationalWorkspace";
import {
  AlertPolicy,
  APIError,
  assignServiceCategories,
  listServiceCategories,
  type ServiceCategoryCatalog,
  changePassword,
  createAlertPolicy,
  createEndpoint,
  createNotificationChannel,
  createService,
  getHealthStatus,
  AvailabilitySummary,
  deleteEndpoint,
  deleteHealthCheck,
  deleteInstance,
  deleteService,
  DiscoveryActivity,
  Endpoint,
  type InstanceEndpointChange,
  Environment,
  EventRecord,
  HealthCheck,
  HealthStateView,
  Incident,
  NotificationChannel,
  ServiceDeployment,
  ServiceInstance,
  eventStreamUrl,
  getAvailability,
  getCurrentSession,
  listAlertPolicies,
  listDeployments,
  listEndpoints,
  listHealthChecks,
  listEnvironments,
  listEvents,
  listIncidents,
  listInstances,
  listNotificationChannels,
  listServices,
  listServicesPage,
  login,
  logout,
  registerServiceInstance,
  resolveIncidentManually,
  runHealthCheck,
  verifyIncidentRecovery,
  Service,
  ServiceCatalogPage,
  setBearerToken,
  setAuthenticationFailureHandler,
  testNotificationChannel,
  updateAlertPolicy,
  updateEndpoint,
  updateInstance,
  updateNotificationChannel,
  updateService,
  serviceTechnologyMetadataKey,
  UserAccount,
} from "./api";

const emptyServicePage: Service[] = [];
const HealthResultsPage = lazy(async () => ({ default: (await import("./components/HealthResultsPage")).HealthResultsPage }));

function mergeDiscoveryInsights(services: Service[], updates: Service[]) {
  const byId = new Map(updates.map((service) => [service.id, service]));
  let changed = false;
  const next = services.map((service) => {
    const updated = byId.get(service.id);
    const incoming = updated?.discoveryInsights;
    const current = service.discoveryInsights;
    const categoryChanged = updated?.category &&
      JSON.stringify(updated.category) !== JSON.stringify(service.category);
    if (!categoryChanged && (!incoming || (
      current?.lastDiscoveredAt === incoming.lastDiscoveredAt &&
      current?.discoveryCount === incoming.discoveryCount &&
      current?.trackingEnabled === incoming.trackingEnabled &&
      current?.activityStatus === incoming.activityStatus
    ))) return service;
    changed = true;
    return { ...service, discoveryInsights: incoming ?? current,
      category: updated?.category ?? service.category, categoryId: updated?.categoryId ?? service.categoryId };
  });
  return changed ? next : services;
}

function endpointMutationError(error: unknown, name: string): string {
  if (error instanceof APIError && error.code === "already_exists") {
    return `An endpoint named "${name}" already exists in this instance. Choose a different name.`;
  }
  const message =
    error instanceof Error ? error.message : "Failed to update endpoint";
  try {
    const response = JSON.parse(message);
    if (response?.code === "already_exists") {
      return `An endpoint named "${name}" already exists in this instance. Choose a different name.`;
    }
    if (typeof response?.message === "string") return response.message;
  } catch {
    // Connect errors may also be plain text.
  }
  return message;
}

function newRegistrationEndpoint(overrides: Partial<EndpointFormValue> = {}) {
  return newEndpoint([], overrides);
}

function healthStateViews(
  snapshot: Awaited<ReturnType<typeof getHealthStatus>>,
): HealthStateView[] {
  const instanceIds = new Set([...Object.keys(snapshot.instances), ...Object.keys(snapshot.configuredChecks ?? {})]);
  return [...instanceIds].map((instanceId) => ({
    instanceId,
    currentState: `HEALTH_STATE_${(snapshot.instances[instanceId] ?? "Disabled").toUpperCase()}`,
    monitored: snapshot.monitored?.[instanceId] || false,
    activeChecks: snapshot.activeChecks?.[instanceId],
    configuredChecks: snapshot.configuredChecks?.[instanceId],
    enabledChecks: snapshot.enabledChecks?.[instanceId],
    consecutiveSuccesses: 0,
    consecutiveFailures: 0,
  }));
}

function applyHealthSnapshot(service: Service, snapshot: Awaited<ReturnType<typeof getHealthStatus>>): Service {
  return {
    ...service,
    healthStatus: (snapshot.services[service.id] || "Unknown") as Service["healthStatus"],
    monitoring: snapshot.serviceMonitoring && (
      snapshot.serviceMonitoring[service.id] ?? { state: "Not monitored", monitored: false }
    ),
  };
}

function AuthenticatedApp({
  canDeleteEnvironment,
  canAssignInstancePrimary,
  onLogout,
  canAdmin,
  canWriteCatalog,
  canWriteHealth,
  canExecuteHealth,
  canReadCredentialBindings,
  canResolveIncidents,
  canReadCatalog,
  categoryPermissions,
}: {
  canDeleteEnvironment:boolean;
  canAssignInstancePrimary: boolean;
  onLogout: () => Promise<void>;
  canAdmin: boolean;
  canWriteCatalog: boolean;
  canWriteHealth: boolean;
  canExecuteHealth: boolean;
  canReadCredentialBindings: boolean;
  canResolveIncidents: boolean;
  canReadCatalog: boolean;
  categoryPermissions: CategoryPermissions;
}) {
  const initialPath = parseApplicationPath(window.location.pathname);
  const [activeView, setActiveView] = useState<ActiveView>(
    !canAdmin &&
      (initialPath.view === "alerts" || initialPath.view === "security" || initialPath.view === "network" || initialPath.view === "settings" || initialPath.view === "agents" || initialPath.view === "execution-queue")
      ? "dashboard"
      : initialPath.view,
  );
  const [healthRoute, setHealthRoute] = useState(() =>
    healthRouteFor(window.location.pathname),
  );
  const [monitorId, setMonitorId] = useState(() => monitorIdFor(window.location.pathname));
  const [healthNavigationRevision, setHealthNavigationRevision] = useState(0);
  const healthResultsRoute =
    activeView === "health" && healthRoute === "results";
  const [environments, setEnvironments] = useState<Environment[]>([]);
  const [services, setServices] = useState<Service[]>([]);
  const [deployments, setDeployments] = useState<ServiceDeployment[]>([]);
  const [instances, setInstances] = useState<ServiceInstance[]>([]);
  const [endpoints, setEndpoints] = useState<Endpoint[]>([]);
  const [healthChecks, setHealthChecks] = useState<HealthCheck[]>([]);
  const [serviceMonitoring, setServiceMonitoring] = useState<{ scope: string; checks: HealthCheck[]; error?: string }>();
  const [healthStates, setHealthStates] = useState<HealthStateView[]>([]);
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [events, setEvents] = useState<EventRecord[]>([]);
  const [notificationChannels, setNotificationChannels] = useState<
    NotificationChannel[]
  >([]);
  const [alertPolicies, setAlertPolicies] = useState<AlertPolicy[]>([]);
  const [availability, setAvailability] = useState<{
    availability24h?: AvailabilitySummary;
    availability7d?: AvailabilitySummary;
    availability30d?: AvailabilitySummary;
  }>({});
  const [dashboardErrors, setDashboardErrors] = useState<OperationalWorkspaceProps["dashboardErrors"]>();
  const [serviceAvailability, setServiceAvailability] = useState<{
    key: string;
    value?: {
      availability24h?: AvailabilitySummary;
      availability7d?: AvailabilitySummary;
      availability30d?: AvailabilitySummary;
    };
    state: "ready" | "error";
  }>();
  const [serviceAvailabilityRetry, setServiceAvailabilityRetry] = useState(0);
  const [selectedEnvironmentId, setSelectedEnvironmentId] = useState(() =>
    initialPath.view === "services" || initialPath.view === "health" ? readServiceEnvironment() : "",
  );
  const [agentRefreshRevision, setAgentRefreshRevision] = useState(0);
  const [selectedServiceId, setSelectedServiceId] = useState(
    initialPath.serviceId,
  );
  const [serviceSearch, setServiceSearch] = useState("");
  const [categoryIds,setCategoryIds]=useState(()=>readCategoryFilters());
  const [groupByCategory,setGroupByCategory]=useState(()=>localStorage.getItem("alauda.service-grouping")!=="all");
  const [categoryOrder,setCategoryOrder]=useState<"asc"|"desc">(()=>localStorage.getItem("alauda.category-order")==="desc"?"desc":"asc");
  const [categoryCatalogue,setCategoryCatalogue]=useState<ServiceCategoryCatalog>();
  const [categoryError,setCategoryError]=useState("");
  const [categoryReload,setCategoryReload]=useState(0);
  useEffect(()=>{
    if (!categoryPermissions.read) return;
    const controller=new AbortController();
    listServiceCategories(controller.signal).then((catalogue)=>{
      if (!controller.signal.aborted) {setCategoryCatalogue(catalogue);setCategoryError("");}
    }).catch((error: unknown)=>{
      if (!controller.signal.aborted) setCategoryError(error instanceof Error ? error.message : "Unable to load categories.");
    });
    return ()=>controller.abort();
  },[categoryPermissions.read,categoryReload]);
  const [serviceHealthFilter, setServiceHealthFilter] = useState("all");
  const [discoveryActivity, setDiscoveryActivity] = useState<DiscoveryActivity | "all">("all");
  const [discoveryNow, setDiscoveryNow] = useState(Date.now);
  const [catalogRevision, setCatalogRevision] = useState(0);
  const [discoveryRetry, setDiscoveryRetry] = useState(0);
  const [serverServicePage, setServerServicePage] = useState<{
    queryKey: string;
    page: number;
    result: ServiceCatalogPage;
  }>();
  const [serverServiceError, setServerServiceError] = useState<{ key: string; message: string }>();
  const discoveryPoll = useRef<{ environmentId: string; ids: string[] }>();
  const [serviceTagFilter, setServiceTagFilter] = useState("");
  const [servicePage, setServicePage] = useState(1);
  const [preferredServiceSort, setPreferredServiceSort] = useState<ServiceSort>(
    () => {
      const saved = localStorage.getItem("alauda.service-sort");
      return (
        serviceSortOptions.find(({ value }) => value === saved)?.value ??
        "name-asc"
      );
    },
  );
  const [loadedCatalogScope, setLoadedCatalogScope] = useState<string>();
  const loadedCatalog = useRef<string>();
  const [catalogError, setCatalogError] = useState("");
  const [instanceCounts, setInstanceCounts] = useState<
    ReadonlyMap<string, number>
  >(() => new Map());
  const initialServiceSelection = useRef(false);
  const [serviceTab, setServiceTab] = useState<ServiceTabPath>(initialPath.serviceTab);
  const [relationshipDirection, setRelationshipDirection] = useState(readRelationshipDirection);
  const [showCreateService, setShowCreateService] = useState(false);
  const [showAddRuntime, setShowAddRuntime] = useState(false);
  const [selectedBulkServiceIds, setSelectedBulkServiceIds] = useState<
    string[]
  >([]);
  const [incidentStateFilter, setIncidentStateFilter] = useState("open");
  const [incidentSearch, setIncidentSearch] = useState("");
  const [selectedIncidentId, setSelectedIncidentId] = useState("");
  const [eventTypeFilter, setEventTypeFilter] = useState("");
  const [eventResourceFilter, setEventResourceFilter] = useState("all");
  const [eventSearch, setEventSearch] = useState("");
  const [editingChannelId, setEditingChannelId] = useState("");
  const [editingPolicyId, setEditingPolicyId] = useState("");
  const [editingServiceId, setEditingServiceId] = useState("");
  const [editingInstanceId, setEditingInstanceId] = useState("");
  const [editingHealthCheckId, setEditingHealthCheckId] = useState("");
  const [alertsSection, setAlertsSection] = useState<"policies" | "channels">(
    "policies",
  );
  const [darkMode, setDarkMode] = useState(
    () => localStorage.getItem("alauda.theme") === "dark",
  );
  const explorerSelection = useRef("");
  const restoreExplorer = () => {
    setSelectedServiceId(explorerSelection.current || selectedServiceId);
    setServiceDetailOpen(false);
    setServiceTab("overview");
  };
  const [serviceDetailOpen, setServiceDetailOpen] = useState(
    Boolean(initialPath.serviceId),
  );
  const [refreshing, setRefreshing] = useState(false);
  const [healthResultsRefresh, setHealthResultsRefresh] = useState(0);
  const loadSequence = useRef(0);
  const catalogLoad = useRef<{ key: string; controller: AbortController; request: Promise<void> }>();
  const catalogScope = useRef(selectedEnvironmentId);
  const [confirmation, setConfirmation] = useState<{
    title: string;
    description: string;
    run: () => Promise<void>;
    confirmLabel?: string;
  }>();
  const [confirming, setConfirming] = useState(false);
  const [confirmationError, setConfirmationError] = useState("");
  const [loading, setLoading] = useState(true);
  const [catalogUnavailable, setCatalogUnavailable] = useState(false);
  const [savingService, setSavingService] = useState(false);
  const [savingRegistration, setSavingRegistration] = useState(false);
  const [savingRuntimeEdit, setSavingRuntimeEdit] = useState(false);
  const [savingChannel, setSavingChannel] = useState(false);
  const [savingPolicy, setSavingPolicy] = useState(false);
  const [bulkActionRunning, setBulkActionRunning] = useState(false);
  const [resolvingIncidentId, setResolvingIncidentId] = useState("");
  const [incidentActionMessage, setIncidentActionMessage] = useState("");
  const [testingChannelId, setTestingChannelId] = useState("");
  const [authToken] = useState("");
  const [error, setError] = useState("");
  const [registeredRuntime, setRegisteredRuntime] = useState<{
    name: string;
    address: string;
    instanceId: string;
    enabled: boolean;
    endpoints: Endpoint[];
  } | null>(null);
  const [serviceForm, setServiceForm] = useState({
    name: "",
    displayName: "",
    description: "",
    categoryId: undefined as string | undefined,
    technologyId: "",
  });
  const [serviceEditForm, setServiceEditForm] = useState({
    name: "",
    displayName: "",
    description: "",
    categoryId: undefined as string | undefined,
    technologyId: "",
  });
  const [registrationForm, setRegistrationForm] = useState({
    environmentIds: [] as string[],
    name: "",
    address: "",
    description: "",
    endpoints: [newRegistrationEndpoint()],
    primary: null as boolean | null,
    enabled: true,
  });
  const [instanceEditForm, setInstanceEditForm] = useState({
    environmentIds: [] as string[],
    address: "",
    description: "",
    enabled: true,
    name: "",
    primary: null as boolean | null,
  });
  const [healthTargetInstanceId, setHealthTargetInstanceId] = useState("");
  const [channelForm, setChannelForm] = useState({
    type: "webhook",
    name: "",
    description: "",
    url: "",
    smtpHost: "",
    smtpPort: "587",
    from: "",
    to: "",
  });
  const [policyForm, setPolicyForm] = useState({
    environmentId: "",
    deploymentId: "",
    notifyOn: "unhealthy,recovered",
    cooldownMinutes: 15,
    sendRecoveryNotification: true,
    channelIds: "",
  });

  useEffect(() => {
    setBearerToken(authToken);
  }, [authToken]);

  const selectedServiceDeployments = useMemo(
    () =>
      deployments.filter(
        (deployment) => deployment.serviceId === selectedServiceId,
      ),
    [deployments, selectedServiceId],
  );
  const selectedEnvironment = useMemo(
    () =>
      environments.find(
        (environment) =>
          environment.id ===
          (selectedEnvironmentId || registrationForm.environmentIds[0]),
      ),
    [environments, registrationForm.environmentIds[0], selectedEnvironmentId],
  );
  const selectedEnvironmentDeployment = useMemo(
    () =>
      selectedServiceDeployments.find(
        (deployment) =>
          deployment.environmentId ===
          (selectedEnvironmentId || registrationForm.environmentIds[0]),
      ),
    [
      registrationForm.environmentIds[0],
      selectedEnvironmentId,
      selectedServiceDeployments,
    ],
  );
  const selectedServiceInstances = useMemo(() => {
    const deploymentIDs = new Set(
      selectedServiceDeployments.map((deployment) => deployment.id),
    );
    return instances.filter((instance) =>
      instance.serviceId ? instance.serviceId === selectedServiceId : deploymentIDs.has(instance.deploymentId),
    );
  }, [instances, selectedServiceDeployments, selectedServiceId]);
  const selectedEnvironmentInstances = useMemo(() => {
    if (!selectedEnvironmentDeployment) {
      return [];
    }
    return instances.filter(
      (instance) => environmentIdsForInstance(instance, deployments).includes(selectedEnvironmentDeployment.environmentId),
    );
  }, [instances, selectedEnvironmentDeployment, deployments]);
  const selectedServiceInstanceById = useMemo(
    () =>
      new Map(
        selectedServiceInstances.map((instance) => [instance.id, instance]),
      ),
    [selectedServiceInstances],
  );
  const serviceChecksVisible = activeView === "services" && serviceDetailOpen &&
    (serviceTab === "health" || serviceTab === "instances");
  const scopedMonitoring = serviceMonitoring?.scope === selectedEnvironmentId ? serviceMonitoring : undefined;
  const catalogRoute = `${activeView}/${activeView === "health" ? healthRoute : ""}`;
  const catalogReady = loadedCatalogScope === selectedEnvironmentId &&
    loadedCatalog.current === JSON.stringify([catalogRoute, selectedEnvironmentId]);
  const canSortByInstances =
    catalogReady && instanceCounts.size === services.length;
  const serviceSort =
    !canSortByInstances && preferredServiceSort.startsWith("instances-")
      ? "name-asc"
      : preferredServiceSort;
  const groupedCatalog = groupByCategory && (Boolean(categoryCatalogue?.categories.length) || services.some(({category})=>Boolean(category)));
  const serverDiscoveryCatalog = groupedCatalog || categoryIds.length>0 || discoveryActivity !== "all" || isDiscoverySort(serviceSort);
  const environmentKey = environments.find(({ id }) => id === selectedEnvironmentId)?.key;
  const discoveryPageParams = useMemo(() => ({
    ...(environmentKey ? { environment: environmentKey } : {}),
    sort: serviceSort,
    ...(discoveryActivity === "all" ? {} : { discoveryActivity }),
    ...(serviceSearch.trim() ? { search: serviceSearch.trim() } : {}),
    ...(serviceTagFilter.trim() ? { tag: serviceTagFilter.trim() } : {}),
    ...(serviceHealthFilter === "all" ? {} : { health: serviceHealthFilter }),
    ...(categoryIds.length ? { categoryIds:categoryIds.join(",") } : {}),
    ...(groupedCatalog ? { groupBy:"category",categoryOrder } : {}),
  }), [environmentKey, serviceSort, discoveryActivity, serviceSearch, serviceTagFilter, serviceHealthFilter,categoryIds,groupedCatalog,categoryOrder]);
  const discoveryQueryKey = JSON.stringify(discoveryPageParams);
  const filteredServices = useMemo(() => {
    const query = serviceSearch.trim().toLowerCase();
    const tagQuery = serviceTagFilter.trim().toLowerCase();
    if (!catalogReady) return [];
    const matching = services.filter((service) => {
      if (query) {
        const searchText = [
          service.name,
          service.displayName,
          service.description,
          service.category?.name,
          formatMap(service.tags),
          formatMap(service.metadata),
        ]
          .join(" ")
          .toLowerCase();
        if (!searchText.includes(query)) return false;
      }
      if (tagQuery && !formatMap(service.tags).toLowerCase().includes(tagQuery))
        return false;
      return (
        serviceHealthFilter === "all" ||
        serviceHealthFilter === serviceOperationalStatus(service)
      );
    });
    return sortServices(matching, isDiscoverySort(serviceSort) ? "name-asc" : serviceSort, instanceCounts);
  }, [
    catalogReady,
    instanceCounts,
    serviceHealthFilter,
    serviceSearch,
    serviceSort,
    serviceTagFilter,
    services,
  ]);
  const duplicateServiceNames = useMemo(() => {
    const names = new Set<string>();
    const duplicates = new Set<string>();
    for (const service of services) {
      const name = service.displayName || service.name;
      if (names.has(name)) duplicates.add(name);
      names.add(name);
    }
    return duplicates;
  }, [services]);
  const currentServerQuery = serverServicePage?.queryKey === discoveryQueryKey ? serverServicePage : undefined;
  const serviceTotal = serverDiscoveryCatalog ? currentServerQuery?.result.totalSize : filteredServices.length;
  const servicePageCount = serviceTotal === undefined ? servicePage : Math.max(1, Math.ceil(serviceTotal / servicePageSize));
  const currentServicePage = Math.min(servicePage, servicePageCount);
  const currentServerPage = currentServerQuery?.page === currentServicePage ? currentServerQuery.result : undefined;
  const localServicePage = useMemo(
    () =>
      filteredServices.slice(
        (currentServicePage - 1) * servicePageSize,
        currentServicePage * servicePageSize,
      ),
    [currentServicePage, filteredServices],
  );
  const visibleServices = serverDiscoveryCatalog ? currentServerPage?.services ?? emptyServicePage : localServicePage;
  const remotePageKey = `${discoveryQueryKey}:${currentServicePage}`;
  const discoveryPageError = serverDiscoveryCatalog && serverServiceError?.key === remotePageKey
    ? serverServiceError.message : "";

  useEffect(() => {
    if (activeView !== "services" || serviceDetailOpen || !catalogReady || !serverDiscoveryCatalog) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void listServicesPage({
        ...discoveryPageParams,
        pageSize: String(servicePageSize),
        pageToken: String((currentServicePage - 1) * servicePageSize),
      }, controller.signal)
        .then((result) => {
          if (controller.signal.aborted) return;
          setServerServicePage({ queryKey: discoveryQueryKey, page: currentServicePage, result });
          setServerServiceError(undefined);
          setServices((current) => mergeDiscoveryInsights(current, result.services));
        })
        .catch((err: unknown) => {
          if (!controller.signal.aborted) setServerServiceError({
            key: remotePageKey,
            message: err instanceof Error ? err.message : "Unable to load services by discovery activity.",
          });
        });
    }, 250);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [activeView, serviceDetailOpen, catalogReady, serverDiscoveryCatalog, discoveryPageParams, discoveryQueryKey, remotePageKey,
    currentServicePage, catalogRevision, discoveryNow, discoveryRetry]);

  useEffect(() => {
    if (activeView !== "services" || !catalogReady || !services.some(({ discoveryInsights }) => discoveryInsights)) {
      discoveryPoll.current = undefined;
      return;
    }
    const ids = new Set(serviceDetailOpen || serverDiscoveryCatalog ? [] : visibleServices.map(({ id }) => id));
    if (selectedServiceId && (!serverDiscoveryCatalog || !visibleServices.some(({ id }) => id === selectedServiceId))) {
      ids.add(selectedServiceId);
    }
    discoveryPoll.current = { environmentId: selectedEnvironmentId, ids: [...ids] };
  }, [activeView, catalogReady, services, visibleServices, selectedServiceId, selectedEnvironmentId, serverDiscoveryCatalog, serviceDetailOpen]);
  const visibleServiceIds = useMemo(
    () => new Set(visibleServices.map(({ id }) => id)),
    [visibleServices],
  );
  const visibleBulkServiceIds = selectedBulkServiceIds.filter((id) =>
    visibleServiceIds.has(id),
  );
  const filteredIncidents = useMemo(
    () => filterIncidents(incidents, incidentStateFilter, incidentSearch),
    [incidentSearch, incidentStateFilter, incidents],
  );
  const selectedIncident = useMemo(
    () => incidents.find((incident) => incident.id === selectedIncidentId),
    [incidents, selectedIncidentId],
  );
  const filteredEvents = useMemo(
    () => filterEvents(events, eventTypeFilter, eventResourceFilter, eventSearch),
    [eventSearch, eventTypeFilter, eventResourceFilter, events],
  );
  const eventTypes = useMemo(
    () => Array.from(new Set(events.map((event) => event.type))).sort(),
    [events],
  );
  const eventResourceTypes = useMemo(
    () => Array.from(new Set(events.map((event) => event.resourceType))).sort(),
    [events],
  );

  function clearRemovedEnvironment(id:string) {
    if(catalogScope.current===id){catalogScope.current="";setSelectedEnvironmentId("");setServicePage(1);}
    const query=new URLSearchParams(window.location.search);
    if(query.get("environmentId")===id){query.delete("environmentId");window.history.replaceState({},"",window.location.pathname+(query.size?`?${query}`:""));}
  }
  function loadCatalog(environmentId = selectedEnvironmentId): Promise<void> {
    const key = JSON.stringify([catalogRoute, environmentId]);
    if (catalogLoad.current?.key === key && !catalogLoad.current.controller.signal.aborted) {
      return catalogLoad.current.request;
    }
    catalogLoad.current?.controller.abort();
    const controller = new AbortController();
    const request = loadRouteData(environmentId, key, controller.signal).finally(() => {
      if (catalogLoad.current?.controller === controller) catalogLoad.current = undefined;
    });
    catalogLoad.current = { key, controller, request };
    return request;
  }
  const liveCatalogLoad = useRef(loadCatalog);
  liveCatalogLoad.current = loadCatalog;

  async function loadRouteData(environmentId: string, key: string, signal: AbortSignal): Promise<void> {
    const sequence = ++loadSequence.current;
    const isCurrentLoad = () => !signal.aborted && sequence === loadSequence.current &&
      environmentId === catalogScope.current;
    const nextEnvironments = await listEnvironments(signal);
    if (!isCurrentLoad()) return;
    setEnvironments(nextEnvironments);
    const environmentKey = nextEnvironments.find(
      (environment) => environment.id === environmentId,
    )?.key;
    if (environmentId && !environmentKey) {
      clearRemovedEnvironment(environmentId);
      return;
    }
    const dashboard = activeView === "dashboard";
    const showTopology = activeView === "services" || activeView === "environments" || activeView === "health";
    const showServices = dashboard || showTopology || ["security", "network", "incidents", "alerts", "events"].includes(activeView);
    const showHealth = dashboard || activeView === "services" || activeView === "health" && healthRoute === "coverage";
    const showChecks = activeView === "incidents" || activeView === "health" && healthRoute !== "monitors";
    const showIncidents = dashboard || activeView === "incidents";
    const showEvents = dashboard || activeView === "events";
    const showAvailability = dashboard || activeView === "incidents";
    const showAlerts = canAdmin && (dashboard || activeView === "alerts");
    const scope = { environmentId: environmentId || undefined };
    const [
      nextServices,
      nextStatus,
      nextHealthChecks,
      operational,
      nextChannels,
      nextDeployments,
      visibleInstances,
      visibleEndpoints,
    ] = await Promise.all([
      showServices ? listServices(environmentKey, signal) : [],
      showHealth ? getHealthStatus(environmentKey, signal).catch(() => undefined) : undefined,
      showChecks ? listHealthChecks(undefined, environmentId || undefined, signal) : [],
      Promise.allSettled([
        showIncidents ? listIncidents(scope, signal) : Promise.resolve([]),
        showEvents ? listEvents(scope, 100, signal) : Promise.resolve([]),
        showAvailability ? getAvailability(scope, signal) : Promise.resolve({}),
        showAlerts ? listAlertPolicies(scope, signal) : Promise.resolve([]),
      ]),
      canAdmin && activeView === "alerts" ? listNotificationChannels(signal) : [],
      showTopology ? listDeployments({ environmentId: environmentId || undefined }, signal) : [],
      showTopology || dashboard || activeView === "incidents" ? listInstances(undefined, environmentId || undefined, signal) : [],
      showTopology ? listEndpoints(undefined, signal) : [],
    ]);
    if (!isCurrentLoad()) return;
    const counts = new Map(nextServices.map(({ id }) => [id, 0]));
    const scopedDeployments = nextDeployments.filter(
      (deployment) => counts.has(deployment.serviceId) &&
        (!environmentId || deployment.environmentId === environmentId),
    );
    const serviceByDeployment = new Map(
      scopedDeployments.map(({ id, serviceId }) => [id, serviceId]),
    );
    const nextInstances: ServiceInstance[] = showTopology ? [] : visibleInstances;
    for (const instance of showTopology ? visibleInstances : []) {
      const serviceId = instance.serviceId ?? serviceByDeployment.get(instance.deploymentId);
      if (serviceId === undefined || !counts.has(serviceId) || environmentId && !environmentIdsForInstance(instance, nextDeployments).includes(environmentId)) continue;
      nextInstances.push(instance);
      counts.set(serviceId, (counts.get(serviceId) ?? 0) + 1);
    }
    const instanceIds = new Set(nextInstances.map(({ id }) => id));
    const nextEndpoints = visibleEndpoints.filter(({ instanceId }) => instanceIds.has(instanceId));
    setServices(nextStatus ? nextServices.map((service) => applyHealthSnapshot(service, nextStatus)) :
      showHealth ? nextServices.map((service) => ({ ...service, healthStatus: "Unknown" })) : nextServices);
    if (activeView !== "services") setHealthChecks(nextHealthChecks);
    const [nextIncidents, nextEvents, nextAvailability, nextPolicies] = operational;
    if (showIncidents) setIncidents(nextIncidents.status === "fulfilled" ? nextIncidents.value : []);
    if (showEvents) setEvents(nextEvents.status === "fulfilled" ? nextEvents.value : []);
    if (showAvailability) setAvailability(nextAvailability.status === "fulfilled" ? nextAvailability.value : {});
    if (showAlerts) {
      setNotificationChannels(nextChannels);
      setAlertPolicies(nextPolicies.status === "fulfilled" ? nextPolicies.value : []);
    }
    setDashboardErrors({
      health: showHealth && !nextStatus,
      incidents: nextIncidents.status === "rejected",
      events: nextEvents.status === "rejected",
      availability: nextAvailability.status === "rejected",
      policies: nextPolicies.status === "rejected",
    });
    const nextHealthStates = nextStatus ? healthStateViews(nextStatus) : [];
    setDeployments(scopedDeployments);
    setInstances(nextInstances);
    setEndpoints(nextEndpoints);
    setHealthStates(nextHealthStates);
    if (loadedCatalog.current === key) setCatalogRevision((current) => current + 1);
    loadedCatalog.current = key;
    setLoadedCatalogScope(environmentId);
    setInstanceCounts(counts);
    setDiscoveryNow(Date.now());
    setCatalogError("");
    setCatalogUnavailable(false);
    setLoading(false);
  }

  async function loadOperationalData(environmentId = selectedEnvironmentId, signal?: AbortSignal) {
    const [nextIncidents, nextEvents, nextAvailability] = await Promise.all([
      listIncidents({ environmentId: environmentId || undefined }, signal),
      listEvents({ environmentId: environmentId || undefined }, 100, signal),
      getAvailability({ environmentId: environmentId || undefined }, signal),
    ]);
    if (signal?.aborted || environmentId !== catalogScope.current) return;
    setIncidents(nextIncidents);
    setEvents(nextEvents);
    setAvailability(nextAvailability);
  }

  useEffect(() => {
    const request = loadCatalog();
    const load = catalogLoad.current;
    const sequence = loadSequence.current;
    void request.catch((err: unknown) => {
      if (load?.controller.signal.aborted || sequence !== loadSequence.current) return;
      setError(err instanceof Error ? err.message : "Failed to load catalog");
      setCatalogError(
        err instanceof Error ? err.message : "Failed to load catalog",
      );
      setCatalogUnavailable(true);
      setLoading(false);
    });
    return () => {
      if (catalogLoad.current?.key === load?.key) catalogLoad.current?.controller.abort();
    };
  }, [catalogRoute, selectedEnvironmentId]);

  useEffect(() => {
    if (!serviceChecksVisible) return;
    const controller = new AbortController();
    const { signal } = controller;
    void listHealthChecks(undefined, selectedEnvironmentId || undefined, signal).then((checks) => {
      if (!signal.aborted && selectedEnvironmentId === catalogScope.current) {
        setServiceMonitoring({ scope: selectedEnvironmentId, checks });
      }
    }).catch((err: unknown) => {
      if (!signal.aborted && selectedEnvironmentId === catalogScope.current) {
        setServiceMonitoring({
          scope: selectedEnvironmentId,
          checks: [],
          error: err instanceof Error ? err.message : "Health checks could not be loaded.",
        });
      }
    });
    return () => controller.abort();
  }, [serviceChecksVisible, selectedEnvironmentId, catalogRevision]);

  useEffect(() => {
    if (!environments.length || !(activeView === "dashboard" || activeView === "services" || activeView === "health" && healthRoute === "coverage")) return;
    const controller = new AbortController();
    let activePoll: AbortController | undefined;
    const refreshHealth = async () => {
      if (document.hidden || activePoll || controller.signal.aborted) return;
      const request = new AbortController();
      activePoll = request;
      const signal = request.signal;
      const environmentKey = environments.find(
        (item) => item.id === selectedEnvironmentId,
      )?.key;
      setDiscoveryNow(Date.now());
      const poll = discoveryPoll.current;
      const membership = poll?.environmentId === selectedEnvironmentId && poll.ids.length ? listServicesPage({
          ...(environmentKey ? { environment: environmentKey } : {}),
          ids: poll.ids.join(","),
          pageSize: String(poll.ids.length),
        }, signal).then(({ services: updates }) => {
          if (!signal.aborted && selectedEnvironmentId === catalogScope.current) {
            setServices((current) => mergeDiscoveryInsights(current, updates));
          }
        }).catch(() => undefined) : undefined;
      try {
        const snapshot = await getHealthStatus(environmentKey, signal);
        if (signal.aborted || controller.signal.aborted || selectedEnvironmentId !== catalogScope.current) return;
        setServices((current) => current.map((service) => applyHealthSnapshot(service, snapshot)));
        setHealthStates(healthStateViews(snapshot));
        setDashboardErrors((current) => current?.health ? { ...current, health: false } : current);
      } catch {
        if (signal.aborted || controller.signal.aborted || selectedEnvironmentId !== catalogScope.current) return;
        setServices((current) =>
          current.map((service) => ({ ...service, healthStatus: "Unknown", monitoring: undefined })),
        );
        setHealthStates([]);
        setDashboardErrors((current) => ({ ...current, health: true }));
      } finally {
        await membership;
        if (activePoll === request) activePoll = undefined;
      }
    };
    const visibility = () => {
      if (document.hidden) {
        activePoll?.abort();
        activePoll = undefined;
      } else void refreshHealth();
    };
    const timer = window.setInterval(refreshHealth, 30_000);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", visibility);
      activePoll?.abort();
      controller.abort();
    };
  }, [environments, selectedEnvironmentId, activeView, healthRoute]);

  useEffect(() => {
    if (!["dashboard", "events", "incidents", "services", "environments"].includes(activeView)) return;
    const controller = new AbortController();
    const source = new EventSource(
      eventStreamUrl({ environmentId: selectedEnvironmentId || undefined }),
    );
    let refreshTimer: number | undefined;
    let catalogChanged = false;
    let incidentsChanged = false;
    source.addEventListener("stream-reset", () => {
      if (controller.signal.aborted || selectedEnvironmentId !== catalogScope.current) return;
      if (activeView === "events" || activeView === "dashboard") {
        void listEvents({ environmentId: selectedEnvironmentId || undefined }, 100, controller.signal).then((history) => {
          if (!controller.signal.aborted && selectedEnvironmentId === catalogScope.current)
            setEvents((current) => [...current.filter((event) => !history.some(({ id }) => id === event.id)), ...history].slice(0, 100));
        }).catch(() => undefined);
      }
      if (activeView === "services" || activeView === "environments") void liveCatalogLoad.current().catch(() => undefined);
    });
    source.addEventListener("registry-event", (message) => {
      const event = JSON.parse((message as MessageEvent).data) as EventRecord;
      if (activeView === "events" || activeView === "dashboard") {
        setEvents((current) => [event, ...current.filter((previous) => previous.id !== event.id)].slice(0, 100));
      }
      catalogChanged ||= (activeView === "services" || activeView === "environments" || activeView === "dashboard") &&
        (!event.type || /^(catalog|service|deployment|instance|endpoint|environment)\./.test(event.type) || event.type === "registry.reassigned");
      incidentsChanged ||= (activeView === "dashboard" || activeView === "incidents") && Boolean(event.type?.startsWith("incident."));
      if (!catalogChanged && !incidentsChanged) return;
      if (refreshTimer !== undefined || selectedEnvironmentId !== catalogScope.current) return;
      refreshTimer = window.setTimeout(() => {
        refreshTimer = undefined;
        const refreshCatalogData = catalogChanged;
        const refreshIncidents = incidentsChanged;
        catalogChanged = incidentsChanged = false;
        if (selectedEnvironmentId !== catalogScope.current || controller.signal.aborted) return;
        if (refreshCatalogData) void liveCatalogLoad.current().catch(() => undefined);
        else if (refreshIncidents)
          void loadOperationalData(selectedEnvironmentId, controller.signal).catch(() => undefined);
      }, 250);
    });
    return () => {
      controller.abort();
      window.clearTimeout(refreshTimer);
      source.close();
    };
  }, [selectedEnvironmentId, activeView]);

  useEffect(() => {
    setServicePage(1);
  }, [
    selectedEnvironmentId,
    serviceHealthFilter,
    discoveryActivity,
    serviceSearch,
    preferredServiceSort,
    serviceTagFilter,
    categoryIds,
    groupByCategory,
    categoryOrder,
  ]);

  useEffect(() => {
    setServicePage((current) => Math.min(current, servicePageCount));
  }, [servicePageCount]);

  useEffect(() => {
    setSelectedBulkServiceIds((current) => (current.length ? [] : current));
  }, [
    activeView,
    selectedEnvironmentId,
    serviceHealthFilter,
    discoveryActivity,
    serviceSearch,
    preferredServiceSort,
    serviceSort,
    serviceTagFilter,
    categoryIds,
    groupByCategory,
    categoryOrder,
    currentServicePage,
  ]);

  useEffect(() => {
    setSelectedBulkServiceIds((current) =>
      current.every((id) => visibleServiceIds.has(id))
        ? current
        : current.filter((id) => visibleServiceIds.has(id)),
    );
  }, [visibleServiceIds]);

  useEffect(() => {
    const handlePopState = () => {
      const path = parseApplicationPath(window.location.pathname);
      setActiveView(
        !canAdmin && (path.view === "alerts" || path.view === "security" || path.view === "network" || path.view === "settings" || path.view === "agents" || path.view === "execution-queue")
          ? "dashboard"
          : path.view,
      );
      setHealthRoute(healthRouteFor(window.location.pathname));
      setMonitorId(monitorIdFor(window.location.pathname));
      setHealthNavigationRevision((value) => value + 1);
      if (path.view === "health") {
        const environment = readServiceEnvironment();
        if (environment !== catalogScope.current) void handleEnvironmentChange(environment);
      }
      if (path.view === "services") {
        const environment = readServiceEnvironment();
        if (environment !== catalogScope.current) void handleEnvironmentChange(environment);
        const categories = readCategoryFilters();
        setCategoryIds((current) => current.join(",") === categories.join(",") ? current : categories);
      }
      setServiceDetailOpen(Boolean(path.serviceId));
      if (path.serviceId) setSelectedServiceId(path.serviceId);
      else if (path.view === "services" && explorerSelection.current) {
        setSelectedServiceId(explorerSelection.current);
      }
      setServiceTab(path.serviceTab);
      setRelationshipDirection(readRelationshipDirection());
    };
    window.addEventListener("popstate", handlePopState);
    return () => window.removeEventListener("popstate", handlePopState);
  }, []);

  useEffect(() => {
    if ((activeView === "security" || activeView === "network" || activeView === "settings" || activeView === "service-status") &&
      parseApplicationPath(window.location.pathname).view === activeView) return;
    const nextPath =
      activeView === "health"
        ? `/health/${healthRoute}${healthRoute === "monitors" && monitorId ? "/" + encodeURIComponent(monitorId) : ""}`
        : applicationPath(
            activeView,
            serviceDetailOpen ? selectedServiceId : "",
            serviceTab,
          );
    if (activeView === "services") {
      const href = serviceHref(serviceDetailOpen ? selectedServiceId : "", serviceTab);
      if (window.location.pathname + window.location.search !== href) window.history.replaceState({}, "", href);
    } else if (window.location.pathname !== nextPath) {
      window.history.replaceState({}, "", nextPath + (activeView === "health" ? window.location.search : ""));
    }
  }, [
    activeView,
    selectedServiceId,
    serviceDetailOpen,
    serviceTab,
    relationshipDirection,
    healthRoute,
    monitorId,
    categoryIds,
    selectedEnvironmentId,
  ]);

  function serviceHref(id = "", tab: ServiceTabPath = "overview", direction = relationshipDirection, environment = selectedEnvironmentId) {
    const query = new URLSearchParams();
    if (categoryIds.length) query.set("categoryIds", categoryIds.join(","));
    if (environment) query.set("environmentId", environment);
    if (id && tab === "relationships" && direction === "dependencies") query.set("direction", "outgoing");
    return applicationPath("services", id, tab) + (query.size ? "?"+query : "");
  }

  function navigateHealthResults(
    serviceId?: string,
    checkId?: string,
    instanceId?: string,
    environmentId = selectedEnvironmentId,
  ) {
    const params = new URLSearchParams();
    if (serviceId) params.set("serviceId", serviceId);
    if (checkId) params.set("checkId", checkId);
    if (instanceId) params.set("instanceId", instanceId);
    if (environmentId) params.set("environmentId", environmentId);
    navigateHealth("results", params, "", environmentId,
      monitorId && activeView === "health" ? window.location.pathname + window.location.search : undefined);
  }

  function navigateHealth(view: HealthView, params = new URLSearchParams(), detailId = "", environmentId = selectedEnvironmentId, returnTo?: string) {
    if (environmentId) params.set("environmentId", environmentId);
    else params.delete("environmentId");
    const href = "/health/" + view + (detailId ? "/" + encodeURIComponent(detailId) : "") + (params.size ? "?" + params : "");
    if (window.location.pathname + window.location.search !== href) window.history.pushState({ returnTo }, "", href);
    setHealthRoute(view);
    setMonitorId(detailId);
    setHealthNavigationRevision((value) => value + 1);
    setActiveView("health");
    setServiceDetailOpen(false);
    if (environmentId !== catalogScope.current) void handleEnvironmentChange(environmentId);
  }

  function navigateTo(view: ActiveView) {
    if (!canAdmin && (view === "alerts" || view === "security" || view === "network" || view === "settings" || view === "agents" || view === "execution-queue")) return;
    if (view==="categories" && !categoryPermissions.read) return;
    if (view === "health") { navigateHealth("monitors"); return; }
    setHealthRoute("monitors");
    setMonitorId("");
    setActiveView(view);
    if (view === "services") restoreExplorer();
    else setServiceDetailOpen(false);
    const nextPath = view === "services" ? serviceHref() : applicationPath(view, "", serviceTab);
    if (window.location.pathname + window.location.search !== nextPath) {
      window.history.pushState({}, "", nextPath);
    }
  }

  function selectExplorerService(id: string) {
    explorerSelection.current = id;
    setSelectedServiceId(id);
  }

  function openService(id: string, tab: ServiceTabPath = "overview", direction = relationshipDirection, environment = selectedEnvironmentId) {
    if (!serviceDetailOpen && activeView === "services") {
      explorerSelection.current = selectedServiceId;
    }
    setSelectedServiceId(id);
    setServiceDetailOpen(true);
    setServiceTab(tab);
    setRelationshipDirection(direction);
    setActiveView("services");
    const href = serviceHref(id, tab, direction, environment);
    if (window.location.pathname + window.location.search !== href) {
      window.history.pushState({}, "", href);
    }
  }

  function selectServiceTab(tab: ServiceTabPath, direction?: RelationshipDirection) {
    if (selectedServiceId) openService(selectedServiceId, tab, direction);
  }

  useEffect(() => {
    if (!catalogReady || serviceDetailOpen || activeView !== "services") return;
    if (!initialServiceSelection.current) {
      if (serverDiscoveryCatalog && !currentServerPage) return;
      initialServiceSelection.current = true;
      if (!selectedServiceId || !services.some(({ id }) => id === selectedServiceId)) {
        selectExplorerService(visibleServices[0]?.id ?? "");
        return;
      }
    }
    if (selectedServiceId && !services.some(({ id }) => id === selectedServiceId)) {
      selectExplorerService("");
    }
  }, [activeView, catalogReady, currentServerPage, selectedServiceId, serverDiscoveryCatalog, serviceDetailOpen, services, visibleServices]);

  async function navigateServiceHealth(serviceId: string, environmentId: string) {
    if (environmentId !== selectedEnvironmentId) void handleEnvironmentChange(environmentId);
    setHealthRoute("monitors");
    setMonitorId("");
    openService(serviceId, "health", relationshipDirection, environmentId);
  }

  function navigateServiceInstances(serviceId: string, environmentId: string) {
    if (environmentId !== selectedEnvironmentId) void handleEnvironmentChange(environmentId);
    openService(serviceId, "instances", relationshipDirection, environmentId);
  }

  useEffect(() => {
    if (showAddRuntime) return;
    const defaultId = selectedEnvironmentId || environments.find(({ enabled }) => enabled)?.id;
    setRegistrationForm((current) => ({ ...current, environmentIds: defaultId ? [defaultId] : [] }));
  }, [environments, selectedEnvironmentId, showAddRuntime]);

  const showsServiceAvailability = !serviceDetailOpen || serviceTab === "overview" || serviceTab === "health";
  const hasSelectedService = catalogReady && services.some(({ id }) => id === selectedServiceId);
  const availabilityKey = JSON.stringify([selectedServiceId, selectedEnvironmentId, serviceAvailabilityRetry]);
  const currentServiceAvailability = serviceAvailability?.key === availabilityKey ? serviceAvailability : undefined;
  useEffect(() => {
    if (!hasSelectedService || activeView !== "services" || !showsServiceAvailability) return;
    const controller = new AbortController();
    void getAvailability({
      environmentId: selectedEnvironmentId || undefined,
      serviceId: selectedServiceId,
    }, controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) {
          setServiceAvailability({ key: availabilityKey, value, state: "ready" });
        }
      })
      .catch(() => { if (!controller.signal.aborted) setServiceAvailability({ key: availabilityKey, state: "error" }); });
    return () => {
      controller.abort();
    };
  }, [activeView, selectedEnvironmentId, selectedServiceId, showsServiceAvailability, availabilityKey, hasSelectedService]);

  async function refreshCatalog(environmentId = selectedEnvironmentId) {
    setError("");
    setCatalogError("");
    setRefreshing(true);
    try {
      await loadCatalog(environmentId);
    } catch (err) {
      if (environmentId !== catalogScope.current || err instanceof DOMException && err.name === "AbortError") return;
      const message =
        err instanceof Error ? err.message : "Failed to load catalog";
      setCatalogError(message);
      if (activeView !== "services") setError(message);
    } finally {
      setRefreshing(false);
    }
  }

  async function handleEnvironmentChange(environmentId: string) {
    catalogScope.current = environmentId;
    setSelectedEnvironmentId(environmentId);
    setServicePage(1);
    await refreshCatalog(environmentId);
  }

  function requestDeletion(
    title: string,
    description: string,
    run: () => Promise<void>,
  ) {
    setConfirmationError("");
    setConfirmation({ title, description, run });
  }

  function reviewHealthDependencies(title: string, filter: Record<string, string>) {
    setConfirmationError("");
    setConfirmation({
      title,
      description: "Edit the associated checks to change their targets, or delete the checks. Then retry Registry deletion.",
      confirmLabel: "Review health checks",
      run: async () => {
        navigateHealth("monitors", new URLSearchParams(filter));
      },
    });
  }

  async function confirmDeletion() {
    if (!confirmation || confirming) return;
    setConfirmationError("");
    setConfirming(true);
    try {
      await confirmation.run();
      setConfirmation(undefined);
    } catch (err) {
      setConfirmationError(
        err instanceof Error ? err.message : "Deletion failed.",
      );
    } finally {
      setConfirming(false);
    }
  }

  async function handleLogout() {
    await onLogout();
  }

  async function handleCreateService(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSavingService(true);
    setError("");
    try {
      const {technologyId, ...details} = serviceForm;
      const service = await createService({ ...details, ...(technologyId ? {metadata: {[serviceTechnologyMetadataKey]: technologyId}} : {}) });
      setServiceForm({ name: "", displayName: "", description: "", categoryId:undefined, technologyId: "" });
      setShowCreateService(false);
      notify.success("Service created", service.displayName || service.name);
      await refreshCatalog();
      if (serviceDetailOpen) openService(service.id);
      else selectExplorerService(service.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create service");
    } finally {
      setSavingService(false);
    }
  }

  async function handleUpdateService(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const current = services.find((service) => service.id === editingServiceId);
    if (!current) {
      return;
    }
    setSavingService(true);
    setError("");
    try {
      const metadata = { ...current.metadata };
      if (serviceEditForm.technologyId) metadata[serviceTechnologyMetadataKey] = serviceEditForm.technologyId;
      else delete metadata[serviceTechnologyMetadataKey];
      const service = await updateService({
        id: current.id,
        displayName: serviceEditForm.displayName,
        description: serviceEditForm.description,
        tags: current.tags ?? {},
        metadata,
        ...(categoryPermissions.assign && serviceEditForm.categoryId && serviceEditForm.categoryId !== current.categoryId
          ? {categoryId:serviceEditForm.categoryId} : {}),
      });
      setSelectedServiceId(service.id);
      setEditingServiceId("");
      notify.success("Service updated", service.displayName || service.name);
      await refreshCatalog();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update service");
    } finally {
      setSavingService(false);
    }
  }

  async function handleDeleteService(service: Service) {
    const instanceIDs = new Set(instances.filter((instance) =>
      instance.serviceId === service.id || deployments.some((deployment) => deployment.id === instance.deploymentId && deployment.serviceId === service.id)
    ).map((instance) => instance.id));
    let checks: HealthCheck[];
    try {
      checks = await listHealthChecks(undefined, selectedEnvironmentId || undefined);
    } catch (err) {
      if (selectedEnvironmentId === catalogScope.current)
        setError(err instanceof Error ? err.message : "Health checks could not be loaded.");
      return;
    }
    if (selectedEnvironmentId !== catalogScope.current) return;
    if (checks.some((check) => instanceIDs.has(check.instanceId))) {
      reviewHealthDependencies("Health checks use this service", { serviceId: service.id });
      return;
    }
    requestDeletion(
      `Delete ${service.displayName || service.name}?`,
      "This removes the service from the registry.",
      async () => {
        await deleteService(service.id);
        setEditingServiceId("");
        setSelectedBulkServiceIds((current) =>
          current.filter((id) => id !== service.id),
        );
        notify.success("Service deleted", service.displayName || service.name);
        await refreshCatalog();
      },
    );
  }

  async function handleUpdateInstance(event: FormEvent<HTMLFormElement>, endpointChanges?: InstanceEndpointChange[]) {
    event.preventDefault();
    if (!editingInstanceId) {
      return;
    }
    if (!instanceEditForm.environmentIds.length) {
      setError("Select at least one environment.");
      return;
    }
    const current = instances.find(
      (instance) => instance.id === editingInstanceId,
    );
    const primary = instanceEditForm.primary === null ? undefined : {
      allEnvironments: true as const,
      enabled: instanceEditForm.primary,
    };
    setSavingRuntimeEdit(true);
    setError("");
    try {
      await updateInstance({
        id: editingInstanceId,
        primary,
        endpointChanges,
        name: instanceEditForm.name !== current?.name ? instanceEditForm.name.trim() : undefined,
        ...(current && JSON.stringify(environmentIdsForInstance(current, deployments)) !== JSON.stringify(instanceEditForm.environmentIds) ? { environments: { environmentIds: instanceEditForm.environmentIds } } : {}),
        address: instanceEditForm.address,
        port: current?.port ?? 0,
        description: instanceEditForm.description,
        enabled: instanceEditForm.enabled,
        tags: current?.tags ?? {},
        metadata: current?.metadata ?? {},
      });
      await refreshCatalog();
      setEditingInstanceId("");
      notify.success(primary ? (primary.enabled ? "Primary instance assigned" : "Primary instance cleared") : "Instance updated");
    } catch (err) {
      setError(
        err instanceof Error ? err.message : "Failed to update instance",
      );
    } finally {
      setSavingRuntimeEdit(false);
    }
  }

  async function handleDeleteInstance(instance: ServiceInstance) {
    const relatedEndpoints = endpoints.filter(
      (endpoint) => endpoint.instanceId === instance.id,
    ).length;
    const relatedChecks = scopedMonitoring?.checks.filter(
      (check) => check.instanceId === instance.id,
    ).length;
    if (relatedChecks) {
      reviewHealthDependencies("Health checks use this instance", { instanceId: instance.id });
      return;
    }
    requestDeletion(
      `Delete instance ${instance.name}?`,
      `This removes the instance and ${pluralize(relatedEndpoints, "endpoint")} from the registry.`,
      async () => {
        await deleteInstance(instance.id);
        notify.success("Instance deleted", instance.name);
        await refreshCatalog();
      },
    );
  }

  async function saveRegisteredEndpoint(instanceId: string, value: EndpointFormValue, id?: string) {
    const name = value.name.trim();
    try {
      if (id) await updateEndpoint({ ...value, name, id });
      else await createEndpoint({ ...value, name, instanceId });
      await loadCatalog(selectedEnvironmentId);
    } catch (error) {
      throw new Error(endpointMutationError(error, name));
    }
  }

  function startEditHealthCheck(check: HealthCheck) {
    setEditingHealthCheckId(check.id);
  }

  function handleDeleteHealthCheck(check: HealthCheck) {
    requestDeletion(
      `Delete health check ${check.name}?`,
      "This removes the health check configuration.",
      async () => {
        await deleteHealthCheck(check.id);
        notify.success("Health check deleted", check.name);
        if (monitorIdFor(window.location.pathname) === check.id) navigateHealth("monitors", new URLSearchParams(window.location.search));
        await refreshCatalog();
      },
    );
  }

  async function handleDeleteEndpoint(endpoint: Endpoint) {
    const relatedChecks = scopedMonitoring?.checks.filter(
      (check) => check.endpointId === endpoint.id,
    ).length;
    if (relatedChecks) {
      reviewHealthDependencies("Health checks use this endpoint", { endpointId: endpoint.id });
      return;
    }
    requestDeletion(
      `Delete endpoint ${endpoint.name}?`,
      "This removes the endpoint from the registry.",
      async () => {
        await deleteEndpoint(endpoint.id);
        notify.success("Endpoint deleted", endpoint.name);
        await refreshCatalog();
      },
    );
  }

  async function handleRegisterInstance(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const serviceId = selectedServiceId;
    if (!serviceId) {
      return;
    }
    const endpointErrors = validateEndpointCollection(
      registrationForm.endpoints,
    );
    if (
      !registrationForm.environmentIds[0] ||
      !registrationForm.name.trim() ||
      !registrationForm.address.trim()
    ) {
      setError("Choose an environment and enter instance details.");
      return;
    }
    if (endpointErrors.some((errors) => Object.keys(errors).length)) {
      setError("Check the endpoint fields before adding this instance.");
      return;
    }
    setSavingRegistration(true);
    setError("");
    try {
      const service = services.find((item) => item.id === serviceId);
      const environment = environments.find(
        (item) => item.id === registrationForm.environmentIds[0],
      );
      if (!service || !environment)
        throw new Error("Choose an available service and environment.");
      const registration = await registerServiceInstance({
        service: service.name,
        environment: environment.key,
        environments: registrationForm.environmentIds.map((id) => environments.find((item) => item.id === id)?.key ?? id),
        instance: {
          name: registrationForm.name.trim(),
          address: registrationForm.address.trim(),
          description: registrationForm.description,
          enabled: registrationForm.enabled,
          ...(registrationForm.primary !== null ? { primary: registrationForm.primary, primaryAllEnvironments: true } : {}),
        },
        endpoints: registrationForm.endpoints.map((endpoint) => ({
          name: endpoint.name.trim(),
          kind: endpoint.kind,
          port: endpoint.port,
          path: endpoint.path,
          enabled: endpoint.enabled,
          primary: endpoint.primary,
        })),
      });

      setRegistrationForm((current) => ({
        ...current,
        name: "",
        address: "",
        description: "",
        endpoints: [newRegistrationEndpoint()],
        primary: null,
        enabled: true,
      }));

      openService(serviceId, "instances");
      if (!registration.instance) {
        throw new Error("Registration returned no instance");
      }
      setRegisteredRuntime({
        name: registration.instance.name,
        address: registration.instance.address,
        instanceId: registration.instance.id,
        enabled: registration.instance.enabled ?? registrationForm.enabled,
        endpoints: registration.endpoints ?? [],
      });
      notify.success(
        `Instance added successfully: ${registration.instance.name}.`,
      );
      await refreshCatalog();
    } catch (err) {
      setError(
        err instanceof Error ? err.message : "Failed to register service",
      );
    } finally {
      setSavingRegistration(false);
    }
  }

  function closeRuntimeDialog() {
    setShowAddRuntime(false);
    setRegisteredRuntime(null);
    setRegistrationForm((current) => ({
      ...current,
      name: "",
      address: "",
      description: "",
      endpoints: [newRegistrationEndpoint()],
      primary: null,
      enabled: true,
    }));
  }

  async function handleDeleteSelectedServices() {
    if (!canWriteCatalog || visibleBulkServiceIds.length === 0) {
      return;
    }
    const targets = services.filter((service) =>
      visibleBulkServiceIds.includes(service.id),
    );
    requestDeletion(
      `Delete ${pluralize(targets.length, "selected service")}?`,
      targets.map((service) => service.displayName || service.name).join(", "),
      async () => {
        setBulkActionRunning(true);
        try {
          const results = await Promise.allSettled(
            targets.map((service) => deleteService(service.id)),
          );
          const removed = targets.filter(
            (_, index) => results[index].status === "fulfilled",
          );
          setSelectedBulkServiceIds((current) =>
            current.filter(
              (id) => !removed.some((service) => service.id === id),
            ),
          );
          if (removed.length)
            notify.success(`Deleted ${pluralize(removed.length, "service")}`);
          await refreshCatalog();
          const remaining = targets.filter(
            (_, index) => results[index].status === "rejected",
          );
          targets.splice(0, targets.length, ...remaining);
          if (remaining.length)
            throw new Error(
              `Could not delete: ${remaining.map((service) => service.displayName || service.name).join(", ")}.`,
            );
        } finally {
          setBulkActionRunning(false);
        }
      },
    );
  }

  async function handleCopySelectedServiceIds() {
    if (!canReadCatalog || visibleBulkServiceIds.length === 0) {
      return;
    }
    setError("");
    try {
      await navigator.clipboard.writeText(visibleBulkServiceIds.join(","));
      notify.success("Selected service IDs copied.");
    } catch (err) {
      setError(
        err instanceof Error ? err.message : "Failed to copy service IDs",
      );
    }
  }

  function toggleBulkService(id: string) {
    setSelectedBulkServiceIds((current) =>
      current.includes(id)
        ? current.filter((item) => item !== id)
        : [...current, id],
    );
  }

  function selectVisibleServices() {
    setSelectedBulkServiceIds(visibleServices.map(({ id }) => id));
  }

  async function handleRunHealthCheck(id: string) {
    if (!id) {
      return;
    }
    setError("");
    try {
      await runHealthCheck(id);
      await loadCatalog(selectedEnvironmentId);
    } catch (err) {
      setError(
        err instanceof Error ? err.message : "Failed to run health check",
      );
    }
  }

  async function handleVerifyIncident(id: string) {
    setResolvingIncidentId(id);
    setError("");
    setIncidentActionMessage("");
    try {
      const response = await verifyIncidentRecovery(id);
      if (parseApplicationPath(window.location.pathname).view !== "services")
        await loadOperationalData(selectedEnvironmentId);
      if (response.recovered)
        notify.success("Recovery verified. The Incident has been resolved.");
      else
        setIncidentActionMessage(
          `Condition still present. ${response.reason || "The latest verification failed."}`,
        );
    } catch (err) {
      setError(
        err instanceof Error ? err.message : "Failed to verify recovery",
      );
    } finally {
      setResolvingIncidentId("");
    }
  }

  async function handleResolveIncidentManually(id: string, note: string) {
    setResolvingIncidentId(id);
    setError("");
    setIncidentActionMessage("");
    try {
      await resolveIncidentManually(id, note);
      if (parseApplicationPath(window.location.pathname).view !== "services")
        await loadOperationalData(selectedEnvironmentId);
      notify.success("Incident resolved manually.");
      return true;
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : "Failed to resolve incident manually",
      );
      return false;
    } finally {
      setResolvingIncidentId("");
    }
  }

  async function handleCreateChannel(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSavingChannel(true);
    setError("");
    try {
      const configuration =
        channelForm.type === "webhook"
          ? compactMap({ url: channelForm.url })
          : compactMap({
              smtp_host: channelForm.smtpHost,
              smtp_port: channelForm.smtpPort,
              from: channelForm.from,
              to: channelForm.to,
            });
      if (editingChannelId) {
        const current = notificationChannels.find(
          (channel) => channel.id === editingChannelId,
        );
        await updateNotificationChannel({
          id: editingChannelId,
          name: channelForm.name,
          enabled: current?.enabled ?? true,
          description: channelForm.description,
          configuration,
          retryPolicy: current?.retryPolicy ?? {},
          tags: current?.tags ?? {},
        });
      } else {
        await createNotificationChannel({
          type: channelForm.type,
          name: channelForm.name,
          enabled: true,
          description: channelForm.description,
          configuration,
          retryPolicy: {},
          tags: {},
        });
      }
      setChannelForm({
        type: "webhook",
        name: "",
        description: "",
        url: "",
        smtpHost: "",
        smtpPort: "587",
        from: "",
        to: "",
      });
      setEditingChannelId("");
      notify.success(editingChannelId ? "Channel updated" : "Channel created");
      await refreshCatalog();
      return true;
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : "Failed to create notification channel",
      );
      return false;
    } finally {
      setSavingChannel(false);
    }
  }

  async function handleCreatePolicy(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSavingPolicy(true);
    setError("");
    try {
      if (editingPolicyId) {
        const current = alertPolicies.find(
          (policy) => policy.id === editingPolicyId,
        );
        await updateAlertPolicy({
          id: editingPolicyId,
          enabled: current?.enabled ?? true,
          notifyOn: splitCSV(policyForm.notifyOn),
          cooldownMinutes: policyForm.cooldownMinutes,
          sendRecoveryNotification: policyForm.sendRecoveryNotification,
          filters: current?.filters ?? {},
          channelIds: splitCSV(policyForm.channelIds),
        });
      } else {
        await createAlertPolicy({
          deploymentId: policyForm.deploymentId,
          environmentId: policyForm.environmentId || selectedEnvironmentId,
          enabled: true,
          notifyOn: splitCSV(policyForm.notifyOn),
          cooldownMinutes: policyForm.cooldownMinutes,
          sendRecoveryNotification: policyForm.sendRecoveryNotification,
          filters: {},
          channelIds: splitCSV(policyForm.channelIds),
        });
      }
      setPolicyForm({
        environmentId: "",
        deploymentId: "",
        notifyOn: "unhealthy,recovered",
        cooldownMinutes: 15,
        sendRecoveryNotification: true,
        channelIds: "",
      });
      setEditingPolicyId("");
      notify.success(editingPolicyId ? "Policy updated" : "Policy created");
      await refreshCatalog();
      return true;
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create policy");
      return false;
    } finally {
      setSavingPolicy(false);
    }
  }

  async function handleTestChannel(id: string) {
    setTestingChannelId(id);
    setError("");
    try {
      await testNotificationChannel(id);
      notify.success("Test notification sent.");
    } catch (err) {
      setError(
        err instanceof Error ? err.message : "Failed to test notification",
      );
    } finally {
      setTestingChannelId("");
    }
  }

  function editPolicy(policy: AlertPolicy) {
    setEditingPolicyId(policy.id);
    setPolicyForm({
      environmentId: policy.environmentId ?? "",
      deploymentId: policy.deploymentId ?? "",
      notifyOn: policy.notifyOn?.join(",") || "unhealthy,recovered",
      cooldownMinutes: policy.cooldownMinutes,
      sendRecoveryNotification: policy.sendRecoveryNotification,
      channelIds: policy.channelIds?.join(",") ?? "",
    });
  }

  function editChannel(channel: NotificationChannel) {
    setEditingChannelId(channel.id);
    setChannelForm({
      type: channel.type,
      name: channel.name,
      description: channel.description ?? "",
      url: channel.configuration?.url ?? "",
      smtpHost: channel.configuration?.smtp_host ?? "",
      smtpPort: channel.configuration?.smtp_port ?? "587",
      from: channel.configuration?.from ?? "",
      to: channel.configuration?.to ?? "",
    });
  }

  function cancelPolicyEdit() {
    setEditingPolicyId("");
    setPolicyForm({
      environmentId: "",
      deploymentId: "",
      notifyOn: "unhealthy,recovered",
      cooldownMinutes: 15,
      sendRecoveryNotification: true,
      channelIds: "",
    });
  }

  function cancelChannelEdit() {
    setEditingChannelId("");
    setChannelForm({
      type: "webhook",
      name: "",
      description: "",
      url: "",
      smtpHost: "",
      smtpPort: "587",
      from: "",
      to: "",
    });
  }

  void savingRuntimeEdit;
  void selectedEnvironment;
  void selectedEnvironmentInstances;
  void selectedServiceInstanceById;
  void RuntimeTopology;
  void handleUpdateInstance;
  void handleDeleteInstance;
  void handleDeleteEndpoint;

  const operationalProps = {
    loading,
    environments,
    services,
    deployments,
    instances,
    incidents,
    filteredIncidents,
    selectedIncident,
    events,
    filteredEvents,
    availability,
    healthChecksCount: healthChecks.length,
    healthChecks,
    healthStates,
    instanceCounts,
    alertPolicies,
    notificationChannels,
    selectedEnvironmentId,
    incidentStateFilter,
    incidentSearch,
    eventTypeFilter,
    eventResourceFilter,
    eventSearch,
    eventTypes,
    eventResourceTypes,
    alertsSection,
    policyForm,
    channelForm,
    editingPolicyId,
    editingChannelId,
    savingPolicy,
    savingChannel,
    testingChannelId,
    resolvingIncidentId,
    incidentActionMessage,
    error,
    onIncidentStateFilter: setIncidentStateFilter,
    onIncidentSearch: setIncidentSearch,
    onEventTypeFilter: setEventTypeFilter,
    onEventResourceFilter: setEventResourceFilter,
    onEventSearch: setEventSearch,
    onAlertsSection: setAlertsSection,
    canDeleteEnvironment,
    onEnvironmentDeleted: async (id:string)=>{
      clearRemovedEnvironment(id);
      setEnvironments(current=>current.filter(e=>e.id!==id));
      setServicePage(1);
      const scope=selectedEnvironmentId===id?"":selectedEnvironmentId;
      await loadCatalog(scope);
    },
    onEnvironmentSaved: async (environment: Environment, created: boolean) => {
      const scope = created ? environment.id : selectedEnvironmentId;
      if (created) {
        catalogScope.current = scope;
        setSelectedEnvironmentId(scope);
      }
      await loadCatalog(scope);
    },
    onViewEnvironmentServices: async (environmentId: string) => {
      await handleEnvironmentChange(environmentId);
      navigateTo("services");
    },
    onPolicyForm: setPolicyForm,
    onChannelForm: setChannelForm,
    onCreatePolicy: handleCreatePolicy,
    onCreateChannel: handleCreateChannel,
    onCancelPolicy: cancelPolicyEdit,
    onCancelChannel: cancelChannelEdit,
    onEditPolicy: editPolicy,
    onEditChannel: editChannel,
    onTestChannel: (id: string) => {
      void handleTestChannel(id);
    },
    onVerifyIncident: (id: string) => {
      void handleVerifyIncident(id);
    },
    onResolveIncidentManually: handleResolveIncidentManually,
    onSelectedIncident: setSelectedIncidentId,
    onViewChange: (
      view: "environments" | "services" | "incidents" | "alerts" | "events",
    ) => navigateTo(view),
    onSelectService: (id: string) => openService(id),
  };

  const hideWorkspace =
    (loading || catalogUnavailable) &&
    activeView !== "services" &&
    activeView !== "security" && activeView !== "network" &&
    activeView !== "settings" && activeView !== "agents" &&
    activeView !== "categories" && activeView !== "service-status" &&
    activeView !== "health";
  const displayedError = error || (dashboardErrors?.health && activeView === "services" ? "Current health is unavailable." : "");

  return (
    <PolicyAccess.Provider value={canAdmin ? {environments,services} : null}>
    <AppShell
      canAdmin={canAdmin}
      canReadCategories={categoryPermissions.read}
      activeView={activeView}
      contextualActionsEnabled={!hideWorkspace}
      context={
        activeView === "services" && serviceDetailOpen
          ? services.find((service) => service.id === selectedServiceId)
              ?.displayName ||
            services.find((service) => service.id === selectedServiceId)?.name
          : undefined
      }
      contextSection={activeView === "services" && serviceDetailOpen && hasSelectedService
        ? serviceSections[serviceTab]
        : undefined}
      onContextNavigate={activeView === "services" && serviceDetailOpen ? () => selectServiceTab("overview") : undefined}
      contextHref={activeView === "services" && serviceDetailOpen ? serviceHref(selectedServiceId) : undefined}
      darkMode={darkMode}
      environments={environments}
      refreshing={refreshing}
      selectedEnvironmentId={selectedEnvironmentId}
      onEnvironmentChange={(environmentId) => {
        if (activeView === "health") {
          const params = new URLSearchParams(window.location.search);
          for (const field of ["environmentId", "instanceId", "endpointId", "checkId", "serviceId", "pageToken", "page"]) params.delete(field);
          navigateHealth(healthRoute, params, "", environmentId);
          return;
        }
        return handleEnvironmentChange(environmentId);
      }}
      onRefresh={() => {
        if (activeView === "health") setHealthResultsRefresh((current) => current + 1);
        if (activeView==="categories") setCategoryReload((value)=>value+1);
        else if (activeView === "agents") setAgentRefreshRevision(value => value + 1);
        else void refreshCatalog();
      }}
      onLogout={() => {
        void handleLogout();
      }}
      onToggleDarkMode={() => {
        localStorage.setItem("alauda.theme", darkMode ? "light" : "dark");
        setDarkMode(!darkMode);
      }}
      onViewChange={navigateTo}
    >
      <Toaster />
      {confirmation ? (
        <ConfirmationDialog
          {...confirmation}
          pending={confirming}
          error={confirmationError}
          onCancel={() => setConfirmation(undefined)}
          onConfirm={() => void confirmDeletion()}
        />
      ) : null}
      {displayedError &&
      !healthResultsRoute &&
      activeView !== "categories" &&
      !(activeView === "services" && displayedError === catalogError) ? (
        <Alert tone="danger" title={displayedError}>
          {!services.length || displayedError.includes("unavailable") ? (
            <FormButton
              onClick={() => void refreshCatalog()}
              disabled={refreshing}
            >
              Retry
            </FormButton>
          ) : null}
        </Alert>
      ) : null}

      {loading && hideWorkspace ? <LoadingState /> : null}
      <div hidden={hideWorkspace} className="alauda-view">
        {activeView === "dashboard" ? (
          <OperationalWorkspace
            {...operationalProps}
            view="dashboard"
            loading={!catalogReady}
            canViewAlerts={canAdmin}
            dashboardErrors={dashboardErrors}
            onDashboardServices={(categoryId, health) => {
              setServiceSearch("");
              setServiceTagFilter("");
              setDiscoveryActivity("all");
              setServiceHealthFilter(health ?? "all");
              setCategoryIds(categoryId ? [categoryId] : []);
              navigateTo("services");
            }}
          />
        ) : activeView === "services" ? (
          <ServicesWorkspace
            onHealthSaved={() => loadCatalog(selectedEnvironmentId)}
            onHealthResults={navigateHealthResults}
            onHealthChecks={(serviceId) => navigateHealth("monitors", new URLSearchParams({ serviceId }))}
            error={error}
            environments={environments}
            services={catalogReady ? services : []}
            deployments={deployments}
            instances={instances}
            endpoints={endpoints}
            healthChecks={scopedMonitoring?.checks ?? []}
            healthChecksLoading={serviceChecksVisible && !scopedMonitoring}
            healthChecksError={scopedMonitoring?.error}
            healthStates={healthStates}
            operationalProps={operationalProps}
            onVerifyIncident={handleVerifyIncident}
            canResolveIncidents={canResolveIncidents}
            availability={currentServiceAvailability?.value ?? {}}
            availabilityState={currentServiceAvailability?.state ?? "loading"}
            onRetryAvailability={() => setServiceAvailabilityRetry((value) => value + 1)}
            selectedEnvironmentId={selectedEnvironmentId}
            selectedServiceId={selectedServiceId}
            onSelectService={selectExplorerService}
            serviceHref={serviceHref}
            catalogReady={catalogReady}
            catalogError={catalogError}
            onNavigateToService={(id) => openService(id, "overview")}
            canConfigureHealth={canWriteHealth}
            refreshVersion={catalogRevision}
            detailOpen={serviceDetailOpen}
            onBackToServices={() => navigateTo("services")}
            categories={categoryCatalogue?.categories ?? []}
            categoriesError={categoryError}
            canAssignCategory={categoryPermissions.assign}
            explorer={{
              services: visibleServices,
              total: catalogReady ? serviceTotal : undefined,
              instanceCounts,
              duplicateNames: duplicateServiceNames,
              loading: (!catalogReady && !catalogError) || (serverDiscoveryCatalog && !currentServerPage && !discoveryPageError),
              error: catalogError || discoveryPageError,
              onRetry: () => {
                if (discoveryPageError) setDiscoveryRetry((current) => current + 1);
                else void refreshCatalog();
              },
              canWrite: canWriteCatalog,
              canCopy: canReadCatalog,
              query: serviceSearch,
              onQuery: setServiceSearch,
              health: serviceHealthFilter,
              onHealth: setServiceHealthFilter,
              discoveryActivity,
              onDiscoveryActivity: setDiscoveryActivity,
              discoveryNow,
              tag: serviceTagFilter,
              onTag: setServiceTagFilter,
              sort: serviceSort,
              canSortByInstances,
              onSort: (value) => {
                localStorage.setItem("alauda.service-sort", value);
                setPreferredServiceSort(value);
              },
              scrollKey: JSON.stringify([
                selectedEnvironmentId,
                serviceSearch,
                serviceHealthFilter,
                discoveryActivity,
                serviceTagFilter,
                preferredServiceSort,
                currentServicePage,
                categoryIds,
                groupByCategory,
                categoryOrder,
              ]),
              page: currentServicePage,
              pageCount: servicePageCount,
              onPage: setServicePage,
              bulkIds: visibleBulkServiceIds,
              onToggleBulk: toggleBulkService,
              onSelectPage: selectVisibleServices,
              onClearBulk: () => setSelectedBulkServiceIds([]),
              onCopyBulk: () => void handleCopySelectedServiceIds(),
              onDeleteBulk: () => void handleDeleteSelectedServices(),
              deleting: bulkActionRunning,
              categories:categoryCatalogue?.categories ?? [],
              categoryIds,
              onCategories:setCategoryIds,
              categoryCounts:currentServerPage?.categoryCounts,
              categoryGroups:currentServerPage?.categoryGroups,
              grouped:groupByCategory,
              categoryOrder,
              onGrouping:(grouped)=>{
                setGroupByCategory(grouped);
                localStorage.setItem("alauda.service-grouping",grouped?"category":"all");
              },
              onCategoryOrder:(order)=>{
                setCategoryOrder(order);
                localStorage.setItem("alauda.category-order",order);
              },
              canCategorize:categoryPermissions.bulk,
              onCategorize:async (categoryId, allResults)=>{
                const selection = allResults ? {
                  filter:{environment:environmentKey,search:serviceSearch.trim(),tag:serviceTagFilter.trim(),
                    health:serviceHealthFilter==="all"?undefined:serviceHealthFilter,
                    discoveryActivity:discoveryActivity==="all"?undefined:discoveryActivity,categoryIds},
                  expectedCount:serviceTotal ?? 0,
                } : {serviceIds:visibleBulkServiceIds};
                const result=await assignServiceCategories(categoryId,selection);
                setSelectedBulkServiceIds([]);
                setCategoryReload((value)=>value+1);
                setCatalogRevision((value)=>value+1);
                void refreshCatalog();
                return result.updated;
              },
            }}
            serviceTab={serviceTab}
            setServiceTab={selectServiceTab}
            relationshipDirection={relationshipDirection}
            serviceForm={serviceForm}
            setServiceForm={setServiceForm}
            showCreateService={showCreateService}
            setShowCreateService={setShowCreateService}
            handleCreateService={handleCreateService}
            editingServiceId={editingServiceId}
            setEditingServiceId={setEditingServiceId}
            serviceEditForm={serviceEditForm}
            setServiceEditForm={setServiceEditForm}
            handleUpdateService={handleUpdateService}
            handleDeleteService={handleDeleteService}
            savingService={savingService}
            showAddRuntime={showAddRuntime}
            setShowAddRuntime={setShowAddRuntime}
            registrationForm={registrationForm}
            setRegistrationForm={setRegistrationForm}
            savingRegistration={savingRegistration}
            handleRegisterInstance={handleRegisterInstance}
            closeRuntimeDialog={closeRuntimeDialog}
            registeredRuntime={registeredRuntime ?? undefined}
            editingInstanceId={editingInstanceId}
            canAssignInstancePrimary={canAssignInstancePrimary}
            setEditingInstanceId={setEditingInstanceId}
            instanceEditForm={instanceEditForm}
            setInstanceEditForm={setInstanceEditForm}
            handleUpdateInstance={handleUpdateInstance}
            handleDeleteInstance={handleDeleteInstance}
            savingRuntimeEdit={savingRuntimeEdit}
            saveRegisteredEndpoint={saveRegisteredEndpoint}
            handleDeleteEndpoint={handleDeleteEndpoint}
            onViewInstanceMonitor={(id) => navigateHealth("monitors", new URLSearchParams(), id)}
            editingHealthCheckId={editingHealthCheckId}
            setEditingHealthCheckId={setEditingHealthCheckId}
            healthTargetInstanceId={healthTargetInstanceId}
            setHealthTargetInstanceId={setHealthTargetInstanceId}
            handleDeleteHealthCheck={handleDeleteHealthCheck}
            savingHealthCheck={confirming}
            handleRunHealthCheck={handleRunHealthCheck}
            startEditHealthCheck={startEditHealthCheck}
            setError={setError}
          />
        ) : activeView === "environments" ? (
          <OperationalWorkspace {...operationalProps} view="environments" />
        ) : activeView === "health" ? (
          <>
            <HealthNavigation view={healthRoute} environmentId={selectedEnvironmentId} onNavigate={(view) => navigateHealth(view)} />
            {healthResultsRoute ? (
              <Suspense fallback={<LoadingState label="Loading health results" />}>
                <HealthResultsPage
                  key={healthNavigationRevision}
                  environmentId={selectedEnvironmentId}
                  refreshRevision={healthResultsRefresh}
                  services={services}
                  environments={environments}
                  instances={instances}
                  endpoints={endpoints}
                  checks={healthChecks}
                  deployments={deployments}
                  onService={(serviceId, environmentId) => void navigateServiceHealth(serviceId, environmentId)}
                  onCheck={(id) => navigateHealth("monitors", new URLSearchParams(), id)}
                  onInstance={(_instanceId, serviceId, environmentId) => navigateServiceInstances(serviceId, environmentId)}
                  onBack={() => {
                    const previous = window.history.state?.returnTo;
                    if (typeof previous === "string" && previous.startsWith("/health/monitors/")) {
                      const url = new URL(previous, window.location.origin);
                      navigateHealth("monitors", url.searchParams, monitorIdFor(url.pathname));
                      return;
                    }
                    const serviceId = new URLSearchParams(window.location.search).get("serviceId");
                    if (serviceId) void navigateServiceHealth(serviceId, selectedEnvironmentId);
                    else navigateHealth("monitors");
                  }}
                />
              </Suspense>
            ) : (
              <HealthWorkspace
                key={healthNavigationRevision}
                view={healthRoute === "coverage" ? "coverage" : monitorId ? "detail" : "monitors"}
                monitorId={monitorId}
                canWrite={canWriteHealth}
                canExecute={canExecuteHealth}
                canReadCredentialBindings={canReadCredentialBindings}
                categories={categoryCatalogue?.categories ?? []}
                services={services}
                environments={environments}
                deployments={deployments}
                endpoints={endpoints}
                instances={instances}
                healthChecks={healthChecks}
                healthStates={healthStates}
                selectedEnvironmentId={selectedEnvironmentId}
                refreshVersion={catalogRevision + healthResultsRefresh}
                coverageError={catalogError || (dashboardErrors?.health ? "Current monitoring configuration could not be loaded." : undefined)}
                loading={!catalogReady}
                onRun={handleRunHealthCheck}
                onDelete={handleDeleteHealthCheck}
                onSaved={() => loadCatalog(selectedEnvironmentId)}
                onMonitor={(id) => navigateHealth("monitors", new URLSearchParams(window.location.search), id)}
                onBack={() => navigateHealth("monitors", new URLSearchParams(window.location.search))}
                onServiceHealth={(serviceId, environmentId) => void navigateServiceHealth(serviceId, environmentId)}
                onServiceInstances={navigateServiceInstances}
                onAssociatedMonitors={(instanceId, serviceId) => navigateHealth("monitors",
                  new URLSearchParams({ instanceId, ...(serviceId ? { serviceId } : {}) }))}
                onResults={(checkId) => navigateHealthResults(undefined, checkId)}
              />
            )}
          </>
        ) : activeView === "incidents" ? (
          <OperationalWorkspace {...operationalProps} view="incidents" />
        ) : activeView === "alerts" ? (
          <OperationalWorkspace {...operationalProps} view="alerts" />
        ) : activeView === "security" || activeView === "network" ? (
          <SecurityAdministration area={activeView} catalog={{environments,services}} />
        ) : activeView === "agents" ? (<Agents environments={environments} environmentScope={selectedEnvironmentId} refreshRevision={agentRefreshRevision} />) : activeView === "execution-queue" ? (
          <ExecutionQueue environments={environments} />
        ) : activeView === "service-status" ? (
          <ServiceStatusWorkspace admin={canAdmin} environment={selectedEnvironmentId} categories={categoryCatalogue?.categories ?? []}
            theme={{dark:darkMode,toggle:() => {localStorage.setItem("alauda.theme",darkMode ? "light" : "dark"); setDarkMode(!darkMode);}}}
            onService={(service,environment) => void navigateServiceHealth(service,environment)}
            onHistory={(service, check, environment, interval) => {
              if (!interval) {
                navigateHealthResults(service, check, undefined, environment);
                return;
              }
              const query = new URLSearchParams({ from: interval.from, to: interval.to, timeZone: "utc", evidenceChecks: interval.checks.join(",") });
              if (service) query.set("serviceId", service);
              navigateHealth("results", query, "", environment);
            }} />
        ) : activeView === "settings" ? (
          <SettingsWorkspace />
        ) : activeView === "categories" ? (
          categoryPermissions.read ? <CategoriesWorkspace
            catalogue={categoryCatalogue} error={categoryError} permissions={categoryPermissions}
            canOpenServices={canReadCatalog}
            onRetry={()=>setCategoryReload((value)=>value+1)}
            onChanged={async ()=>{
              setCategoryReload((value)=>value+1);
              setCatalogRevision((value)=>value+1);
              if (canReadCatalog) await refreshCatalog();
            }}
            onServices={(id)=>{
              if (selectedEnvironmentId) handleEnvironmentChange("");
              setServiceSearch("");
              setServiceHealthFilter("all");
              setServiceTagFilter("");
              setDiscoveryActivity("all");
              setCategoryIds([id]);
              navigateTo("services");
            }}
          /> : <Alert tone="danger" title="Permission denied">This credential cannot read categories.</Alert>
        ) : (
          <OperationalWorkspace {...operationalProps} view="events" />
        )}
      </div>
    </AppShell>
    </PolicyAccess.Provider>
  );
}


function formatMap(value?: Record<string, string>) {
  if (!value || Object.keys(value).length === 0) {
    return "None";
  }
  return Object.entries(value)
    .map(([key, item]) => `${key}: ${item}`)
    .join(", ");
}

function splitCSV(value: string) {
  return value
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
}

function compactMap(value: Record<string, string>) {
  return Object.fromEntries(
    Object.entries(value).filter(([, item]) => item.trim() !== ""),
  );
}


function readRelationshipDirection(): RelationshipDirection {
  return new URLSearchParams(window.location.search).get("direction") === "outgoing" ? "dependencies" : "consumers";
}

function healthRouteFor(pathname: string): HealthView {
  const section = pathname.split("/")[2];
  if (section === "results") return "results";
  if (section === "coverage" || section === "overview") return "coverage";
  return "monitors";
}

function monitorIdFor(pathname: string) {
  const [, workspace, section, id] = pathname.split("/");
  if (workspace !== "health" || section !== "monitors" || !id) return "";
  try { return decodeURIComponent(id); } catch { return ""; }
}

function parseApplicationPath(pathname: string): {
  view: ActiveView;
  serviceId: string;
  serviceTab: ServiceTabPath;
} {
  const parts = pathname
    .split("/")
    .filter(Boolean)
    .map((part) => {
      try {
        return decodeURIComponent(part);
      } catch {
        return part;
      }
    });
  const requested = parts[0] as ActiveView | undefined;
  const oldStatusSettings = requested === "settings" && (parts[1] === "public-status" ||
    (!parts[1] && new URLSearchParams(window.location.search).get("tab") === "public-status"));
  const view = oldStatusSettings ? "service-status" : requested === "security" ? administrationRoute("security", pathname + window.location.search).area : requested;
  if (view === "services") {
    const serviceTab =
      parts[2] === "availability"
        ? "health"
        : Object.prototype.hasOwnProperty.call(serviceSections, parts[2])
          ? (parts[2] as ServiceTabPath)
          : "overview";
    return { view, serviceId: parts[1] ?? "", serviceTab };
  }
  return {
    view:
      view &&
      [
        "dashboard",
        "environments",
        "health",
        "service-status",
        "incidents",
        "alerts",
        "security",
        "network",
        "settings",
        "agents",
        "execution-queue",
        "categories",
        "events",
      ].includes(view)
        ? view
        : "dashboard",
    serviceId: "",
    serviceTab: "overview",
  };
}

function readServiceEnvironment() {
  const id = new URLSearchParams(window.location.search).get("environmentId") ?? "";
  return /^[A-Za-z0-9._-]{1,128}$/.test(id) ? id : "";
}

function readCategoryFilters() {
  return (new URLSearchParams(window.location.search).get("categoryIds") ?? "")
    .split(",").filter((id)=>/^[A-Za-z0-9._-]{1,128}$/.test(id)).slice(0,200);
}

function applicationPath(
  view: ActiveView,
  serviceId: string,
  serviceTab: ServiceTabPath | "availability",
) {
  if (view === "services") {
    return serviceId
      ? `/services/${encodeURIComponent(serviceId)}/${serviceTab === "availability" ? "health" : serviceTab}`
      : "/services";
  }
  return `/${view}`;
}

function serviceOperationalStatus(service: Service) {
  return (service.healthStatus || "Unknown").toLowerCase();
}

function LoginPage({
  onAuthenticated,
}: {
  onAuthenticated: (user: UserAccount, mustChangePassword: boolean) => void;
}) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSaving(true);
    setError("");
    try {
      const response = await login({ username, password });
      if (!response.user) throw new Error("Login returned no user");
      onAuthenticated(
        response.user,
        Boolean(
          response.mustChangePassword ?? response.user.mustChangePassword,
        ),
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "Sign in failed");
    } finally {
      setSaving(false);
    }
  }

  return (
    <main className="auth-boundary">
      <section className="auth-card" aria-labelledby="login-title">
        <div className="brand-lockup auth-brand">
          <div className="brand-mark" aria-hidden="true">
            A
          </div>
          <div>
            <h1>Alauda</h1>
            <p>Service Registry</p>
          </div>
        </div>
        <h2 id="login-title">Sign in to Alauda</h2>
        <form className="alauda-auth-form" onSubmit={submit}>
          <FormField label="Username">
            <Input
              autoComplete="username"
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              required
            />
          </FormField>
          <FormField label="Password">
            <PasswordInput
              autoComplete="current-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              required
            />
          </FormField>
          {error ? <Alert tone="danger" title={error} /> : null}
          <FormButton
            variant="primary"
            disabled={saving}
            aria-busy={saving}
            type="submit"
          >
            {saving ? "Signing in" : "Sign in"}
          </FormButton>
        </form>
        <p className="alauda-application-info-note">Web version {webBuild.version}</p>
      </section>
    </main>
  );
}

function PasswordChangePage({ onComplete }: { onComplete: () => void }) {
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSaving(true);
    setError("");
    try {
      await changePassword({ newPassword, confirmPassword });
      onComplete();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Password update failed");
    } finally {
      setSaving(false);
    }
  }

  return (
    <main className="auth-boundary">
      <section className="auth-card" aria-labelledby="password-title">
        <div className="brand-lockup auth-brand">
          <div className="brand-mark" aria-hidden="true">
            A
          </div>
          <div>
            <h1>Alauda</h1>
            <p>Service Registry</p>
          </div>
        </div>
        <h2 id="password-title">Set a new password</h2>
        <p>
          For security, replace the temporary administrator password before
          continuing.
        </p>
        <form className="alauda-auth-form" onSubmit={submit}>
          <FormField label="New password" hint="At least 12 characters">
            <PasswordInput
              autoComplete="new-password"
              minLength={12}
              value={newPassword}
              onChange={(event) => setNewPassword(event.target.value)}
              required
            />
          </FormField>
          <FormField label="Confirm password">
            <PasswordInput
              autoComplete="new-password"
              minLength={12}
              value={confirmPassword}
              onChange={(event) => setConfirmPassword(event.target.value)}
              required
            />
          </FormField>
          {error ? <Alert tone="danger" title={error} /> : null}
          <FormButton
            variant="primary"
            disabled={saving}
            aria-busy={saving}
            type="submit"
          >
            {saving ? "Updating" : "Update password"}
          </FormButton>
        </form>
      </section>
    </main>
  );
}

function App() {
  useEffect(() => {
    function handlePickerEscape(event: KeyboardEvent) {
      // Keep Escape's native picker action ahead of overlay dismissal handlers.
      if (event.key === "Escape" && document.querySelector(".alauda-select:is(:open)")) {
        event.stopPropagation();
      }
    }
    window.addEventListener("keydown", handlePickerEscape, true);
    return () => window.removeEventListener("keydown", handlePickerEscape, true);
  }, []);
  const path = window.location.pathname;
  return path === publicStatusPagePath || path === publicStatusPagePath + "/" ? <PublicServiceStatus /> :
    <ServerTLSActivationProvider><SessionApp /></ServerTLSActivationProvider>;
}

function SessionApp() {
  const [canDeleteEnvironment,setCanDeleteEnvironment]=useState(false);
  const [canAssignInstancePrimary, setCanAssignInstancePrimary] = useState(false);
  const [canAdmin, setCanAdmin] = useState(false);
  const [canWriteCatalog, setCanWriteCatalog] = useState(false);
  const [canWriteHealth, setCanWriteHealth] = useState(false);
  const [canExecuteHealth, setCanExecuteHealth] = useState(false);
  const [canReadCredentialBindings, setCanReadCredentialBindings] = useState(false);
  const [canResolveIncidents, setCanResolveIncidents] = useState(false);
  const [canReadCatalog, setCanReadCatalog] = useState(false);
  const [categoryPermissions,setCategoryPermissions]=useState(()=>categoryCapabilities([]));
  const [authState, setAuthState] = useState<
    "loading" | "anonymous" | "authenticated" | "must-change"
  >("loading");

  useEffect(() => {
    setAuthenticationFailureHandler(() => {
      setAuthState("anonymous");
    });
    getCurrentSession()
      .then((response) => {
        if (!response.user) throw new Error("Session returned no user");
        setCanAdmin(Boolean(response.scopes?.includes("admin")));
        setCanDeleteEnvironment(response.user.role==="Administrator" && !!response.scopes?.includes("admin") && !response.environmentIds?.length);
        setCanAssignInstancePrimary(response.user.role === "Administrator" && !!response.scopes?.includes("admin"));
        setCanResolveIncidents(Boolean(response.scopes?.some((scope) => scope === "admin" || scope === "write" || scope === "incident.resolve")));
        setCanReadCredentialBindings(!response.environmentIds?.length && Boolean(response.scopes?.some((scope) => scope === "admin" || scope === "secrets.use")));
        setCanExecuteHealth(Boolean(response.scopes?.some((scope) => scope === "admin" || scope === "write" || scope === "health.execute")));
        setCanWriteHealth(Boolean(response.scopes?.some((scope) => scope === "admin" || scope === "write" || scope === "health.write")));
        setCategoryPermissions(categoryCapabilities(response.scopes ?? []));
        setCanReadCatalog(
          Boolean(
            response.scopes?.some(
              (scope) =>
                scope === "admin" ||
                scope === "read" ||
                scope === "registry.read",
            ),
          ),
        );
        setCanWriteCatalog(
          Boolean(
            response.scopes?.some(
              (scope) =>
                scope === "admin" ||
                scope === "write" ||
                scope === "registry.write",
            ),
          ),
        );
        setAuthState(
          response.mustChangePassword ? "must-change" : "authenticated",
        );
      })
      .catch(() => setAuthState("anonymous"));
    return () => setAuthenticationFailureHandler(undefined);
  }, []);

  async function handleLogout() {
    try {
      await logout();
    } finally {
      setAuthState("anonymous");
    }
  }

  if (authState === "loading")
    return (
      <main className="auth-boundary">
        <LoadingState label="Loading authentication" />
      </main>
    );
  if (authState === "anonymous")
    return (
      <LoginPage
        onAuthenticated={(nextUser, mustChange) => {
          setCanAdmin(nextUser.role === "Administrator");
          setCanDeleteEnvironment(nextUser.role === "Administrator");
          setCanResolveIncidents(nextUser.role === "Administrator" || nextUser.role === "Operator");
          setCategoryPermissions(categoryCapabilities(nextUser.role==="Administrator" ? ["admin"] :
            nextUser.role==="Operator" ? ["read","services.assign-category","services.bulk-assign-category"] : ["read"]));
          setCanReadCatalog(
            ["Administrator", "Operator", "Automation", "Viewer"].includes(
              nextUser.role,
            ),
          );
          setCanWriteCatalog(
            ["Administrator", "Operator", "Automation"].includes(nextUser.role),
          );
          setCanWriteHealth(["Administrator", "Operator", "Automation"].includes(nextUser.role));
          setAuthState(mustChange ? "must-change" : "authenticated");
        }}
      />
    );
  if (authState === "must-change")
    return (
      <PasswordChangePage
        onComplete={() => {
          setAuthState("anonymous");
        }}
      />
    );
  return (
    <ApplicationBuildProvider>
      <StatusAdministration.Provider value={canAdmin}>
      <AuthenticatedApp
        canDeleteEnvironment={canDeleteEnvironment}
        canAssignInstancePrimary={canAssignInstancePrimary}
        onLogout={handleLogout}
        canAdmin={canAdmin}
        canWriteCatalog={canWriteCatalog}
        canWriteHealth={canWriteHealth}
        canExecuteHealth={canExecuteHealth}
        canReadCredentialBindings={canReadCredentialBindings}
        canResolveIncidents={canResolveIncidents}
        canReadCatalog={canReadCatalog}
        categoryPermissions={categoryPermissions}
      />
      </StatusAdministration.Provider>
    </ApplicationBuildProvider>
  );
}

function categoryCapabilities(scopes: string[]): CategoryPermissions {
  const has=(scope:string)=>scopes.includes("admin") || scopes.includes(scope);
  return {read:has("categories.read")||has("read"),create:has("categories.create"),update:has("categories.update"),
    delete:has("categories.delete"),assign:has("services.assign-category"),bulk:has("services.bulk-assign-category")};
}

export default App;
