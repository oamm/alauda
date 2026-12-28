import type { ServiceTopology } from "./lib/service-topology";

const apiBaseUrl = import.meta.env.VITE_API_BASE_URL ?? "";
let bearerToken = "";
let authenticationFailureHandler: (() => void) | undefined;
const activeReads = new Map<string, { controller: AbortController; promise: Promise<unknown>; users: number }>();

function sharedRead<T>(key: string, signal: AbortSignal | null | undefined, run: (signal: AbortSignal) => Promise<T>): Promise<T> {
  if (signal?.aborted) return Promise.reject(signal.reason);
  let entry = activeReads.get(key);
  if (!entry) {
    if (activeReads.size >= 128) return run(signal ?? new AbortController().signal);
    const controller = new AbortController();
    entry = { controller, users: 0, promise: run(controller.signal).finally(() => {
      if (activeReads.get(key)?.controller === controller) activeReads.delete(key);
    }) };
    activeReads.set(key, entry);
  }
  const current = entry;
  current.users++;
  return new Promise<T>((resolve, reject) => {
    let settled = false;
    function release() {
      if (settled) return false;
      settled = true;
      signal?.removeEventListener("abort", abort);
      if (--current.users === 0 && activeReads.get(key) === current) {
        activeReads.delete(key);
        current.controller.abort();
      }
      return true;
    }
    function abort() {
      if (release()) reject(signal?.reason);
    }
    signal?.addEventListener("abort", abort, { once: true });
    current.promise.then(
      (value) => {
        if (!release()) return;
        if (current.controller.signal.aborted) reject(current.controller.signal.reason);
        else resolve(value as T);
      },
      (error: unknown) => { if (release()) reject(error); },
    );
  });
}

function invalidateActiveReads() {
  for (const { controller } of activeReads.values()) controller.abort();
  activeReads.clear();
}

export function setBearerToken(token: string) {
  if (bearerToken !== token) invalidateActiveReads();
  bearerToken = token;
}

export function setAuthenticationFailureHandler(handler?: () => void) {
  authenticationFailureHandler = handler;
}

export type Environment = {
  id: string;
  key: string;
  name: string;
  description?: string;
  enabled: boolean;
  tier?: string;
  tags?: Record<string, string>;
};

export type ServiceMonitoringState = {
  state: "Healthy" | "Degraded" | "Unhealthy" | "Unknown" | "Not monitored" | "Disabled";
  monitored: boolean;
};

export type Service = {
  id: string;
  name: string;
  displayName: string;
  description?: string;
  tags?: Record<string, string>;
  metadata?: Record<string, string>;
  healthStatus?: "Healthy" | "Degraded" | "Unhealthy" | "Unknown" | "Disabled";
  monitoring?: ServiceMonitoringState;
  discoveryInsights?: DiscoveryInsights;
  categoryId?: string;
  category?: ServiceCategoryIdentity;
};

export type ServiceCategoryIdentity = {
  id: string;
  key: string;
  name: string;
  iconKey: string;
  colorKey: string;
};

export type ServiceCategory = ServiceCategoryIdentity & {
  description: string;
  isSystem: boolean;
  createdAt: string;
  updatedAt: string;
  serviceCount: number;
};

export type ServiceCategoryCatalog = {
  categories: ServiceCategory[];
  iconKeys: string[];
  colorKeys: string[];
};

export type CategoryDraft = Pick<ServiceCategory, "name" | "description" | "iconKey" | "colorKey">;
export type CategorySelection = {
  environment?: string;
  search?: string;
  tag?: string;
  health?: string;
  discoveryActivity?: string;
  categoryIds?: string[];
};

export type DiscoveryActivity = "RECENT" | "IDLE" | "INACTIVE" | "NEVER_DISCOVERED";

export type DiscoveryInsights = {
  trackingEnabled: boolean;
  lastDiscoveredAt: string | null;
  discoveryCount: string;
  activityStatus: DiscoveryActivity | null;
  consumerInsights?: ConsumerInsights;
};

export type ConsumerInsights = {
  trackingEnabled: boolean;
  knownConsumerCount: number;
  identifiedDiscoveryCount: string;
  unidentifiedDiscoveryCount: string;
  unattributedDiscoveryCount: string;
  historicalUnclassifiedDiscoveryCount: string;
};

export type ConsumerRelationship = {
  consumerName?: string;
  consumerNamespace?: string;
  consumerType?: "REGISTERED" | "EXTERNAL";
  registeredServiceId?: string;
  serviceId?: string;
  serviceName?: string;
  displayName?: string;
  category?: ServiceCategoryIdentity;
  identityTrust: "SELF_REPORTED";
  firstDiscoveredAt: string;
  lastDiscoveredAt: string;
  discoveryCount: string;
};

export type ConsumerRelationshipPage = {
  items: ConsumerRelationship[];
  pagination: { page: number; pageSize: number; total: number };
  discoveryInsights: DiscoveryInsights & { consumerInsights: ConsumerInsights };
  totals?: { registered: number; external: number; discoveries: string };
};

export type ServiceMonitoringOverview = {
  checks: Record<string, number>;
  lastCheckedAt?: string;
  durationCheck?: string;
  durations?: { timestamp: string; durationMs: number }[];
  timeline?: { from: string; to: string; healthySeconds: number; degradedSeconds: number; unhealthySeconds: number }[];
};

export function getServiceMonitoringOverview(serviceId: string, environmentId: string, signal: AbortSignal) {
  const query = new URLSearchParams({ serviceId });
  if (environmentId) query.set("environmentId", environmentId);
  return restRequest<ServiceMonitoringOverview>(`/api/v1/health/service-overview?${query}`, { signal });
}

export async function listConsumerRelationships(
  service: string,
  direction: "consumers" | "dependencies",
  params: URLSearchParams,
  signal: AbortSignal,
) {
  const result = await restRequest<ConsumerRelationshipPage>(
    `/api/v1/services/${encodeURIComponent(service)}/${direction}?${params}`,
    { signal },
  );
  if (!Array.isArray(result.items) || !result.pagination || !result.discoveryInsights?.consumerInsights) {
    throw new Error("Consumer relationships are unavailable.");
  }
  return result;
}

export async function getServiceTopology(service: string, params: URLSearchParams, signal: AbortSignal) {
  const graph = await restRequest<ServiceTopology>(
    `/api/v1/services/${encodeURIComponent(service)}/topology?${params}`,
    { signal },
  );
  if (!graph?.rootNodeId || !Array.isArray(graph.nodes) || !Array.isArray(graph.edges) || !graph.metadata) {
    throw new Error("The service topology response is incomplete.");
  }
  return graph;
}

export type ServiceCatalogPage = {
  categoryCounts?: Record<string, number>;
  categoryGroups?: Array<ServiceCategoryIdentity & {count:number}>;
  services: Service[];
  totalSize: number;
  nextPageToken: string;
};

export type ServiceDeployment = {
  id: string;
  serviceId: string;
  environmentId: string;
  healthEnabled: boolean;
  alertsEnabled: boolean;
  alertCooldownMinutes: number;
  tags?: Record<string, string>;
  metadata?: Record<string, string>;
  createdAt?: string;
  updatedAt?: string;
};

export type ServiceInstance = {
  primaryEnvironmentIds?: string[];
  environmentIds?: string[];
  serviceId?: string;
  id: string;
  deploymentId: string;
  name: string;
  address: string;
  port: number;
  description?: string;
  enabled: boolean;
  tags?: Record<string, string>;
  metadata?: Record<string, string>;
  createdAt?: string;
  updatedAt?: string;
  lastSeenAt?: string;
};

export type Endpoint = {
  id: string;
  instanceId: string;
  name: string;
  kind: string;
  port: number;
  path: string;
  enabled: boolean;
  primary: boolean;
  tags?: Record<string, string>;
  metadata?: Record<string, string>;
  address?: string;
};

export type DirectHealthTarget = {
  environmentId: string;
  address: string;
  port?: number;
  path?: string;
};

export type HealthCheck = {
  executionEnvironmentId?: string;
  id: string;
  instanceId: string;
  endpointId?: string;
  directTarget?: DirectHealthTarget;
  measurementStartedAt?: string;
  name: string;
  type: string;
  enabled: boolean;
  intervalSeconds: number;
  timeoutSeconds: number;
  failuresBeforeUnhealthy: number;
  successesBeforeHealthy: number;
  description?: string;
  metadata?: Record<string, string>;
};

export type HealthCheckRecord = HealthCheck & {
  targetSource?: "registered" | "direct";
  executionSource?: "Core" | "Agent";
  latestEvidence?: HealthEvidence;
  monitorStatus?: "healthy" | "degraded" | "unhealthy" | "unknown" | "pending" | "disabled";
  latestNetworkLatencyMs?: number;
  agentName?: string;
  synchronization?: string;
  synchronizationReason?: string;
  desiredRevision?: string;
  appliedRevision?: string;
  appliedAtMs?: number;
  type: string;
  serviceId: string;
  service: string;
  environmentId: string;
  environment: string;
  instance: string;
  address: string;
  endpoint: string;
  kind: string;
  port: number;
  latestStatus: "healthy" | "unhealthy" | "unknown" | "degraded";
  latestReasonCode?: string;
  latestResultAt?: string;
  latestDurationMs?: number | null;
  latestStatusCode?: number | null;
  latestError?: string;
  path: string;
  expectedStatus: string;
};

export type HealthResult = {
  id: string;
  healthCheckId: string;
  instanceId: string;
  timestamp?: string;
  success: boolean;
  latencyMs?: number;
  statusCode?: number;
  errorType?: string;
  errorMessage?: string;
  metadata?: Record<string, string>;
};

export type HealthStateView = {
  instanceId: string;
  currentState: string;
  consecutiveSuccesses: number;
  consecutiveFailures: number;
  lastCheckTime?: string;
  monitored?: boolean;
  activeChecks?: number;
  configuredChecks?: number;
  enabledChecks?: number;
};

export type Incident = {
  id: string;
  instanceId: string;
  deploymentId: string;
  environmentId: string;
  serviceId: string;
  state: string;
  openedAt?: string;
  resolvedAt?: string;
  durationSeconds?: number;
  reason: string;
  impactSummary?: string;
  metadata?: Record<string, string>;
  resolutionMethod?: string;
  resolutionNote?: string;
  resolutionEvidenceHealthResultId?: string;
  resolvedBy?: string;
};

export type AvailabilitySummary = {
  environmentId?: string;
  serviceId?: string;
  deploymentId?: string;
  instanceId?: string;
  windowHours: number;
  windowStart?: string;
  windowEnd?: string;
  availabilityPercent: number;
  observedAvailabilityPercent?: number;
  monitoringCoveragePercent?: number;
  downtimeSeconds: number;
  incidentCount: number;
};

export type EventRecord = {
  id: string;
  type: string;
  timestamp?: string;
  resourceType: string;
  resourceId: string;
  environmentId?: string;
  serviceId?: string;
  deploymentId?: string;
  instanceId?: string;
  actor: string;
  message: string;
  metadata?: Record<string, string>;
};

export type NotificationChannel = {
  id: string;
  type: string;
  name: string;
  enabled: boolean;
  description?: string;
  configuration?: Record<string, string>;
  retryPolicy?: Record<string, string>;
  tags?: Record<string, string>;
  createdAt?: string;
  updatedAt?: string;
};

export type AlertPolicy = {
  id: string;
  deploymentId?: string;
  environmentId?: string;
  enabled: boolean;
  notifyOn?: string[];
  cooldownMinutes: number;
  sendRecoveryNotification: boolean;
  filters?: Record<string, string>;
  channelIds?: string[];
  createdAt?: string;
  updatedAt?: string;
};

export type UserAccount = {
  id: string;
  username: string;
  email: string;
  displayName: string;
  role: string;
  enabled: boolean;
  createdAt?: string;
  updatedAt?: string;
  lastLoginAt?: string;
  mustChangePassword?: boolean;
};

export type Session = {
  id: string;
  userId: string;
  createdAt: string;
  lastActivityAt: string;
  expiresAt: string;
  revokedAt?: string;
  userAgent?: string;
  clientIp?: string;
};

export type ApiToken = {
  id: string;
  userId: string;
  name: string;
  scopes: string[];
  environmentIds?: string[];
  expiresAt?: string;
  lastUsedAt?: string;
  enabled: boolean;
  createdAt?: string;
  createdBy: string;
};

export type ApplicationKey = {
  id: string;
  name: string;
  scopes: string[];
  environmentIds?: string[];
  expiresAt?: string;
  lastUsedAt?: string;
  enabled: boolean;
  createdAt?: string;
  createdBy: string;
};

type CreateEnvironmentResponse = {
  environment?: Environment;
};

type UpdateServiceResponse = {
  service?: Service;
};

type DeleteServiceResponse = Record<string, never>;

type CreateDeploymentResponse = {
  deployment?: ServiceDeployment;
};

type CreateInstanceResponse = {
  instance?: ServiceInstance;
};

type UpdateInstanceResponse = {
  instance?: ServiceInstance;
};

type DeleteInstanceResponse = Record<string, never>;

type RegistrationResponse = {
  service: string;
  environment: string;
  instance: Pick<
    ServiceInstance,
    "id" | "name" | "address" | "description" | "enabled"
  >;
  endpoints: Endpoint[];
};

type ConnectEndpoint = Omit<Endpoint, "kind" | "path" | "primary" | "enabled"> & {
  kind?: string | number | null;
  path?: string;
  primary?: boolean;
  enabled?: boolean;
};

type CreateEndpointResponse = {
  endpoint?: ConnectEndpoint;
};

type UpdateEndpointResponse = {
  endpoint?: ConnectEndpoint;
};

type DeleteEndpointResponse = Record<string, never>;

type ListHealthChecksResponse = {
  healthChecks?: HealthCheck[];
};

type CreateHealthCheckResponse = {
  healthCheck?: HealthCheck;
};

type UpdateHealthCheckResponse = {
  healthCheck?: HealthCheck;
};

type DeleteHealthCheckResponse = Record<string, never>;

type RunHealthCheckResponse = {
  result?: HealthResult;
  state?: HealthStateView;
};

type GetInstanceHealthStateResponse = {
  state?: HealthStateView;
};

type ListHealthResultsResponse = {
  results?: HealthResult[];
};

type ListIncidentsResponse = {
  incidents?: Incident[];
};

type VerifyIncidentRecoveryResponse = {
  incident?: Incident;
  recovered?: boolean;
  checkedAt?: string;
  result?: HealthResult;
  reason?: string;
};

type ResolveIncidentManuallyResponse = {
  incident?: Incident;
};

type GetAvailabilityResponse = {
  availability24h?: AvailabilitySummary;
  availability7d?: AvailabilitySummary;
  availability30d?: AvailabilitySummary;
};

type ListEventsResponse = {
  events?: EventRecord[];
};

type ListNotificationChannelsResponse = {
  channels?: NotificationChannel[];
};

type CreateNotificationChannelResponse = {
  channel?: NotificationChannel;
};

type UpdateNotificationChannelResponse = {
  channel?: NotificationChannel;
};

type ListAlertPoliciesResponse = {
  policies?: AlertPolicy[];
};

type CreateAlertPolicyResponse = {
  policy?: AlertPolicy;
};

type UpdateAlertPolicyResponse = {
  policy?: AlertPolicy;
};

type LoginResponse = {
  user?: UserAccount;
  token?: string;
  expiresAt?: string;
  mustChangePassword?: boolean;
};

type CurrentSessionResponse = {
  environmentIds?: string[];
  user?: UserAccount;
  scopes?: string[];
  mustChangePassword?: boolean;
};

type ListUsersResponse = {
  users?: UserAccount[];
};

type CreateUserResponse = {
  user?: UserAccount;
};

type ListApiTokensResponse = {
  tokens?: ApiToken[];
};

type CreateApiTokenResponse = {
  token?: ApiToken;
  secret?: string;
};

type ListApplicationKeysResponse = { keys?: ApplicationKey[] };
type CreateApplicationKeyResponse = { key?: ApplicationKey; secret?: string };

type ListSessionsResponse = { sessions?: Session[] };

function authHeaders(): Record<string, string> {
  return bearerToken ? { Authorization: `Bearer ${bearerToken}` } : {};
}

export const credentialCapabilities = [
  "discovery.read",
  "registry.read",
  "registry.write",
  "health.read",
  "health.write",
  "health.execute",
  "health.report",
  "categories.read",
  "categories.create",
  "categories.update",
  "categories.delete",
  "services.assign-category",
  "services.bulk-assign-category",
  "incident.read",
  "incident.resolve",
  "events.read",
  "security.policies.read",
  "security.policies.create",
  "security.policies.update",
  "security.policies.delete",
  "security.policies.evaluate",
  "security.audit.read",
  "secrets.read",
  "secrets.providers.manage",
  "secrets.references.manage",
  "secrets.bindings.approve",
  "secrets.use",
  "secrets.execute",
  "settings.read",
  "retention.read",
  "retention.update",
  "retention.preview",
  "retention.activate",
  "retention.execute",
  "maintenance.read",
  "maintenance.configure",
  "maintenance.execute",
  "admin",
] as const;

export type TransportValidation = {
  currentMode: string;
  requestedMode: string;
  currentEndpoint?: string;
  candidateEndpoint?: string;
  requirements: {
    code: string;
    title: string;
    status: "Passed" | "Warning" | "Blocking" | "Not applicable" | "Not evaluated";
    explanation: string;
    expected?: string;
    actual?: string;
    property?: string;
    source: string;
    action?: string;
  }[];
};

export class APIError extends Error {
  constructor(
    message: string,
    public readonly status: number,
    public readonly code?: string,
    public readonly fields: Record<string, string[]> = {},
    public readonly validation?: TransportValidation,
  ) {
    super(message);
    this.name = "APIError";
  }
}

async function responseError(
  response: Response,
  fallback: string,
): Promise<APIError> {
  const text = await response.text();
  try {
    const data = JSON.parse(text);
    const fields: Record<string, string[]> = {};
    if (data.errors && typeof data.errors === "object") {
      for (const [key, messages] of Object.entries(data.errors)) {
        if (
          Array.isArray(messages) &&
          messages.every((message) => typeof message === "string")
        ) {
          fields[key] = messages;
        }
      }
    }
    const detail =
      [data.detail, data.message, data.error, data.title].find(
        (value) => typeof value === "string" && value.trim(),
      ) || fallback;
    const validation = Object.keys(fields)
      .sort()
      .map((key) => `${key}: ${fields[key].join(" ")}`)
      .join("; ");
    return new APIError(
      validation ? `${detail} ${validation}` : detail,
      response.status,
      data.code,
      fields,
      Array.isArray(data.validation?.requirements) ? data.validation : undefined,
    );
  } catch {
    const readable = text.trim();
    return new APIError(
      readable &&
        readable.length <= 512 &&
        !/[<>{}]|SQLITE|constraint failed/i.test(readable)
        ? readable
        : fallback,
      response.status,
    );
  }
}

export async function restRequest<T>(
  path: string,
  init: RequestInit = {},
): Promise<T> {
  if ((init.method ?? "GET").toUpperCase() === "GET" && !init.headers) {
    return sharedRead(`GET ${path}`, init.signal, (signal) => restJSON<T>(path, { ...init, signal }));
  }
  return restJSON<T>(path, init);
}

async function restJSON<T>(path: string, init: RequestInit): Promise<T> {
  const response = await authenticatedFetch(`${apiBaseUrl}${path}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...authHeaders(),
      ...init.headers,
    },
  });
  if (!response.ok)
    throw await responseError(
      response,
      `Request failed with status ${response.status}`,
    );
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

export async function getServerTLSAuthority(): Promise<string> {
  const response = await authenticatedFetch(apiBaseUrl + "/api/v1/settings/tls/ca", {
    headers: authHeaders(),
  });
  if (!response.ok) throw await responseError(response, "Unable to download the public CA certificate");
  return response.text();
}

export async function requestTLSActivation<T>(path: string, init: RequestInit = {}): Promise<T> {
  const timeout = AbortSignal.timeout(5000);
  const response = await fetch(`/api/v1/settings/tls/activation${path}`, {
    ...init,
    credentials: "same-origin",
    redirect: "error",
    cache: "no-store",
    signal: init.signal ? AbortSignal.any([init.signal, timeout]) : timeout,
    headers: { "Content-Type": "application/json", ...authHeaders() },
  });
  if (!response.ok) throw await responseError(response, "TLS activation request failed.");
  return response.json() as Promise<T>;
}

export async function getPublicServiceStatus<T>(signal: AbortSignal, range?: string): Promise<T> {
  const query = range ? "?" + new URLSearchParams({ range }) : "";
  const response = await fetch(apiBaseUrl + "/api/v1/public/service-status" + query, {
    signal, credentials: "omit", cache: "no-store",
  });
  if (!response.ok) throw Object.assign(new Error("Service status is unavailable."), { status: response.status });
  return response.json() as Promise<T>;
}

export type ApplicationBuild = {
  version: string;
  productVersion?: string;
  buildType?: string;
  branch?: string;
  channel?: "development" | "prerelease" | "stable";
  commit?: string;
  buildDate?: string;
  modified?: boolean;
};

export async function getCoreBuild(signal: AbortSignal): Promise<ApplicationBuild> {
  // Failure of the optional build endpoint does not invalidate the app session.
  const response = await fetch(`${apiBaseUrl}/version`, {
    signal,
    credentials: "include",
    headers: { Accept: "application/json", ...authHeaders() },
  });
  if (!response.ok) throw new Error("Core build information is unavailable.");
  const data = await response.json();
  if (typeof data?.version !== "string" || !/^(?:dev|v?\d+\.\d+\.\d+(?:[-+][a-zA-Z0-9.+-]+)?)$/.test(data.version)) {
    throw new Error("Core build information is unavailable.");
  }
  return {
    version: data.version,
    productVersion: typeof data.productVersion === "string" && /^\d+\.\d+\.\d+(?:-[a-zA-Z0-9.-]+)?$/.test(data.productVersion) ? data.productVersion : undefined,
    buildType: ["release", "local", "development", "rc", "beta", "alpha", "prerelease"].includes(data.buildType) ? data.buildType : undefined,
    branch: typeof data.branch === "string" && data.branch.length <= 1024 && !/[\r\n\0]/.test(data.branch) ? data.branch : undefined,
    channel: ["development", "prerelease", "stable"].includes(data.channel) ? data.channel : undefined,
    commit: typeof data.commit === "string" && /^[0-9a-f]{7,64}$/.test(data.commit) ? data.commit.slice(0,7) : undefined,
    buildDate: typeof data.buildDate === "string" && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z$/.test(data.buildDate) ? data.buildDate : undefined,
    modified: typeof data.modified === "boolean" ? data.modified : undefined,
  };
}

async function listPublicPages<T>(
  path: string,
  field: string,
  query = new URLSearchParams(),
  signal?: AbortSignal,
): Promise<T[]> {
  const items: T[] = [];
  const seen = new Set<string>();
  let pageToken = "";
  do {
    if (seen.has(pageToken))
      throw new Error(
        "The resource list could not finish loading. Try refreshing.",
      );
    seen.add(pageToken);
    const params = new URLSearchParams(query);
    params.set("pageSize", "100");
    if (pageToken) params.set("pageToken", pageToken);
    const response = await restRequest<
      Record<string, unknown> & { nextPageToken?: string }
    >(`${path}?${params}`, { signal });
    if (!Array.isArray(response[field]))
      throw new Error("Invalid resource list response.");
    items.push(...(response[field] as T[]));
    pageToken = response.nextPageToken || "";
  } while (pageToken);
  return items;
}

async function connectRequest<TResponse>(
  path: string,
  body: Record<string, unknown>,
  signal?: AbortSignal,
): Promise<TResponse> {
  if (/\/(?:List[A-Z][A-Za-z]+|GetAvailability)$/.test(path)) {
    return sharedRead(`POST ${path} ${JSON.stringify(body)}`, signal, (sharedSignal) => connectJSON<TResponse>(path, body, sharedSignal));
  }
  return connectJSON<TResponse>(path, body, signal);
}

async function connectJSON<TResponse>(path: string, body: Record<string, unknown>, signal?: AbortSignal): Promise<TResponse> {
  const response = await authenticatedFetch(`${apiBaseUrl}${path}`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      ...authHeaders(),
    },
    body: JSON.stringify(body),
    signal,
  });

  if (!response.ok) {
    throw await responseError(
      response,
      `Request failed with status ${response.status}`,
    );
  }

  return response.json() as Promise<TResponse>;
}

async function authenticatedFetch(
  input: RequestInfo | URL,
  init?: RequestInit,
) {
  const response = await fetch(input, { ...init, credentials: "include" });
  if (response.status === 401 && !init?.signal?.aborted) {
    authenticationFailureHandler?.();
  }
  return response;
}

export async function listEnvironments(signal?: AbortSignal): Promise<Environment[]> {
  return listPublicPages<Environment>("/api/v1/environments", "environments", undefined, signal);
}

export async function createEnvironment(input: {
  key: string;
  name: string;
  tier: string;
  description: string;
}): Promise<Environment> {
  const response = await connectRequest<CreateEnvironmentResponse>(
    "/registry.v1.EnvironmentService/CreateEnvironment",
    input,
  );
  if (!response.environment) {
    throw new Error("CreateEnvironment returned no environment");
  }
  return response.environment;
}

export async function updateEnvironment(input: {
  id: string;
  name: string;
  tier: string;
  description: string;
  enabled: boolean;
  tags: Record<string, string>;
}): Promise<Environment> {
  const response = await connectRequest<CreateEnvironmentResponse>(
    "/registry.v1.EnvironmentService/UpdateEnvironment",
    input,
  );
  if (!response.environment)
    throw new Error("UpdateEnvironment returned no environment");
  return response.environment;
}

async function listTopologyPages<T>(
  path: string,
  field: string,
  input: Record<string, unknown> = {},
  signal?: AbortSignal,
): Promise<T[]> {
  const items: T[] = [];
  const seen = new Set<string>();
  let pageToken = "";
  do {
    if (seen.has(pageToken))
      throw new Error(
        "The resource list could not finish loading. Try refreshing.",
      );
    seen.add(pageToken);
    const response = await connectRequest<
      Record<string, unknown> & {
        pagination?: { nextPageToken?: string };
      }
    >(path, {
      ...input,
      pagination: { pageSize: 100, pageToken: pageToken || undefined },
    }, signal);
    items.push(...((response[field] as T[] | undefined) || []));
    pageToken = response.pagination?.nextPageToken || "";
  } while (pageToken);
  return items;
}

export async function listEnvironmentTopology() {
  const [deployments, instances] = await Promise.all([
    listDeployments(),
    listInstances(),
  ]);
  return { deployments, instances };
}

export async function listServices(environment?: string, signal?: AbortSignal): Promise<Service[]> {
  const query = new URLSearchParams();
  if (environment) query.set("environment", environment);
  return listPublicPages<Service>("/api/v1/services", "services", query, signal);
}

export function listServicesPage(
  params: Record<string, string>,
  signal?: AbortSignal,
): Promise<ServiceCatalogPage> {
  const query = new URLSearchParams(params);
  return restRequest(`/api/v1/services?${query}`, { signal });
}

export async function getHealthStatus(environment?: string, signal?: AbortSignal): Promise<{
  services: Record<string, string>;
  instances: Record<string, string>;
  monitored: Record<string, boolean>;
  activeChecks?: Record<string, number>;
  configuredChecks?: Record<string, number>;
  enabledChecks?: Record<string, number>;
  serviceMonitoring?: Record<string, ServiceMonitoringState>;
}> {
  const query = new URLSearchParams();
  if (environment) query.set("environment", environment);
  return restRequest(`/api/v1/health/status${query.size ? `?${query}` : ""}`, { signal });
}

export async function createService(input: {
  name: string;
  displayName: string;
  description: string;
  categoryId?: string;
  metadata?: Record<string, string>;
}): Promise<Service> {
  return restRequest<Service>("/api/v1/services", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export async function updateService(input: {
  id: string;
  displayName: string;
  description: string;
  tags?: Record<string, string>;
  metadata?: Record<string, string>;
  categoryId?: string;
}): Promise<Service> {
  const response = await connectRequest<UpdateServiceResponse>(
    "/registry.v1.CatalogService/UpdateService",
    {
      ...input,
      tags: input.tags ?? {},
      metadata: input.metadata ?? {},
    },
  );
  if (!response.service) {
    throw new Error("UpdateService returned no service");
  }
  return response.service;
}

export async function listServiceCategories(signal?: AbortSignal): Promise<ServiceCategoryCatalog> {
  const categories: ServiceCategory[] = [];
  const tokens = new Set<string>();
  let token = "";
  let iconKeys: string[];
  let colorKeys: string[];
  do {
    const query = new URLSearchParams({ pageSize: "200", ...(token ? { pageToken: token } : {}) });
    const page = await restRequest<ServiceCategoryCatalog & {nextPageToken: string}>(`/api/v1/service-categories?${query}`, {signal});
    if (!Array.isArray(page.categories) || !Array.isArray(page.iconKeys) || !Array.isArray(page.colorKeys)) {
      throw new Error("The service category catalogue could not be read.");
    }
    categories.push(...page.categories);
    iconKeys = page.iconKeys;
    colorKeys = page.colorKeys;
    token = page.nextPageToken;
    if (token && tokens.has(token)) throw new Error("Invalid category pagination token.");
    if (token) tokens.add(token);
  } while (token);
  return { categories,iconKeys,colorKeys };
}

export function saveServiceCategory(input: CategoryDraft, category?: ServiceCategory) {
  const path = category ? `/${encodeURIComponent(category.id)}` : "";
  return restRequest<ServiceCategory>(`/api/v1/service-categories${path}`,{
    method: category ? "PATCH" : "POST",
    body: JSON.stringify({...input, ...(category ? {expectedUpdatedAt:category.updatedAt} : {})}),
  });
}

export function deleteServiceCategory(category: ServiceCategory,destinationCategoryId: string) {
  const query = new URLSearchParams({ expectedUpdatedAt:category.updatedAt });
  if (destinationCategoryId) query.set("destinationCategoryId",destinationCategoryId);
  return restRequest<{reassigned:number}>(`/api/v1/service-categories/${encodeURIComponent(category.id)}?${query}`,{method:"DELETE"});
}

export function assignServiceCategories(categoryId: string, selection: {serviceIds: string[]} | {filter: CategorySelection; expectedCount: number}) {
  return restRequest<{updated:number}>("/api/v1/service-categories/assign",{
    method:"POST",body:JSON.stringify({categoryId,...selection}),
  });
}

export async function deleteService(id: string): Promise<void> {
  await connectRequest<DeleteServiceResponse>(
    "/registry.v1.CatalogService/DeleteService",
    { id },
  );
}

export function listDeployments(input: {
  serviceId?: string;
  environmentId?: string;
} = {}, signal?: AbortSignal): Promise<ServiceDeployment[]> {
  return listTopologyPages<ServiceDeployment>(
    "/registry.v1.DeploymentService/ListDeployments",
    "deployments",
    input, signal,
  );
}

export async function createDeployment(input: {
  serviceId: string;
  environmentId: string;
  healthEnabled: boolean;
  alertsEnabled: boolean;
  alertCooldownMinutes: number;
}): Promise<ServiceDeployment> {
  const response = await connectRequest<CreateDeploymentResponse>(
    "/registry.v1.DeploymentService/CreateDeployment",
    input,
  );
  if (!response.deployment) {
    throw new Error("CreateDeployment returned no deployment");
  }
  return response.deployment;
}

export function listInstances(
  deploymentId?: string, environmentId?: string, signal?: AbortSignal,
): Promise<ServiceInstance[]> {
  return listTopologyPages<ServiceInstance>(
    "/registry.v1.InstanceService/ListInstances",
    "instances",
    { deploymentId, environmentId }, signal,
  );
}

export async function createInstance(input: {
  deploymentId?: string;
  serviceId?: string;
  environmentIds?: string[];
  name: string;
  address: string;
  port: number;
  description: string;
  enabled: boolean;
}): Promise<ServiceInstance> {
  const response = await connectRequest<CreateInstanceResponse>(
    "/registry.v1.InstanceService/CreateInstance",
    input,
  );
  if (!response.instance) {
    throw new Error("CreateInstance returned no instance");
  }
  return response.instance;
}

type EndpointFields = Pick<Endpoint, "name" | "kind" | "port" | "path" | "enabled">;

export type InstanceEndpointChange =
  | { create: EndpointFields & { primary: boolean } }
  | { update: Partial<EndpointFields> & { id: string; primary?: boolean } }
  | { remove: { id: string } };

export async function updateInstance(input: {
  environments?: { environmentIds: string[] };
  primary?: { allEnvironments: true; enabled: boolean };
  name?: string;
  endpointChanges?: InstanceEndpointChange[];
  id: string;
  address: string;
  port: number;
  description: string;
  enabled: boolean;
  tags?: Record<string, string>;
  metadata?: Record<string, string>;
}): Promise<ServiceInstance> {
  const { endpointChanges, ...instance } = input;
  const changes = endpointChanges?.map((change) => {
    if ("create" in change) return { create: { ...change.create, kind: connectEndpointKind(change.create.kind) } };
    if ("update" in change && change.update.kind) return { update: { ...change.update, kind: connectEndpointKind(change.update.kind) } };
    return change;
  });
  const response = await connectRequest<UpdateInstanceResponse>(
    "/registry.v1.InstanceService/UpdateInstance",
    {
      ...instance,
      ...(changes?.length ? { endpointChanges: changes } : {}),
      tags: instance.tags ?? {},
      metadata: instance.metadata ?? {},
    },
  );
  if (!response.instance) {
    throw new Error("UpdateInstance returned no instance");
  }
  return response.instance;
}

export async function deleteInstance(id: string): Promise<void> {
  await connectRequest<DeleteInstanceResponse>(
    "/registry.v1.InstanceService/DeleteInstance",
    { id },
  );
}

export async function registerServiceInstance(input: {
  environments?: string[];
  service: string;
  environment: string;
  instance: {
    name: string;
    address: string;
    description: string;
    enabled: boolean;
    primary?: boolean;
    primaryAllEnvironments?: boolean;
  };
  endpoints: {
    name: string;
    kind: string;
    port: number;
    path: string;
    enabled: boolean;
    primary: boolean;
  }[];
}): Promise<RegistrationResponse> {
  const { service, ...registration } = input;
  const response = await restRequest<RegistrationResponse>(
    `/api/v1/services/${encodeURIComponent(service)}/instances`,
    {
      method: "POST",
      body: JSON.stringify({
        ...registration,
        endpoints: registration.endpoints.map((endpoint) => ({
          ...endpoint,
          kind: publicEndpointKind(endpoint.kind),
        })),
      }),
    },
  );
  if (!response.instance?.id || !Array.isArray(response.endpoints))
    throw new Error("Registration returned no instance or endpoints.");
  return {
    ...response,
    endpoints: response.endpoints.map((endpoint) => ({
      ...endpoint,
      instanceId: response.instance.id,
      kind: formEndpointKind(endpoint.kind),
    })),
  };
}

function publicEndpointKind(kind: string) {
  return kind.replace(/^ENDPOINT_KIND_/, "").toUpperCase();
}

function formEndpointKind(kind: string) {
  return kind.replace(/^ENDPOINT_KIND_/, "").toUpperCase();
}

function connectEndpointKind(kind: string) {
  const value = formEndpointKind(kind);
  return value ? `ENDPOINT_KIND_${value}` : value;
}

// Protobuf JSON emits unrecognized enum values as numbers. Keep these
// assignments aligned with EndpointKind in api/registry/v1/common.proto.
const endpointKindByNumber: Partial<Record<number, string>> = {
  0: "UNSPECIFIED",
  1: "HTTP",
  2: "HTTPS",
  3: "GRPC",
  4: "TCP",
  5: "UDP",
  6: "POSTGRES",
  7: "REDIS",
  8: "CUSTOM",
  9: "AMQP",
  10: "AMQPS",
};

function readEndpointKind(kind: ConnectEndpoint["kind"]): string {
  if (typeof kind === "string") return formEndpointKind(kind);
  if (typeof kind === "number") return endpointKindByNumber[kind] ?? `Unknown (${kind})`;
  return "UNSPECIFIED";
}

function normalizeEndpoint(endpoint: ConnectEndpoint): Endpoint {
  return {
    ...endpoint,
    kind: readEndpointKind(endpoint.kind),
    path: endpoint.path ?? "",
    primary: endpoint.primary ?? false,
    enabled: endpoint.enabled ?? false,
  };
}

export async function listEndpoints(instanceId?: string, signal?: AbortSignal): Promise<Endpoint[]> {
  const endpoints = await listTopologyPages<ConnectEndpoint>(
    "/registry.v1.EndpointService/ListEndpoints",
    "endpoints",
    { instanceId }, signal,
  );
  return endpoints.map(normalizeEndpoint);
}

export async function createEndpoint(input: {
  instanceId: string;
  name: string;
  kind: string;
  port: number;
  path: string;
  enabled: boolean;
  primary?: boolean;
}): Promise<Endpoint> {
  const response = await connectRequest<CreateEndpointResponse>(
    "/registry.v1.EndpointService/CreateEndpoint",
    { ...input, kind: connectEndpointKind(input.kind) },
  );
  if (!response.endpoint) {
    throw new Error("CreateEndpoint returned no endpoint");
  }
  return normalizeEndpoint(response.endpoint);
}

export async function updateEndpoint(input: {
  id: string;
  name: string;
  kind: string;
  port: number;
  path: string;
  enabled: boolean;
  primary?: boolean;
  tags?: Record<string, string>;
  metadata?: Record<string, string>;
}): Promise<Endpoint> {
  const response = await connectRequest<UpdateEndpointResponse>(
    "/registry.v1.EndpointService/UpdateEndpoint",
    {
      ...input,
      kind: connectEndpointKind(input.kind),
      tags: input.tags ?? {},
      metadata: input.metadata ?? {},
    },
  );
  if (!response.endpoint) {
    throw new Error("UpdateEndpoint returned no endpoint");
  }
  return normalizeEndpoint(response.endpoint);
}

export async function deleteEndpoint(id: string): Promise<void> {
  await connectRequest<DeleteEndpointResponse>(
    "/registry.v1.EndpointService/DeleteEndpoint",
    { id },
  );
}

export async function listHealthChecks(
  instanceId?: string,
  environmentId?: string,
  signal?: AbortSignal,
): Promise<HealthCheck[]> {
  const response = await connectRequest<ListHealthChecksResponse>(
    "/registry.v1.HealthService/ListHealthChecks",
    {
      instanceId: instanceId || undefined,
      environmentId,
      includeDisabled: true,
      pagination: { pageSize: 100 },
    }, signal,
  );
  return response.healthChecks ?? [];
}

export async function queryHealthChecks(
  params: URLSearchParams,
  signal?: AbortSignal,
): Promise<{
  items: HealthCheckRecord[];
  total: number;
  page: number;
  pageSize: number;
  summary?: Record<string, number>;
}> {
  const path = `/api/v1/health/checks?${params}`;
  const value = await sharedRead(`GET ${path}`, signal, async (sharedSignal) => {
    const response = await authenticatedFetch(`${apiBaseUrl}${path}`, { headers: authHeaders(), signal: sharedSignal });
    if (!response.ok) throw await responseError(response, "Unable to load health checks");
    return response.json();
  });
  if (!value || !Array.isArray(value.items) || typeof value.total !== "number")
    throw new Error("Invalid monitor catalog response.");
  return value;
}

type HealthProviderField = { key: string; label: string; options?: string[]; default?: string };
export type HealthOperation = {
  id: string; name: string; category: string; description: string;
  path?: string; httpPort?: number; httpsPort?: number; parameter?: HealthProviderField; authentication?: string[];
  authenticationRequired?: boolean;
  agentSupported?: boolean;
  agentCapability?: "dns" | "http";
  agentSettings?: {key: string; options: string[]}[];
};

export type ServiceTechnology = {
  id: string; name: string; category: string; suggestedPorts?: number[];
  providers?: string[]; operations: string[];
};
export const serviceTechnologyMetadataKey = "alauda.technology";

export type HealthProvider = {
  operations?: string[]; defaultOperation?: string;
  operationDetails?: HealthOperation[]; suggestedPorts?: number[];
  id: string; type: string; name: string; category: string; description: string;
  verificationLevel: string; suggestedName: string; intervalSeconds: number; timeoutSeconds: number;
  failureThreshold: number; recoveryThreshold: number;
  fields: HealthProviderField[];
};

export function listHealthProviders(signal: AbortSignal) {
  return restRequest<{providers: HealthProvider[];technologies?: ServiceTechnology[];externalAuthenticationAvailable?:boolean;directAuthenticationAvailable?:boolean;directCredentialSettingsFields?:string[];agentAdministration?:boolean;minimumTLSMode?:string}>("/api/v1/health/providers", {signal});
}

export type HealthEvidence = {
  operation?: string;
  operationName?: string;
  verificationObjective?: string;
  verificationLevel: string;
  verifiedCapabilities: string[];
  reachability: string;
  protocolAvailability: string;
  operationalHealth: string;
  checkOutcome: string;
  diagnosticCode: string;
  authenticationRequired: boolean;
  tlsValidation: string;
  tlsMode?: string;
};

export type HealthDiagnostic = {
  authenticationMode?:string; credentialDiagnostic?: {stage:string;classification:string;recommendedAction:string;retryable:boolean};
  evidence?: HealthEvidence;
  healthStatus: string;
  executionStatus: string;
  reasonCode: string;
  message: string;
  networkReachability: string;
  verificationLevel: string;
  durationMs: number;
  networkLatencyMs: number | null;
  target: { host?: string; port?: number; protocol?: string };
  executionSource: { type: string; name: string; agentId?: string };
  requestedExecutionSource?: { type: string; name: string; agentId?: string };
  environmentId?: string;
  serviceId?: string;
  policy?: { decision: string; reasonCode: string; setting?: string; policyOrigin?: string; policyVersion?: string; matchedRuleId?: string; matchedRuleName?: string; connectedPeerVerification?: "Passed" | "Failed" };
  stages: {
    name: string; status: string; reasonCode?: string; durationMs?: number;
    credentialResolutions?: {
      role: string; refresh?: boolean;
      resolution: { source: string; outcome: string; providerOutcome?: string; ageSeconds?: number; expiresInSeconds?: number; coalesced?: boolean };
    }[];
    credentialRefresh?: {
      initialAuthentication: string; cacheInvalidated: boolean; resolution: string; authenticationRetry: string;
    };
  }[];
  recommendedActionCode?: string;
  executionId: string;
  configurationId?: string;
  centralPolicyRevision?: string;
  localPolicyRevision?: string;
  dnsStatus?: string;
  addressValidation?: string;
  checkedAt: string;
};

export type HealthPreview = {
  status: string; reasonCode: string; message: string; executionSource: string;
  verificationLevel: string; durationMs: number; checkedAt?: string;
  diagnostics?: HealthDiagnostic;
  evidence?: HealthEvidence;
};

export function testHealthCheck(input: {
  checkId?: string;
  executionSource?: "Core" | "Agent";
  agentId?: string;
  executionEnvironmentId?: string;
  directTarget?: DirectHealthTarget;
  directCredentials?: {username?: string; secret: string};
  credentialMapping?: {credentialId:string;credentialRevision:string;usernameId:string;usernameRevision:string};
  instanceId: string; endpointId: string; type: string; timeoutSeconds: number; intervalSeconds?: number; metadata: Record<string, string>;
}, signal?: AbortSignal) {
  return restRequest<HealthPreview>("/api/v1/health/test/run", {method:"POST", body:JSON.stringify(input), signal, redirect:"error"});
}

export function changeDirectHealthCredentials(
  path: string,
  input?: { username?: string; secret: string },
) {
  return restRequest<{ configured: boolean }>(path, {
    method: input ? "PUT" : "DELETE",
    body: input ? JSON.stringify(input) : undefined,
    redirect: "error",
    cache: "no-store",
  });
}

export type HealthObservation = {
  targetInstanceId?: string; targetEndpointId?: string; verificationLevel?: string; freshness?: string; evidenceSource?: string; operationalHealth?: string; diagnosticMessage?: string;
  reporterService: string; reporterInstance: string; targetService: string; name: string; environment: string;
  status: string; durationMs: number; observedAt: string; expiresAt: string; reasonCode: string;
};

export function listHealthObservations(service: string, environment: string | undefined, signal: AbortSignal) {
  const query = environment ? `?environment=${encodeURIComponent(environment)}` : "";
  return restRequest<{items: HealthObservation[]}>(`/api/v1/services/${encodeURIComponent(service)}/health-observations${query}`, {signal});
}

export async function saveHealthPolicy(service: string, input: {
  instanceId: string; environmentId: string; endpointName: string;
  name: string; type: string; enabled: boolean; description: string;
  intervalSeconds: number; timeoutSeconds: number;
  failuresBeforeUnhealthy: number; successesBeforeHealthy: number;
  metadata: Record<string,string>;
}) {
  const response = await restRequest<{healthCheck: HealthCheck}>(
    `/api/v1/services/${encodeURIComponent(service)}/health-policies`,
    {method:"POST", body:JSON.stringify(input)},
  );
  return response.healthCheck;
}

export async function createHealthCheck(input: {
  agentId?: string;
  executionEnvironmentId?: string;
  instanceId: string;
  endpointId: string;
  directTarget?: DirectHealthTarget;
  name: string;
  type: string;
  enabled: boolean;
  intervalSeconds: number;
  timeoutSeconds: number;
  failuresBeforeUnhealthy: number;
  successesBeforeHealthy: number;
  description: string;
  metadata: Record<string, string>;
}): Promise<HealthCheck> {
  const response = await connectRequest<CreateHealthCheckResponse>(
    "/registry.v1.HealthService/CreateHealthCheck",
    {
      ...input,
      endpointId: input.endpointId || undefined,
    },
  );
  if (!response.healthCheck) {
    throw new Error("CreateHealthCheck returned no health check");
  }
  return response.healthCheck;
}

export async function getHealthCheck(id: string): Promise<HealthCheck> {
  const response = await connectRequest<{ healthCheck?: HealthCheck }>(
    "/registry.v1.HealthService/GetHealthCheck",
    { id },
  );
  if (!response.healthCheck) throw new Error("Health check is unavailable.");
  return response.healthCheck;
}

export async function updateHealthCheck(input: {
  agentId?: string;
  executionEnvironmentId?: string;
  id: string;
  instanceId?: string;
  endpointId?: string;
  directTarget?: DirectHealthTarget;
  enabled: boolean;
  intervalSeconds: number;
  timeoutSeconds: number;
  failuresBeforeUnhealthy: number;
  successesBeforeHealthy: number;
  description: string;
  metadata?: Record<string, string>;
  replaceConfiguration?: boolean;
}): Promise<HealthCheck> {
  const response = await connectRequest<UpdateHealthCheckResponse>(
    "/registry.v1.HealthService/UpdateHealthCheck",
    input,
  );
  if (!response.healthCheck) {
    throw new Error("UpdateHealthCheck returned no health check");
  }
  return response.healthCheck;
}

export async function deleteHealthCheck(id: string): Promise<void> {
  await connectRequest<DeleteHealthCheckResponse>(
    "/registry.v1.HealthService/DeleteHealthCheck",
    { id },
  );
}

export async function runHealthCheck(
  id: string,
): Promise<RunHealthCheckResponse> {
  return connectRequest<RunHealthCheckResponse>(
    "/registry.v1.HealthService/RunHealthCheck",
    { id },
  );
}

export async function getInstanceHealthState(
  instanceId: string,
): Promise<HealthStateView | null> {
  const response = await connectRequest<GetInstanceHealthStateResponse>(
    "/registry.v1.HealthService/GetInstanceHealthState",
    { instanceId },
  );
  return response.state ?? null;
}

export async function listHealthResults(
  healthCheckId?: string,
): Promise<HealthResult[]> {
  const response = await connectRequest<ListHealthResultsResponse>(
    "/registry.v1.HealthService/ListHealthResults",
    {
      healthCheckId: healthCheckId || undefined,
      pagination: { pageSize: 20 },
    },
  );
  return response.results ?? [];
}

export type HealthResultRecord = {
  executionSource?: "Core" | "Agent";
  outcome?: "Passed" | "Failed" | "Unknown" | "Blocked" | "NotExecuted";
  id: string;
  timestamp: string;
  serviceId: string;
  service: string;
  environmentId: string;
  environment: string;
  instanceId: string;
  instance: string;
  endpointId: string;
  endpoint: string;
  kind: number;
  port: number;
  address: string;
  checkId: string;
  check: string;
  type: string;
  path: string;
  expectedStatus: string;
  success: boolean;
  latencyMs: number | null;
  statusCode: number | null;
  errorType: string;
  errorMessage: string;
  metadata?: Record<string, string>;
};
export type HealthOutcomeSummary = {
  passed: number;
  failed: number;
  unknown: number;
  blocked: number;
  notExecuted: number;
  total: number;
};
export async function queryHealthResults(
  params: URLSearchParams,
  signal?: AbortSignal,
): Promise<{ results: HealthResultRecord[]; nextPageToken: string; summary?: HealthOutcomeSummary }> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/health/results?${params}`,
    { headers: authHeaders(), signal },
  );
  if (!response.ok)
    throw await responseError(response, "Unable to query health results");
  const payload = await response.json();
  if (!payload || !Array.isArray(payload.results))
    throw new Error(
      "Invalid health results response. Refresh or try again later.",
    );
  return {
    results: payload.results,
    summary: payload.summary,
    nextPageToken:
      typeof payload.nextPageToken === "string" ? payload.nextPageToken : "",
  };
}

export async function listIncidents(input: {
  environmentId?: string;
  serviceId?: string;
  deploymentId?: string;
  instanceId?: string;
  state?: string;
}, signal?: AbortSignal, pageSize = 100): Promise<Incident[]> {
  const response = await connectRequest<ListIncidentsResponse>(
    "/registry.v1.IncidentService/ListIncidents",
    {
      ...input,
      pagination: { pageSize },
    },
    signal,
  );
  return response.incidents ?? [];
}

export async function verifyIncidentRecovery(id: string): Promise<{
  incident: Incident;
  recovered: boolean;
  reason?: string;
}> {
  const response = await connectRequest<VerifyIncidentRecoveryResponse>(
    "/registry.v1.IncidentService/VerifyIncidentRecovery",
    { id },
  );
  if (!response.incident) {
    throw new Error("VerifyIncidentRecovery returned no incident");
  }
  return {
    incident: response.incident,
    recovered: response.recovered === true,
    reason: response.reason,
  };
}

export async function resolveIncidentManually(
  id: string,
  note: string,
): Promise<Incident> {
  const response = await connectRequest<ResolveIncidentManuallyResponse>(
    "/registry.v1.IncidentService/ResolveIncidentManually",
    { id, note },
  );
  if (!response.incident) {
    throw new Error("ResolveIncidentManually returned no incident");
  }
  return response.incident;
}

export async function getAvailability(input: {
  healthCheckId?: string;
  environmentId?: string;
  serviceId?: string;
  deploymentId?: string;
  instanceId?: string;
}, signal?: AbortSignal): Promise<GetAvailabilityResponse> {
  return connectRequest<GetAvailabilityResponse>(
    "/registry.v1.HealthService/GetAvailability",
    input,
    signal,
  );
}

export async function listEvents(input: {
  environmentId?: string;
  serviceId?: string;
  deploymentId?: string;
  instanceId?: string;
  type?: string;
}, pageSize = 100, signal?: AbortSignal): Promise<EventRecord[]> {
  const response = await connectRequest<ListEventsResponse>(
    "/registry.v1.EventService/ListEvents",
    {
      ...input,
      pagination: { pageSize },
    },
    signal,
  );
  return response.events ?? [];
}

export function eventStreamUrl(input: {
  environmentId?: string;
  serviceId?: string;
  deploymentId?: string;
  instanceId?: string;
}): string {
  const params = new URLSearchParams();
  Object.entries(input).forEach(([key, value]) => {
    if (value) {
      params.set(key, value);
    }
  });
  const query = params.toString();
  return `${apiBaseUrl}/api/v1/events/watch${query ? `?${query}` : ""}`;
}

export async function listNotificationChannels(signal?: AbortSignal): Promise<
  NotificationChannel[]
> {
  const response = await connectRequest<ListNotificationChannelsResponse>(
    "/registry.v1.AlertService/ListNotificationChannels",
    {
      pagination: { pageSize: 100 },
    }, signal,
  );
  return response.channels ?? [];
}

export async function createNotificationChannel(input: {
  type: string;
  name: string;
  enabled: boolean;
  description: string;
  configuration: Record<string, string>;
  retryPolicy: Record<string, string>;
  tags: Record<string, string>;
}): Promise<NotificationChannel> {
  const response = await connectRequest<CreateNotificationChannelResponse>(
    "/registry.v1.AlertService/CreateNotificationChannel",
    input,
  );
  if (!response.channel) {
    throw new Error("CreateNotificationChannel returned no channel");
  }
  return response.channel;
}

export async function updateNotificationChannel(input: {
  id: string;
  name: string;
  enabled: boolean;
  description: string;
  configuration: Record<string, string>;
  retryPolicy: Record<string, string>;
  tags: Record<string, string>;
}): Promise<NotificationChannel> {
  const response = await connectRequest<UpdateNotificationChannelResponse>(
    "/registry.v1.AlertService/UpdateNotificationChannel",
    input,
  );
  if (!response.channel) {
    throw new Error("UpdateNotificationChannel returned no channel");
  }
  return response.channel;
}

export async function listAlertPolicies(input: {
  environmentId?: string;
  deploymentId?: string;
}, signal?: AbortSignal): Promise<AlertPolicy[]> {
  const response = await connectRequest<ListAlertPoliciesResponse>(
    "/registry.v1.AlertService/ListAlertPolicies",
    {
      ...input,
      pagination: { pageSize: 100 },
    }, signal,
  );
  return response.policies ?? [];
}

export async function createAlertPolicy(input: {
  deploymentId: string;
  environmentId: string;
  enabled: boolean;
  notifyOn: string[];
  cooldownMinutes: number;
  sendRecoveryNotification: boolean;
  filters: Record<string, string>;
  channelIds: string[];
}): Promise<AlertPolicy> {
  const response = await connectRequest<CreateAlertPolicyResponse>(
    "/registry.v1.AlertService/CreateAlertPolicy",
    {
      ...input,
      deploymentId: input.deploymentId || undefined,
      environmentId: input.environmentId || undefined,
    },
  );
  if (!response.policy) {
    throw new Error("CreateAlertPolicy returned no policy");
  }
  return response.policy;
}

export async function updateAlertPolicy(input: {
  id: string;
  enabled: boolean;
  notifyOn: string[];
  cooldownMinutes: number;
  sendRecoveryNotification: boolean;
  filters: Record<string, string>;
  channelIds: string[];
}): Promise<AlertPolicy> {
  const response = await connectRequest<UpdateAlertPolicyResponse>(
    "/registry.v1.AlertService/UpdateAlertPolicy",
    input,
  );
  if (!response.policy) {
    throw new Error("UpdateAlertPolicy returned no policy");
  }
  return response.policy;
}

export async function testNotificationChannel(
  channelId: string,
): Promise<string> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/alerts/test/${channelId}`,
    {
      method: "POST",
      headers: authHeaders(),
    },
  );
  if (!response.ok) {
    throw await responseError(
      response,
      `Request failed with status ${response.status}`,
    );
  }
  return response.text();
}

export async function login(input: {
  username: string;
  password: string;
}): Promise<LoginResponse> {
  invalidateActiveReads();
  const response = await authenticatedFetch(`${apiBaseUrl}/api/v1/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
  if (!response.ok) {
    throw await responseError(response, "Login failed");
  }
  return response.json() as Promise<LoginResponse>;
}

export async function getCurrentSession(): Promise<CurrentSessionResponse> {
  const response = await authenticatedFetch(`${apiBaseUrl}/api/v1/auth/me`);
  if (!response.ok) {
    throw await responseError(response, "Session unavailable");
  }
  return response.json() as Promise<CurrentSessionResponse>;
}

export async function logout(): Promise<void> {
  invalidateActiveReads();
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/logout`,
    {
      method: "POST",
    },
  );
  if (!response.ok && response.status !== 401) {
    throw await responseError(response, "Logout failed");
  }
}

export async function changePassword(input: {
  newPassword: string;
  confirmPassword: string;
}): Promise<void> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/password`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...authHeaders() },
      body: JSON.stringify(input),
    },
  );
  if (!response.ok) {
    throw await responseError(response, "Password update failed");
  }
}

export async function listUsers(): Promise<UserAccount[]> {
  const response = await authenticatedFetch(`${apiBaseUrl}/api/v1/auth/users`, {
    headers: authHeaders(),
  });
  if (!response.ok) {
    throw await responseError(response, "List users failed");
  }
  const payload = (await response.json()) as ListUsersResponse;
  return payload.users ?? [];
}

export async function createUser(input: {
  username: string;
  email: string;
  displayName: string;
  password: string;
  role: string;
}): Promise<UserAccount> {
  const response = await authenticatedFetch(`${apiBaseUrl}/api/v1/auth/users`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...authHeaders() },
    body: JSON.stringify(input),
  });
  if (!response.ok) {
    throw await responseError(response, "Create user failed");
  }
  const payload = (await response.json()) as CreateUserResponse;
  if (!payload.user) {
    throw new Error("Create user returned no user");
  }
  return payload.user;
}

export async function listApiTokens(userId: string): Promise<ApiToken[]> {
  const query = userId ? `?userId=${encodeURIComponent(userId)}` : "";
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/tokens${query}`,
    {
      headers: authHeaders(),
    },
  );
  if (!response.ok) {
    throw await responseError(response, "List tokens failed");
  }
  const payload = (await response.json()) as ListApiTokensResponse;
  return payload.tokens ?? [];
}

export async function createApiToken(input: {
  userId: string;
  name: string;
  scopes: string[];
  expiresAt?: string;
}): Promise<CreateApiTokenResponse> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/tokens`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...authHeaders() },
      body: JSON.stringify(input),
    },
  );
  if (!response.ok) {
    throw await responseError(response, "Create token failed");
  }
  return response.json() as Promise<CreateApiTokenResponse>;
}

export async function revokeApiToken(id: string): Promise<void> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/tokens/${id}`,
    {
      method: "DELETE",
      headers: authHeaders(),
    },
  );
  if (!response.ok) {
    throw await responseError(response, "Revoke token failed");
  }
}

export async function listApplicationKeys(): Promise<ApplicationKey[]> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/application-keys`,
    { headers: authHeaders() },
  );
  if (!response.ok)
    throw await responseError(response, "List application keys failed");
  const payload = (await response.json()) as ListApplicationKeysResponse;
  return payload.keys ?? [];
}

export async function createApplicationKey(input: {
  name: string;
  scopes: string[];
  environmentIds?: string[];
  expiresAt?: string;
}): Promise<CreateApplicationKeyResponse> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/application-keys`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...authHeaders() },
      body: JSON.stringify(input),
    },
  );
  if (!response.ok)
    throw await responseError(response, "Create application key failed");
  return response.json() as Promise<CreateApplicationKeyResponse>;
}

export async function revokeApplicationKey(id: string): Promise<void> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/application-keys/${id}`,
    {
      method: "DELETE",
      headers: authHeaders(),
    },
  );
  if (!response.ok)
    throw await responseError(response, "Revoke application key failed");
}

export async function listSessions(): Promise<Session[]> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/sessions`,
    {
      headers: authHeaders(),
    },
  );
  if (!response.ok) {
    throw await responseError(response, "List sessions failed");
  }
  const payload = (await response.json()) as ListSessionsResponse;
  return payload.sessions ?? [];
}

export async function revokeSession(id: string): Promise<void> {
  const response = await authenticatedFetch(
    `${apiBaseUrl}/api/v1/auth/sessions/${id}`,
    {
      method: "DELETE",
      headers: authHeaders(),
    },
  );
  if (!response.ok) {
    throw await responseError(response, "Revoke session failed");
  }
}

export type EnvironmentDeletionReview = {
 sharedInstances?: number; reassignmentInstances?: number;
 sourceId:string;destinationId:string;name:string;key:string;enabled:boolean;
 services:number;instances:number;revision:string;blocked:boolean;
 dependencies:{kind:string;id:string;name:string;classification:string;reason:string;count?:number}[];
};
export function reviewEnvironmentDeletion(id:string,destinationId:string,signal:AbortSignal) {
 return restRequest<EnvironmentDeletionReview>(`/api/v1/environments/${encodeURIComponent(id)}/deletion?destinationId=${encodeURIComponent(destinationId)}`,{signal});
}
export function deleteEnvironmentReviewed(id:string,input:{destinationId:string;confirmation:string;revision:string}) {
 return restRequest<EnvironmentDeletionReview>(`/api/v1/environments/${encodeURIComponent(id)}/delete`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(input)});
}
