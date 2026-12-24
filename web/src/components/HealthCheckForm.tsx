import { environmentIdsForInstance } from "../lib/instance-environments";
import { formatEndpointLabel } from "../lib/endpoint-form";
import { agentsURL, agentOperationIssue, type Agent } from "./Agents";
import { Choice, useAdminData } from "./AdministrationUI";
import { executionReason, requestMonitorExecution, type MonitorSynchronization } from "./ExecutionQueue";
import { notify } from "./ui/sonner";
import { useCheckCredentials, CredentialFields } from "./HealthCredentials";
import { useContext, useEffect, useRef, useState } from "react";
import { ShieldCheck, TriangleAlert } from "lucide-react";
import { tlsLabels, tlsDescriptions, tlsModes } from "./health-transport";
import { diagnosticTarget, TestDiagnostics } from "./HealthDiagnostics";
import { MonitorNetworkAuthorization, PolicyAccess, PolicyEvaluatorDialog } from "./NetworkSecurity";
import "./health-check-dialog.css";
import { ServiceIdentityPicker } from "./ServiceCategoryPicker";
import {
  APIError,
  createHealthCheck,
  updateHealthCheck,
  listHealthProviders,
  testHealthCheck,
  changeDirectHealthCredentials,
  saveHealthPolicy,
  type HealthProvider,
  type HealthPreview,
  type HealthCheck,
  type ServiceInstance,
  type Endpoint,
  type Service,
  type Environment,
  type ServiceDeployment,
} from "../api";
import {
  healthCheckDefaults,
  healthOperationLabels,
  healthCheckSchema,
  healthCheckEditSchema,
  type HealthCheckValue,
} from "../lib/health-check-form";
import {
  DialogFeedback,
  Dialog,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  ScrollArea,
  useDialogFormState,
  Button,
  FormField,
  Input,
  Select,
  SelectList,
  Switch,
  Textarea,
} from "./ui";

export type HealthCheckFormProps = {
  instances: ServiceInstance[];
  endpoints: Endpoint[];
  services?: Service[];
  environments?: Environment[];
  deployments?: ServiceDeployment[];
  serviceId?: string;
  environmentId?: string;
  instanceId?: string;
  initialInstanceId?: string;
  endpointId?: string;
  check?: HealthCheck;
  inDialog?: boolean;
  onSaved: (check: HealthCheck) => void | Promise<void>;
  onCancel: () => void;
};

export function HealthCheckDialog(props: HealthCheckFormProps) {
  return (
    <Dialog open onOpenChange={(open) => !open && props.onCancel()}>
      <DialogContent size="lg" className="health-check-dialog">
        <HealthCheckForm {...props} inDialog />
      </DialogContent>
    </Dialog>
  );
}

export function HealthCheckForm(props: HealthCheckFormProps) {
  const policyCatalog = useContext(PolicyAccess);
  const [showDraftPolicy, setShowDraftPolicy] = useState(false);
  const [value, setValue] = useState(() =>
    healthCheckDefaults(
      props.check
        ? {
            ...props.check,
            instanceId: props.check.instanceId || "",
            endpointId: props.check.endpointId || "",
            path: props.check.directTarget?.path || props.check.metadata?.path || "",
            expectedStatus: props.check.metadata?.expectedStatus || "",
          }
        : {
            instanceId: props.instanceId || props.initialInstanceId || "",
            endpointId: props.endpointId || "",
          },
    ),
  );
  const initialDeployment = props.deployments?.find(
    (deployment) => deployment.id === props.instances.find(
      (instance) => instance.id === (props.check?.instanceId || props.instanceId || props.initialInstanceId),
    )?.deploymentId,
  );
  const [service, setService] = useState(props.serviceId || initialDeployment?.serviceId || "");
  const [environment, setEnvironment] = useState(props.check?.directTarget?.environmentId || props.environmentId || "");
  const [executionEnvironment, setExecutionEnvironment] = useState(props.check?.executionEnvironmentId || props.environmentId || "");
  const [targetSource, setTargetSource] = useState(
    props.check?.directTarget || !props.check && !props.instanceId && !props.initialInstanceId && !props.serviceId
      ? "direct" : "registered",
  );
  const [directAddress, setDirectAddress] = useState(props.check?.directTarget?.address ?? "");
  const [directPort, setDirectPort] = useState(props.check?.directTarget?.port?.toString() ?? "");
  const [scope, setScope] = useState("Instance");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [testing, setTesting] = useState(false);
  const [preview, setPreview] = useState<{
    result: HealthPreview;
    key: string;
    timeout: number;
  }>();
  const [testError, setTestError] = useState("");
  const [requestID, setRequestID] = useState("");
  const [requesting, setRequesting] = useState(false);
  const testRequest = useRef<AbortController>();
  const savePending = useRef(false);
  const [providers, setProviders] = useState<HealthProvider[]>([]);
  const [providerError, setProviderError] = useState(false);
  const [agentAdministration, setAgentAdministration] = useState(false);
  const [canAuthenticate, setCanAuthenticate] = useState(false);
  const [canConfigureDirect, setCanConfigureDirect] = useState(false);
  const [recipientSettings, setRecipientSettings] = useState<string[]>([]);
  const [directUser, setDirectUser] = useState("");
  const [directSecret, setDirectSecret] = useState("");
  const [inlineAction, setInlineAction] = useState("keep");
  const removeDirect = inlineAction === "remove";
  const [credentialEdit, setCredentialEdit] = useState(0);
  const [minimumTLSMode, setMinimumTLSMode] = useState("disable");
  const [options, setOptions] = useState<Record<string, string>>(
    props.check?.metadata ?? {},
  );
  const [changedOptions, setChangedOptions] = useState(false);
  const currentForm = JSON.stringify([
    value,
    options,
    service,
    environment,
    scope,
    targetSource,
    directAddress,
    directPort,
    executionEnvironment,
  ]);
  const initialForm = useRef(currentForm);
  useEffect(
    () => () => {
      const pending = testRequest.current;
      testRequest.current = undefined;
      pending?.abort();
    },
    [],
  );
  useEffect(() => {
    const controller = new AbortController();
    listHealthProviders(controller.signal)
      .then(
        ({
          providers,
          externalAuthenticationAvailable,
          directAuthenticationAvailable,
          directCredentialSettingsFields,
          agentAdministration,
          minimumTLSMode,
        }) => {
          if (!controller.signal.aborted) {
            setMinimumTLSMode(minimumTLSMode ?? "disable");
          }
          if (!controller.signal.aborted)
            setAgentAdministration(Boolean(agentAdministration));
          if (!controller.signal.aborted)
            setCanAuthenticate(Boolean(externalAuthenticationAvailable));
          if (!controller.signal.aborted)
            setCanConfigureDirect(Boolean(directAuthenticationAvailable));
          if (!controller.signal.aborted)
            setRecipientSettings(directCredentialSettingsFields ?? []);
          if (!controller.signal.aborted && Array.isArray(providers))
            setProviders(providers);
        },
      )
      .catch(() => {
        if (!controller.signal.aborted) setProviderError(true);
      });
    return () => controller.abort();
  }, []);
  const busy = saving || testing;
  const provider = providers.find((item) => item.type === value.type);
  const usesHttp = value.type.startsWith("HEALTH_CHECK_TYPE_HTTP");
  const editing = !!props.check;
  const sources = useAdminData<{
    agents: Agent[];
    canAssign: boolean;
    requiresReassignment?: boolean;
    assigned?: boolean;
  }>(
    props.check && agentAdministration
      ? agentsURL + "/options/checks/" + props.check.id
      : "",
    0,
  );
  const assignedAgent = sources.data?.agents?.find(
    (a) => a.assignedCheck === props.check?.id || Boolean(props.check && a.assignedChecks?.includes(props.check.id)),
  );
  const needsReplacement = Boolean(sources.data?.requiresReassignment);
  const unavailableAssignment = !assignedAgent && (needsReplacement || sources.data?.assigned);
  const [sourceChoice, setSourceChoice] = useState<string>();
  const tlsChoices = provider?.fields.find(
    ({ key }) => key === "tlsMode",
  )?.options;
  const authenticationMode = options.authenticationMode || "None";
  const selectedMode = options.tlsMode || "verify-full";
  const authenticated = authenticationMode !== "None";
  const direct = authenticationMode === "Direct";
  const actualMode = tlsChoices
    ? selectedMode
    : provider?.id === "https" ||
        provider?.id === "tls" ||
        (provider?.id === "http" && options.scheme === "https")
      ? "verify-full"
      : "disable";
  const operation =
    authenticated && provider?.id === "postgres"
      ? "postgres-readiness"
      : options.operation || provider?.defaultOperation || "";
  const operationDetails = provider?.operationDetails?.find(({id}) => id === operation);
  const fixedHTTP = Boolean(operationDetails?.path);
  const operationParameter = operationDetails?.parameter;
  const httpAuthenticationOptions = operationDetails?.authentication ?? (fixedHTTP ? [] : ["HttpsBearer", "HttpsBasic", "HttpsApiKey"]);
  const credentialMethod = options.credentialOperation || httpAuthenticationOptions[0];
  const httpOperation =
    usesHttp && (!operation || operation === "http-request");
  const availableOperations = (provider?.operations ?? []).filter((id) => {
    if (id === operation) return true;
    const details = provider?.operationDetails?.find((op) => op.id === id);
    if (details?.authenticationRequired ?? id === "postgres-readiness") return authenticated;
    if (id === "tls-handshake" && actualMode === "disable") return false;
    if (!authenticated) return true;
    const modes = details?.authentication;
    return Boolean(modes?.length && (!usesHttp || modes.includes(credentialMethod)));
  });
  const immutable = editing;
  const targets = props.instances.filter((instance) => {
    const d = props.deployments?.find((d) => d.id === instance.deploymentId);
    return (
      (!service || !props.deployments || (instance.serviceId ?? d?.serviceId) === service) &&
      (!environment || !props.deployments || environmentIdsForInstance(instance, props.deployments).includes(environment))
    );
  });
  const endpoints = props.endpoints.filter(
    (endpoint) => endpoint.instanceId === value.instanceId,
  );
  const selectedInstance = targets.find(
    (instance) => instance.id === value.instanceId,
  );
  const memberships = selectedInstance ? environmentIdsForInstance(selectedInstance, props.deployments ?? []) : [];
  const selectedExecutionEnvironment = memberships.includes(executionEnvironment) ? executionEnvironment : memberships.length === 1 ? memberships[0] : "";
  const deployment = props.deployments?.find((item) => item.environmentId === selectedExecutionEnvironment &&
    item.serviceId === (selectedInstance?.serviceId || service)) ?? props.deployments?.find((item) => item.id === selectedInstance?.deploymentId);
  const selectedService = props.services?.find(
    (item) => item.id === (deployment?.serviceId || service),
  );
  const selectedEndpoint = endpoints.find(
    (endpoint) => endpoint.id === value.endpointId,
  );
  const supportsPort = value.type !== "HEALTH_CHECK_TYPE_DNS";
  const directTargeting = targetSource === "direct";
  const sourceEnvironment = directTargeting ? environment : selectedExecutionEnvironment;
  const eligible = useAdminData<{agents: Agent[]; canAssign: boolean}>(
    agentAdministration && sourceEnvironment
      ? agentsURL + "/options/checks?environmentId=" + encodeURIComponent(sourceEnvironment)
      : "",
    0,
  );
  const selectedAgentID = sourceChoice ?? assignedAgent?.id ?? (unavailableAssignment ? "unavailable" : "");
  const supportsAgent = Boolean(operationDetails?.agentSupported) && !authenticated &&
    (operationDetails?.agentSettings ?? []).every(({key, options: allowed}) =>
      !options[key] || allowed.includes(options[key]));
  const agentChoices = [...(assignedAgent ? [assignedAgent] : []),
    ...(eligible.data?.agents ?? []).filter(({id}) => id !== assignedAgent?.id)];
  const selectedAgent = agentChoices.find(({id}) => id === selectedAgentID);
  const canAssign = eligible.data?.canAssign ?? sources.data?.canAssign ?? false;
  const inEnvironment = (a: Agent) => (a.environmentIds ?? [a.environmentId]).includes(sourceEnvironment);
  const agentIncompatibility = (a: Agent) =>
    agentOperationIssue(a, operationDetails?.agentCapability, sourceEnvironment) ||
      (!supportsAgent || scope !== "Instance" ? "Operation or credentials require Core" : "");

  const encryptedHTTP = value.type === "HEALTH_CHECK_TYPE_HTTPS" || options.scheme === "https";
  const operationPort = encryptedHTTP ? operationDetails?.httpsPort : operationDetails?.httpPort;
  const defaultPort = operationPort ?? (provider?.id === "http"
    ? options.scheme === "https" ? 443 : 80
    : provider?.id === "https" ? 443
    : provider?.id === "smtp" && options.smtpTransport === "implicit" ? 465
    : provider?.id === "rabbitmq" && operation !== "connect" && actualMode !== "disable" ? 5671
    : provider?.suggestedPorts?.[0]);
  const effectivePort = directTargeting
    ? directPort || defaultPort
    : options.portOverride || selectedEndpoint?.port || selectedInstance?.port;
  const effectiveHost = directTargeting ? directAddress.trim() : supportsPort
    ? selectedInstance?.address
    : options.recordName || selectedInstance?.address;
  const effectiveTarget = diagnosticTarget(
    effectiveHost,
    supportsPort ? effectivePort : undefined,
  );
  const displayTarget = effectiveTarget && usesHttp
    ? `${encryptedHTTP ? "https" : "http"}://${effectiveTarget}${operationDetails?.path || (httpOperation ? value.path || selectedEndpoint?.path || "/" : "")}`
    : effectiveTarget;
  // configuration() reads this while testInput is initialized below.
  const authSupported = Boolean(operationDetails?.authentication?.length ||
    (operationDetails && provider?.id === "postgres" && operation === provider.defaultOperation && provider.operationDetails?.some(({ authenticationRequired }) => authenticationRequired))) ||
    (!operationDetails && (usesHttp ? httpAuthenticationOptions.length > 0 && (httpOperation || fixedHTTP) :
      ["postgres", "redis"].includes(provider?.id ?? "") && operation !== "connect" && operation !== "tls-handshake"));
  const noAuthenticationAvailable = !operationDetails?.authenticationRequired ||
    (provider?.id === "postgres" && provider.operationDetails?.some(({ id, authenticationRequired }) =>
      id === provider.defaultOperation && id !== operation && !authenticationRequired)) === true;
  const targetInput = {
    instanceId: directTargeting ? "" : value.instanceId,
    endpointId: directTargeting ? "" : value.endpointId,
    executionEnvironmentId: directTargeting ? undefined : selectedExecutionEnvironment || undefined,
    directTarget: directTargeting ? {
      environmentId: environment,
      address: directAddress.trim(),
      ...(supportsPort ? { port: Number(effectivePort) } : {}),
      ...(usesHttp && !fixedHTTP && value.path ? { path: value.path } : {}),
    } : undefined,
  };
  const savedTarget = props.check?.directTarget;
  const targetChanged = !!props.check && (
    (props.check.instanceId || "") !== targetInput.instanceId ||
    (props.check.endpointId || "") !== targetInput.endpointId ||
    !directTargeting && !savedTarget && (props.check.executionEnvironmentId ?? selectedExecutionEnvironment) !== selectedExecutionEnvironment ||
    savedTarget?.environmentId !== targetInput.directTarget?.environmentId ||
    savedTarget?.address !== targetInput.directTarget?.address ||
    (savedTarget?.port || 0) !== (targetInput.directTarget?.port || 0) ||
    (savedTarget?.path || "") !== (targetInput.directTarget?.path || "")
  );
  const testInput = {
    ...targetInput,
    type: value.type,
    timeoutSeconds: value.timeoutSeconds,
    intervalSeconds: value.intervalSeconds,
    metadata: configuration(),
  };
  const modePermitted = (mode: string) =>
    tlsModes.indexOf(mode) >= tlsModes.indexOf(minimumTLSMode);
  const transportApplies =
    !!provider &&
    provider.id !== "dns" &&
    provider.verificationLevel !== "Network" &&
    operation !== "connect";
  const transportDenied = transportApplies && !modePermitted(actualMode);
  const transportError = transportDenied
    ? "The deployment setting health.minimumTLSMode prohibits this transport mode."
    : errors.tlsMode;
  const external = authenticationMode === "ExternalSecretProvider";
  const directPath = "/api/v1/security/health-credentials/";
  const directSaved = useAdminData<{ configured: boolean }>(
    direct && canConfigureDirect && props.check
      ? directPath + encodeURIComponent(props.check.id)
      : "",
  );
  const recipientChanged = changedOptions && recipientSettings.some((key) =>
    (testInput.metadata[key] ?? "") !== (props.check?.metadata?.[key] ?? ""),
  );
  const directMayKeep = editing && !targetChanged && !recipientChanged && (directSaved.data?.configured ||
    !canConfigureDirect && props.check?.metadata?.authenticationMode === "Direct");
  const directInput =
    direct && directSecret && (!directSaved.data?.configured || targetChanged || inlineAction === "replace")
      ? { username: directUser || undefined, secret: directSecret }
      : undefined;
  const credentials = useCheckCredentials(
    targetChanged ? "" : props.check?.id ?? "",
    testInput,
    external && Boolean(targetInput.instanceId || targetInput.directTarget?.environmentId && targetInput.directTarget.address),
    props.check?.metadata?.authenticationMode === "ExternalSecretProvider" && !targetChanged,
  );
  const configurationEdited = currentForm !== initialForm.current ||
    credentials.dirty || credentialEdit > 0 || sourceChoice !== undefined;
  const sync = useAdminData<MonitorSynchronization[]>(
    props.check && selectedAgent && !configurationEdited
      ? agentsURL + "/" + encodeURIComponent(selectedAgent.id) + "/monitors" : "",
  );
  const synchronizedMonitor = sync.data?.find(({ id }) => id === props.check?.id);
  const agentRequestDisabled = configurationEdited || !props.check || !canAssign ||
    synchronizedMonitor?.status !== "Synchronized" || selectedAgent?.connectivity !== "Online" ||
    selectedAgent?.readiness !== "Ready";
  useDialogFormState({
    dirty: !saved && configurationEdited,
    saving,
  });
  const pendingCheck = useRef<HealthCheck>();
  const testKey = JSON.stringify([
    selectedAgentID,
    credentialEdit,
    external ? credentials.selection : null,
    testInput,
    effectiveTarget,
    selectedEndpoint?.path,
  ]);
  function change(patch: Partial<HealthCheckValue>) {
    if (patch.instanceId !== undefined || patch.endpointId !== undefined || directTargeting && patch.path !== undefined)
      resetTargetCredentials();
    setValue((current) => ({ ...current, ...patch }));
    setErrors({});
    setError("");
    setTestError("");
  }
  function resetTargetCredentials() {
    setDirectUser("");
    setDirectSecret("");
    setInlineAction("keep");
    credentials.reset();
    setPreview(undefined);
  }
  function applyHTTPAddress() {
    if (!usesHttp || !directAddress.includes("://")) return;
    try {
      const url = new URL(directAddress.trim());
      if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || url.search || url.hash ||
        value.type === "HEALTH_CHECK_TYPE_HTTPS" && url.protocol !== "https:")
        throw Error();
      setDirectAddress(url.hostname.replace(/^\[|\]$/g, ""));
      setDirectPort(url.port || (url.protocol === "https:" ? "443" : "80"));
      if (value.type === "HEALTH_CHECK_TYPE_HTTP") setConfiguration("scheme", url.protocol.slice(0, -1));
      if (!fixedHTTP) change({ path: url.pathname });
    } catch {
      setErrors({ address: "Use an HTTP URL without credentials, query parameters or a fragment." });
    }
  }
  function setConfiguration(key: string, val: string) {
    setOptions((current) => ({
      ...current,
      [key]: val,
    }));
    setChangedOptions(true);
    setErrors({});
    setTestError("");
  }
  function configuration(): Record<string, string> {
    const fields =
      provider?.fields.map(({ key }) => key) ??
      (usesHttp ? ["path", "expectedStatus"] : []);
    const data: Record<string, string> = {};
    for (const key of [
      ...fields,
      "impact",
      "latencyWarningMs",
      "jitterSeconds",
      ...(supportsPort ? ["portOverride"] : []),
      ...(authenticated && authSupported ? ["credentialOperation"] : []),
    ]) {
      if (usesHttp && !httpOperation && ["path", "expectedStatus", "httpMethod", "expectedBody", "jsonField", "jsonOperator", "jsonValue"].includes(key)) continue;
      if (directTargeting && ["path", "recordName", "portOverride"].includes(key)) continue;
      const fieldValue =
        key === "path"
          ? value.path
          : key === "expectedStatus"
            ? value.expectedStatus
            : options[key];
      if (fieldValue) data[key] = fieldValue;
    }
    if (operationParameter && options[operationParameter.key]) data[operationParameter.key] = options[operationParameter.key];
    if (authenticated && usesHttp && authSupported && credentialMethod) data.credentialOperation = credentialMethod;
    if (tlsChoices) data.tlsMode = selectedMode;
    if (options.authenticationMode && authSupported)
      data.authenticationMode = options.authenticationMode;
    if (operation) data.operation = operation;
    if (usesHttp && options.scheme) data.scheme = options.scheme;
    return data;
  }
  async function test() {
    if (testRequest.current || savePending.current || selectedAgentID) return;
    const invalid = executionErrors();
    if (Object.keys(invalid).length) {
      setErrors(invalid);

      return;
    }
    const controller = new AbortController();
    testRequest.current = controller;
    setTesting(true);

    setTestError("");
    setPreview(undefined);
    try {
      const result = await testHealthCheck({
        ...testInput,
        ...(props.check && !targetChanged && sourceChoice === undefined
          ? { checkId: props.check.id } : {}),
        ...(external ? { credentialMapping: credentials.selection } : {}),
        ...(directInput ? { directCredentials: directInput } : {}),
      }, controller.signal);
      if (testRequest.current === controller)
        setPreview({ result, key: testKey, timeout: testInput.timeoutSeconds });
    } catch (failure) {
      if (testRequest.current !== controller) return;
      if (failure instanceof APIError) applyFieldErrors(failure);
      setTestError(
        failure instanceof Error
          ? failure.message
          : "Unable to test this check.",
      );
    } finally {
      if (testRequest.current === controller) {
        testRequest.current = undefined;
        setTesting(false);
      }
    }
  }
  async function requestExecution() {
    if (agentRequestDisabled || requesting || !selectedAgent || !synchronizedMonitor) return;
    setRequesting(true);
    setTestError("");
    setRequestID("");
    try {
      const request = await requestMonitorExecution(selectedAgent.id, synchronizedMonitor);
      setRequestID(request.id);
    } catch (failure) {
      setTestError(failure instanceof Error ? failure.message : "Unable to request execution.");
    } finally {
      setRequesting(false);
    }
  }
  function cancelTest() {
    testRequest.current?.abort();
    testRequest.current = undefined;
    setTesting(false);
  }
  function executionErrors() {
    const next: Record<string, string> = {};
    if (!directTargeting && memberships.length > 1 && !selectedExecutionEnvironment) next.executionEnvironmentId = "Select an execution environment.";
    if (direct && (scope !== "Instance" || (!directInput && !removeDirect &&
      (!directMayKeep || inlineAction === "replace"))))
      next.authenticationMode = "Enter credentials for this target.";
    if (direct && directInput && (provider?.id === "postgres" || credentialMethod === "HttpsBasic") && !directInput.username)
      next.authenticationMode = "Enter the username for this operation.";
    if (direct && removeDirect && value.enabled)
      next.authenticationMode = "Disable the check or change its credential source before removing the stored credentials.";
    if (external && (!credentials.valid || scope !== "Instance"))
      next.authenticationMode =
        "Select compatible approved references for this target.";
    if (directTargeting) {
      if (!environment) next.environmentId = "Select an environment.";
      if (!directAddress.trim() || directAddress.includes("://"))
        next.address = "Enter a destination hostname, IP address, or supported HTTP URL.";
      if (supportsPort && (!Number.isInteger(Number(effectivePort)) || Number(effectivePort) < 1 || Number(effectivePort) > 65535))
        next.port = "Use a port from 1 to 65535.";
    } else if (!value.instanceId) {
      next.instanceId = "Select a registered instance.";
    }
    if (
      !Number.isInteger(value.timeoutSeconds) ||
      value.timeoutSeconds < 1 ||
      value.timeoutSeconds > 300
    )
      next.timeoutSeconds = "Use 1 to 300 seconds.";
    if (!Number.isInteger(value.intervalSeconds) || value.intervalSeconds < 1)
      next.intervalSeconds = "Use a positive interval.";
    const override = options.portOverride;
    if (
      supportsPort && !directTargeting &&
      override &&
      (!/^[0-9]+$/.test(override) ||
        Number(override) < 1 ||
        Number(override) > 65535)
    )
      next.portOverride = "Use a port from 1 to 65535.";
    if (editing && agentAdministration && (sources.loading || sources.error) && sourceChoice === undefined)
      next.executionSource = "Retry after the saved execution source can be loaded.";
    else if (selectedAgentID && (!selectedAgent || !inEnvironment(selectedAgent)))
      next.executionSource = "Choose an execution source authorized for this environment.";
    else if (selectedAgent && agentIncompatibility(selectedAgent))
      next.executionSource = agentIncompatibility(selectedAgent);
    return next;
  }
  function applyFieldErrors(failure: APIError) {
    setErrors(
      Object.fromEntries(
        Object.entries(failure.fields).map(([field, messages]) => [
          field,
          messages.join(" "),
        ]),
      ),
    );
  }
  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (savePending.current || testRequest.current || saved || transportDenied)
      return;
    const validation = (
      editing ? healthCheckEditSchema : healthCheckSchema
    ).safeParse(value);
    const next = executionErrors();
    if (!validation.success)
      for (const issue of validation.error.issues)
        next[issue.path[0] as keyof HealthCheckValue] = issue.message;
    if (
      !directTargeting && (!editing || targetChanged) &&
      !targets.some((instance) => instance.id === value.instanceId)
    )
      next.instanceId = "Select an instance in this scope.";
    if (
      !directTargeting && (!editing || targetChanged) &&
      value.endpointId &&
      !endpoints.some((endpoint) => endpoint.id === value.endpointId)
    )
      next.endpointId = "Select an endpoint belonging to this instance.";
    if (Object.keys(next).length) {
      setErrors(next);

      return;
    }
    savePending.current = true;
    setSaving(true);
    setError("");
    try {
      const check =
        editing || pendingCheck.current
          ? await updateHealthCheck({
              id: props.check?.id ?? pendingCheck.current!.id,
              agentId: sourceChoice,
              ...(targetChanged ? targetInput : {}),
              enabled: value.enabled,
              intervalSeconds: value.intervalSeconds,
              timeoutSeconds: value.timeoutSeconds,
              failuresBeforeUnhealthy: value.failuresBeforeUnhealthy,
              successesBeforeHealthy: value.successesBeforeHealthy,
              description: value.description,
              ...(changedOptions || targetChanged ||
              props.check?.metadata?.reconfigurationRequired
                ? { metadata: configuration(), replaceConfiguration: true }
                : {}),
            })
          : scope !== "Instance" && selectedService
            ? await saveHealthPolicy(selectedService.name, {
                instanceId: value.instanceId,
                environmentId:
                  scope === "Environment"
                    ? selectedExecutionEnvironment
                    : "",
                endpointName: selectedEndpoint?.name ?? "",
                type: value.type,
                name: value.name.trim(),
                enabled: value.enabled,
                description: value.description,
                intervalSeconds: value.intervalSeconds,
                timeoutSeconds: value.timeoutSeconds,
                failuresBeforeUnhealthy: value.failuresBeforeUnhealthy,
                successesBeforeHealthy: value.successesBeforeHealthy,
                metadata: configuration(),
              })
            : await createHealthCheck({
                ...value,
                ...targetInput,
                agentId: sourceChoice || undefined,
                name: value.name.trim(),
                metadata: configuration(),
              });
      pendingCheck.current = check;
      if (direct && (directInput || removeDirect)) {
        try {
          await changeDirectHealthCredentials(
            directPath + encodeURIComponent(check.id),
            removeDirect ? undefined : directInput,
          );
        } catch (e) {
          throw new Error(
            "Check settings were saved. The credential change failed. " +
              (e instanceof Error ? e.message : ""),
          );
        }
        setDirectUser("");
        setDirectSecret("");
        setInlineAction("keep");
      }
      if (external) {
        try {
          await credentials.persist(
            check.id,
            authenticationMode,
            props.check?.metadata?.authenticationMode ===
              "ExternalSecretProvider" && !targetChanged,
          );
        } catch (e) {
          throw new Error(
            "Check settings were saved. Credential configuration still needs review. " +
              (e instanceof Error ? e.message : ""),
          );
        }
      }
      setSaved(true);
      try {
        notify.success("Health check saved", check.name);
        await props.onSaved(check);
      } catch {
        setError(
          "Health check saved, but the view could not refresh. Close this form and refresh the page.",
        );
      }
    } catch (e) {
      let message =
        e instanceof Error ? e.message : "Could not save health monitoring.";
      if (e instanceof APIError && e.code === "already_exists") {
        message = directTargeting
          ? "A check with this name already exists in this environment."
          : "A check with this name already exists on this instance.";
      }
      if (e instanceof APIError) applyFieldErrors(e);
      setError(message);
    } finally {
      savePending.current = false;
      setSaving(false);
    }
  }
  const actions = (
    <>
      <DialogCancel variant="ghost" disabled={saving} onClick={props.onCancel}>
        Cancel
      </DialogCancel>
      {selectedAgentID ? <Button
        disabled={busy || requesting || agentRequestDisabled}
        loading={requesting}
        onClick={() => void requestExecution()}
      >
        Request execution
      </Button> : <Button
        disabled={
          busy ||
          (!targetInput.instanceId && !targetInput.directTarget?.address) ||
          transportDenied ||
          needsReplacement ||
          removeDirect
        }
        loading={testing}
        onClick={() => void test()}
      >
        {testing ? "Testing…" : "Test check"}
      </Button>}
      <Button
        type="submit"
        variant="primary"
        disabled={busy || saved || transportDenied}
        loading={saving}
      >
        {editing ? "Save changes" : "Create health check"}
      </Button>
    </>
  );
  const configurationPanel = (
    <div className="health-configuration">
      {providerError && (
        <p className="text-xs text-[var(--text-muted)]">
          The provider catalogue could not be loaded. Basic checks remain
          available.
        </p>
      )}
      <section
        className="health-form-section"
        aria-label="General configuration"
      >
        <h3>General</h3>
        {props.check?.metadata?.reconfigurationRequired && (
          <p className="health-form-description" role="status">
            This check was paused during the upgrade. Review the operation and
            connection settings before enabling it.
          </p>
        )}
        <FormField label="Type" error={errors.type}>
          <SelectList
            disabled={immutable || busy}
            value={value.type}
            searchLabel="Search check type"
            options={[
              ...(!providers.length
                ? [
                    { value: "HEALTH_CHECK_TYPE_HTTP", label: "HTTP" },
                    { value: "HEALTH_CHECK_TYPE_HTTPS", label: "HTTPS" },
                    { value: "HEALTH_CHECK_TYPE_TCP", label: "TCP" },
                    { value: "HEALTH_CHECK_TYPE_GRPC_HEALTH", label: "gRPC" },
                  ]
                : []),
              ...(editing &&
              !provider &&
              !["HTTP", "HTTPS", "TCP", "GRPC_HEALTH"].some(
                (type) => `HEALTH_CHECK_TYPE_${type}` === value.type,
              )
                ? [
                    {
                      value: value.type,
                      label: value.type.replace("HEALTH_CHECK_TYPE_", ""),
                    },
                  ]
                : []),
            ]}
            groups={[...new Set(providers.map(({ category }) => category))].map(
              (category) => ({
                label: category,
                options: providers
                  .filter((item) => item.category === category)
                  .map((item) => ({ value: item.type, label: item.name })),
              }),
            )}
            onChange={(type) => {
              const template = providers.find((item) => item.type === type);
              const defaults = Object.fromEntries(
                template?.fields
                  .filter((field) => field.default)
                  .map((field) => [field.key, field.default!]) ?? [],
              );
              setOptions({
                ...defaults,
                ...(authSupported &&
                ["http", "https", "redis", "postgres"].includes(
                  template?.id ?? "",
                )
                  ? {
                      authenticationMode,
                    }
                  : {}),
                ...(usesHttp &&
                ["http", "https"].includes(template?.id ?? "") &&
                options.credentialOperation
                  ? { credentialOperation: options.credentialOperation }
                  : {}),
              });
              change({
                type,
                path: defaults.path ?? "",
                expectedStatus: defaults.expectedStatus ?? "",
                ...(template
                  ? {
                      name: template.suggestedName,
                      intervalSeconds: template.intervalSeconds,
                      timeoutSeconds: template.timeoutSeconds,
                      failuresBeforeUnhealthy: template.failureThreshold,
                      successesBeforeHealthy: template.recoveryThreshold,
                    }
                  : {}),
              });
            }}
          />
        </FormField>

        <FormField label="Check name" error={errors.name}>
          <Input
            readOnly={immutable}
            value={value.name}
            disabled={busy}
            onChange={(e) => change({ name: e.target.value })}
          />
        </FormField>
        {props.environments?.length &&
        (directTargeting || (!props.environmentId && !props.instanceId)) ? (
          <Choice
            label="Environment"
            error={errors.environmentId}
            value={environment}
            disabled={
              busy || saved || Boolean(props.instanceId && !directTargeting)
            }
            placeholder={
              directTargeting
                ? "Select an environment"
                : "All accessible environments"
            }
            choices={(props.environments ?? []).map((env) => ({
              value: env.id,
              label: env.name,
            }))}
            set={(id) => {
              setScope("Instance");
              setEnvironment(id);
              change({ instanceId: "", endpointId: "" });
            }}
          />
        ) : null}
      </section>
      <section className="health-form-section" aria-label="Target">
        <h3>Target</h3>
        <FormField label="Target source" className={directTargeting ? "health-form-wide" : undefined}>
          <Select value={targetSource} disabled={busy} onChange={(e) => {
            resetTargetCredentials();
            setScope("Instance");
            setTargetSource(e.target.value);
            if (e.target.value === "registered" && props.instanceId) {
              setEnvironment(props.environmentId || "");
              setExecutionEnvironment(props.check?.executionEnvironmentId || props.environmentId || "");
              change({ instanceId: props.instanceId, endpointId: props.endpointId || props.check?.endpointId || "" });
            }
          }}>
            <option value="registered">Registered service</option>
            <option value="direct">Direct endpoint</option>
          </Select>
        </FormField>
        {directTargeting ? (
          <>
            <FormField label={usesHttp ? "Hostname, IP address or URL" : supportsPort ? "Hostname or IP address" : "DNS query name"} error={errors.address}>
              <Input value={directAddress} disabled={busy} onBlur={applyHTTPAddress} onChange={(e) => {
                resetTargetCredentials();
                setDirectAddress(e.target.value);
              }} />
            </FormField>
            {supportsPort && (
              <FormField label="Port" error={errors.port}>
                <Input type="number" min={1} max={65535} value={directPort} placeholder={defaultPort?.toString()} disabled={busy} onChange={(e) => {
                  resetTargetCredentials();
                  setDirectPort(e.target.value);
                }} />
              </FormField>
            )}
          </>
        ) : (
          <>
            {props.services && !props.instanceId && !props.serviceId && (
              <FormField label="Service">
                <ServiceIdentityPicker
                  services={props.services}
                  value={service}
                  disabled={busy || saved}
                  onChange={(id) => {
                    setScope("Instance");
                    setService(id);
                    change({ instanceId: "", endpointId: "" });
                  }}
                />
              </FormField>
            )}
            {!props.instanceId && (
              <Choice
                label="Instance"
                error={errors.instanceId}
                value={value.instanceId}
                disabled={busy || saved}
                placeholder="Select instance"
                choices={targets.map((instance) => ({
                  value: instance.id,
                  label: `${instance.name} · ${instance.address}`,
                }))}
                set={(id) => {
                  setExecutionEnvironment(environment);
                  change({ instanceId: id, endpointId: "" });
                }}
              />
            )}
            {memberships.length > 1 && <Choice
              label="Execution environment" error={errors.executionEnvironmentId} required
              value={selectedExecutionEnvironment} disabled={busy || saved}
              placeholder="Select an execution environment"
              choices={memberships.map((id) => ({ value: id, label: props.environments?.find((item) => item.id === id)?.name ?? id }))}
              set={(id) => { resetTargetCredentials(); setExecutionEnvironment(id); }} />}
            <Choice
              label="Endpoint"
              error={errors.endpointId}
              className="health-form-wide"
              disabled={busy}
              value={value.endpointId}
              set={(id) => change({ endpointId: id })}
              placeholder="Instance address"
              choices={endpoints.map((endpoint) => ({
                value: endpoint.id,
                label: formatEndpointLabel(endpoint),
              }))}
            />
            {!editing && !props.instanceId && selectedService && deployment && memberships.length < 2 && (
              <FormField label="Apply to">
                <Select value={scope} disabled={busy} onChange={(event) => setScope(event.target.value)}>
                  <option>Instance</option>
                  <option>Environment</option>
                  <option>Service</option>
                </Select>
              </FormField>
            )}
          </>
        )}
        {displayTarget && (
          <p className="health-form-description">
            Target <span className="font-mono break-all">{displayTarget}</span>
          </p>
        )}
        {targetChanged && (
          <p className="health-form-description" role="status">
            Changing the target starts a new measurement period and removes saved credential bindings. Earlier results stay in history.
          </p>
        )}
      </section>
      <section className="health-form-section" aria-label="Connection">
        <h3>Connection</h3>
        {supportsPort && !directTargeting && (
          <FormField label="Port override" error={errors.portOverride}>
            <Input
              type="number"
              min={1}
              max={65535}
              value={options.portOverride ?? ""}
              disabled={busy}
              onChange={(event) =>
                setConfiguration("portOverride", event.target.value)
              }
            />
          </FormField>
        )}
        <FormField label="Execution source" error={errors.executionSource}>
          <Select
            value={selectedAgentID}
            disabled={busy || saved || sources.loading || !canAssign}
            onChange={(event) => {
              const selected = event.target.value;
              setSourceChoice(selected === (assignedAgent?.id ?? (unavailableAssignment ? "unavailable" : "")) ? undefined : selected);
              setErrors({});
              setTestError("");
            }}
          >
            <option value="">Alauda Core</option>
            {unavailableAssignment && <option value="unavailable" disabled>{needsReplacement ? "Assigned Agent was deleted" : "Assigned Agent unavailable"}</option>}
            {selectedAgentID && selectedAgentID !== "unavailable" && !selectedAgent &&
              <option value={selectedAgentID} disabled>Previously selected Agent</option>}
            {agentChoices.map((a) => (
              <option key={a.id} value={a.id} disabled={Boolean(agentIncompatibility(a))}>
                {a.name} / {a.connectivity} / {a.readiness}{agentIncompatibility(a) && ` / ${agentIncompatibility(a)}`}
              </option>
            ))}
          </Select>
          <small>
            {sources.error || eligible.error ? "Agent choices could not be loaded." :
              scope !== "Instance" ? "Shared monitor policies use Alauda Core. Choose an individual instance to use an Agent." :
              needsReplacement && sourceChoice === undefined ? "Choose Core or an eligible replacement Agent." :
              !supportsAgent ? "Choose a supported credentialless operation to use an Agent." :
              !sourceEnvironment ? "Select an environment to find eligible Agents." :
              !canAssign && agentAdministration ? "Changing the executor requires Agent assignment permission over HTTPS." :
              selectedAgent ? `DNS and connections will run from ${selectedAgent.name}.` :
              "DNS and connections will run from Alauda Core."}
          </small>
        </FormField>
        {selectedAgentID && <p className="health-form-description" role="status">
          {!props.check || configurationEdited
            ? "Save this health check before it can be synchronized and executed by the selected agent."
            : sync.error || (sync.loading ? "Checking synchronization status…"
              : synchronizedMonitor?.status === "Synchronized"
                ? (agentRequestDisabled ? "The monitor is synchronized. Request execution when the Agent is available and you have assignment permission." : "The monitor is synchronized and ready for an execution request.")
                : synchronizedMonitor?.status === "Failed" ? executionReason(synchronizedMonitor.reasonCode) ?? "The Agent could not apply this configuration. Inspect its synchronization diagnostics."
                  : "Waiting for the agent to retrieve and apply this configuration.")}
        </p>}
        {props.check && !configurationEdited && synchronizedMonitor?.status === "Failed" &&
          synchronizedMonitor.reasonCode && (
          <MonitorNetworkAuthorization checkId={props.check.id} reason={synchronizedMonitor.reasonCode} />
        )}
        {policyCatalog && selectedAgent && (!props.check || configurationEdited) && effectiveHost && effectivePort && sourceEnvironment && provider && (
          <>
            <Button type="button" size="sm" onClick={() => setShowDraftPolicy(true)}>Evaluate network policy</Button>
            {showDraftPolicy && <PolicyEvaluatorDialog catalog={policyCatalog} onClose={() => setShowDraftPolicy(false)} initial={{
              host: effectiveHost,
              port: Number(effectivePort),
              protocol: usesHttp ? encryptedHTTP ? "https" : "http" : provider.id,
              environmentId: sourceEnvironment,
              serviceId: directTargeting ? "*" : selectedInstance?.serviceId || "*",
              executionSource: "Agent",
              agentId: selectedAgent.id,
              httpPath: usesHttp ? operationDetails?.path || value.path || selectedEndpoint?.path || "/" : undefined,
              httpMethod: usesHttp ? options.httpMethod || "GET" : undefined,
            }} />}
          </>
        )}
        {requestID && !configurationEdited && <p className="health-form-description" role="status">
          Execution requested. <a href={`/execution-queue?requestId=${encodeURIComponent(requestID)}`}>View request status</a>
        </p>}
        {(httpOperation || fixedHTTP) && (
          <FormField label="HTTP path" error={errors.path}>
            <Input
              disabled={busy}
              readOnly={fixedHTTP}
              placeholder={selectedEndpoint?.path || "/"}
              value={operationDetails?.path || value.path}
              onChange={(e) => {
                setChangedOptions(true);
                change({ path: e.target.value });
              }}
            />
          </FormField>
        )}
        {provider?.id === "postgres" &&
          (authenticated ||
            (actualMode === "disable" && selectedMode === "disable")) && (
            <FormField label="Database" error={errors.database}>
              <Input
                disabled={busy}
                value={options.database ?? ""}
                placeholder="postgres"
                onChange={(e) => setConfiguration("database", e.target.value)}
              />
            </FormField>
          )}
        {transportApplies && (
          <>
            {tlsChoices ? (
              <FormField label="TLS mode" error={transportError}>
                <Select
                  value={selectedMode}
                  disabled={busy}
                    onChange={(event) => {
                      if (provider?.id === "smtp" && event.target.value === "disable") setConfiguration("smtpTransport", "starttls");
                      setConfiguration("tlsMode", event.target.value);
                    }}
                >
                  {tlsChoices.map((mode) => (
                    <option
                      key={mode}
                      value={mode}
                      disabled={!modePermitted(mode)}
                    >
                      {tlsLabels[mode]}
                      {!modePermitted(mode) ? " (deployment minimum)" : ""}
                    </option>
                  ))}
                </Select>
              </FormField>
            ) : (
              <p>{tlsLabels[actualMode]}</p>
            )}
            {provider?.id === "smtp" && actualMode !== "disable" && (
              <FormField label="SMTP TLS negotiation" error={errors.smtpTransport}>
                <Select value={options.smtpTransport || "starttls"} disabled={busy} onChange={(e) => setConfiguration("smtpTransport", e.target.value)}>
                  <option value="starttls">STARTTLS</option>
                  <option value="implicit">Implicit TLS</option>
                </Select>
              </FormField>
            )}
            {actualMode !== "verify-full" && (
              <p className="health-form-description health-transport-warning">
                <TriangleAlert size={14} aria-hidden="true" />{" "}
                {actualMode === "disable" && authenticated
                  ? "Connection traffic and authentication data may be exposed to network interception."
                  : tlsDescriptions[actualMode]}
              </p>
            )}
            {actualMode === "verify-full" && tlsChoices && (
              <p className="health-form-description">
                Server identity {effectiveHost || "from the target"} uses
                executor trust roots.
              </p>
            )}
            {!tlsChoices && transportError && (
              <p role="alert">{transportError}</p>
            )}
          </>
        )}
      </section>
      {authSupported && (
        <>
          <CredentialFields
            mode={authenticationMode}
            change={(source) => {
              setOptions((current) => {
                const next: Record<string, string> = {
                  ...current,
                  authenticationMode: source,
                };
                if (provider?.id === "postgres" && source === "None" && next.operation === "postgres-readiness") delete next.operation;
                if (source === "None") delete next.credentialOperation;
                return next;
              });
              setChangedOptions(true);
              setDirectUser("");
              setDirectSecret("");
              setInlineAction("keep");
              setCredentialEdit((n) => n + 1);
              setErrors({});
            }}
            binding={credentials}
            disabled={busy}
            directAvailable={canConfigureDirect && scope === "Instance"}
            externalAvailable={canAuthenticate && scope === "Instance"}
            noAuthenticationAvailable={noAuthenticationAvailable}
            environments={new Map((props.environments ?? []).map(({ id, name }) => [id, name]))}
          />
          {authenticated && usesHttp && (
            <FormField label="HTTP authentication">
              <Select
                value={credentialMethod}
                disabled={busy}
                onChange={(e) =>
                  setConfiguration("credentialOperation", e.target.value)
                }
              >
                {httpAuthenticationOptions.map((mode) => <option key={mode} value={mode}>{({HttpsBearer: "Bearer token", HttpsBasic: "Basic authentication", HttpsApiKey: "X-API-Key"} as Record<string, string>)[mode]}</option>)}
              </Select>
            </FormField>
          )}
          {direct && directSaved.loading && <p className="health-form-description" role="status">Checking stored credentials\u2026</p>}
          {direct && directSaved.error && <p role="alert">{directSaved.error}</p>}
          {direct && canConfigureDirect && !directSaved.loading && (
            <div className="health-advanced-fields">
              {directSaved.data?.configured && recipientChanged && <p className="health-form-description">
                Enter credentials for the updated connection settings.
              </p>}
              {directSaved.data?.configured && !targetChanged && !recipientChanged && (
                <FormField label="Stored credentials" hint="Credentials are encrypted at rest.">
                  <Select value={inlineAction} disabled={busy} onChange={(event) => {
                    setInlineAction(event.target.value);
                    setDirectUser("");
                    setDirectSecret("");
                    setCredentialEdit((n) => n + 1);
                  }}>
                    <option value="keep">Keep configured credentials</option>
                    <option value="replace">Replace credentials</option>
                    <option value="remove">Remove credentials</option>
                  </Select>
                </FormField>
              )}
              {(!directMayKeep || inlineAction === "replace") && <>
                {(!usesHttp || credentialMethod === "HttpsBasic") && (
                  <FormField label={provider?.id === "redis" ? "Username (optional)" : "Username"}>
                    <Input autoComplete="off" disabled={busy} value={directUser} onChange={(event) => {
                      setDirectUser(event.target.value);
                      setCredentialEdit((n) => n + 1);
                    }} />
                  </FormField>
                )}
                <FormField label={usesHttp && credentialMethod !== "HttpsBasic" ? "Token or API key" : "Password"}
                  hint="Credentials are encrypted at rest.">
                  <Input type="password" autoComplete="new-password" disabled={busy} value={directSecret}
                    onChange={(event) => {
                      setDirectSecret(event.target.value);
                      setCredentialEdit((n) => n + 1);
                    }} />
                </FormField>
              </>}
            </div>
          )}
          {errors.authenticationMode && (
            <p role="alert">{errors.authenticationMode}</p>
          )}
        </>
      )}
      <section className="health-form-section" aria-label="Verification">
        <h3>Verification</h3>
        {availableOperations.length > 1 ? (
          <FormField label="Operation" error={errors.operation}>
            <Select
              value={operation}
              disabled={busy}
              onChange={(e) => setConfiguration("operation", e.target.value)}
            >
              {availableOperations.map((id) => (
                  <option key={id} value={id}>
                    {provider?.operationDetails?.find((op) => op.id === id)?.name ?? healthOperationLabels[id] ?? id}
                  </option>
                ))}
            </Select>
          </FormField>
        ) : (
          <p className="health-form-description">
            {operationDetails?.name ?? healthOperationLabels[operation] ?? "Successful connection"}
          </p>
        )}
        {operationDetails?.description && <p className="health-form-description">{operationDetails.description}</p>}
        {operationParameter?.options && (
          <FormField label={operationParameter.label} error={errors[operationParameter.key]}>
            <Select value={options[operationParameter.key] || operationParameter.default} disabled={busy} onChange={(e) => setConfiguration(operationParameter.key, e.target.value)}>
              {operationParameter.options.map((option) => <option value={option} key={option}>{option === "yellow" ? "Green or yellow" : "Green only"}</option>)}
            </Select>
          </FormField>
        )}
        {httpOperation && (
          <>
            <FormField label="Method">
              <Select
                value={options.httpMethod || "GET"}
                disabled={busy}
                onChange={(e) => {
                  const method = e.target.value;
                  setOptions((current) => ({
                    ...current,
                    httpMethod: method,
                    ...(method === "HEAD"
                      ? {
                          expectedBody: "",
                          jsonField: "",
                          jsonOperator: "",
                          jsonValue: "",
                        }
                      : {}),
                  }));
                  setChangedOptions(true);
                }}
              >
                <option>GET</option>
                <option>HEAD</option>
              </Select>
            </FormField>
            <FormField label="Expected status" error={errors.expectedStatus}>
              <Input
                disabled={busy}
                placeholder="200?299"
                value={value.expectedStatus}
                onChange={(e) => {
                  setChangedOptions(true);
                  change({ expectedStatus: e.target.value });
                }}
              />
            </FormField>
            {options.httpMethod !== "HEAD" && (
              <details
                className="health-form-wide"
                open={
                  Boolean(options.expectedBody || options.jsonField) ||
                  undefined
                }
              >
                <summary>Response validation</summary>
                <div className="health-advanced-fields">
                  <FormField
                    label="Expected response text"
                    error={errors.expectedBody}
                  >
                    <Input
                      value={options.expectedBody ?? ""}
                      disabled={busy}
                      onChange={(e) =>
                        setConfiguration("expectedBody", e.target.value)
                      }
                    />
                  </FormField>
                  <FormField label="JSON field" error={errors.jsonField}>
                    <Input
                      placeholder="$.status"
                      value={options.jsonField ?? ""}
                      disabled={busy}
                      onChange={(e) => {
                        const field = e.target.value;
                        setOptions((current) => ({
                          ...current,
                          jsonField: field,
                          jsonOperator: field
                            ? current.jsonOperator || "equals"
                            : "",
                          jsonValue: field ? current.jsonValue || "" : "",
                        }));
                        setChangedOptions(true);
                      }}
                    />
                  </FormField>
                  {options.jsonField && (
                    <>
                      <FormField label="Comparison" error={errors.jsonOperator}>
                        <Select
                          value={options.jsonOperator}
                          disabled={busy}
                          onChange={(e) => {
                            const jsonOperator = e.target.value;
                            setOptions((current) => ({
                              ...current,
                              jsonOperator,
                              ...(jsonOperator === "exists"
                                ? { jsonValue: "" }
                                : {}),
                            }));
                            setChangedOptions(true);
                          }}
                        >
                          <option value="equals">Equals</option>
                          <option value="not-equals">Not equal</option>
                          <option value="exists">Exists</option>
                          <option value="contains">Contains</option>
                          <option value="gt">Greater than</option>
                          <option value="gte">Greater than or equal</option>
                          <option value="lt">Less than</option>
                          <option value="lte">Less than or equal</option>
                        </Select>
                      </FormField>
                      {options.jsonOperator !== "exists" && (
                        <FormField
                          label="Expected JSON value"
                          error={errors.jsonValue}
                        >
                          <Input
                            placeholder={'"Healthy"'}
                            value={options.jsonValue ?? ""}
                            disabled={busy}
                            onChange={(e) =>
                              setConfiguration("jsonValue", e.target.value)
                            }
                          />
                        </FormField>
                      )}
                    </>
                  )}
                </div>
              </details>
            )}
          </>
        )}
        {provider?.fields
          .filter(
            ({ key }) =>
              !(directTargeting && key === "recordName") && ![
                "path",
                "expectedStatus",
                "httpMethod",
                "expectedBody",
                "jsonField",
                "jsonOperator",
                "jsonValue",
                "database",
                "tls",
                "tlsMode",
                "smtpTransport",
              ].includes(key),
          )
          .map((field) => (
            <FormField
              key={field.key}
              label={field.label}
              error={errors[field.key]}
            >
              {field.options ? (
                <Select
                  disabled={busy}
                  value={options[field.key] ?? field.default ?? ""}
                  onChange={(event) =>
                    setConfiguration(field.key, event.target.value)
                  }
                >
                  {field.options.map((choice) => (
                    <option key={choice} value={choice}>
                      {field.key === "tls"
                        ? choice === "true"
                          ? "Verified TLS"
                          : "Cleartext"
                        : choice}
                    </option>
                  ))}
                </Select>
              ) : (
                <Input
                  disabled={busy}
                  value={options[field.key] ?? ""}
                  placeholder={field.default}
                  onChange={(event) =>
                    setConfiguration(field.key, event.target.value)
                  }
                />
              )}
            </FormField>
          ))}
      </section>
      <section className="health-form-section" aria-label="Schedule">
        <h3>Schedule</h3>
        {(
          [
            ["intervalSeconds", "Interval (seconds)"],
            ["timeoutSeconds", "Timeout (seconds)"],
          ] as const
        ).map(([key, label]) => (
          <FormField key={key} label={label} error={errors[key]}>
            <Input
              disabled={busy}
              type="number"
              min={1}
              max={key === "timeoutSeconds" ? 300 : undefined}
              step={1}
              value={value[key]}
              onChange={(e) => change({ [key]: Number(e.target.value) })}
            />
          </FormField>
        ))}
        <FormField label="Impact" error={errors.impact}>
          <Select
            value={options.impact ?? "critical"}
            disabled={busy}
            onChange={(event) => setConfiguration("impact", event.target.value)}
          >
            <option value="critical">Critical</option>
            <option value="warning">Warning</option>
            <option value="informational">Informational</option>
          </Select>
        </FormField>
        <details className="health-form-wide">
          <summary>Advanced settings</summary>
          <div className="health-advanced-fields">
            {(
              [
                ["failuresBeforeUnhealthy", "Failure threshold"],
                ["successesBeforeHealthy", "Recovery threshold"],
              ] as const
            ).map(([key, label]) => (
              <FormField key={key} label={label} error={errors[key]}>
                <Input
                  type="number"
                  min={1}
                  value={value[key]}
                  disabled={busy}
                  onChange={(event) =>
                    change({ [key]: Number(event.target.value) })
                  }
                />
              </FormField>
            ))}
            {(
              [
                ["latencyWarningMs", "Latency warning (ms)"],
                ["jitterSeconds", "Schedule jitter (seconds)"],
              ] as const
            ).map(([key, label]) => (
              <FormField key={key} label={label} error={errors[key]}>
                <Input
                  type="number"
                  min={0}
                  value={options[key] ?? ""}
                  disabled={busy}
                  onChange={(event) =>
                    setConfiguration(key, event.target.value)
                  }
                />
              </FormField>
            ))}
            <FormField
              label="Description"
              className="health-form-wide"
              error={errors.description}
            >
              <Textarea
                disabled={busy}
                value={value.description}
                onChange={(e) => change({ description: e.target.value })}
              />
            </FormField>
          </div>
        </details>
      </section>
    </div>
  );
  const stale = !!preview && preview.key !== testKey;
  const diagnostics = (
    <TestDiagnostics
      preview={preview?.result}
      serviceName={selectedService?.displayName || selectedService?.name}
      target={effectiveTarget}
      timeout={preview?.timeout ?? value.timeoutSeconds}
      running={testing}
      runningLabel={selectedAgent ? "Pending" : undefined}
      requestedSource={selectedAgent?.name ?? (selectedAgentID ? "Agent" : "Alauda Core")}
      stale={stale}
      error={testError}
      onCancel={cancelTest}
    />
  );
  return (
    <form className="health-check-editor" onSubmit={submit} noValidate>
      {props.inDialog && (
        <DialogHeader className="entity-dialog-header">
          <div className="entity-title">
            <span className="entity-icon">
              <ShieldCheck size={22} />
            </span>
            <div>
              <DialogTitle>
                {editing ? "Edit health check" : "Create health check"}
              </DialogTitle>
              <DialogDescription>
                {selectedService?.displayName || selectedInstance?.name}{" "}
                {value.name && " / " + value.name}
              </DialogDescription>
            </div>
          </div>
          <div className="entity-status">
            <label>
              <span data-enabled={value.enabled}>
                {value.enabled ? "Enabled" : "Disabled"}
              </span>
              <Switch
                aria-label="Enabled"
                disabled={busy}
                checked={value.enabled}
                onCheckedChange={(enabled) => change({ enabled })}
              />
            </label>
          </div>
        </DialogHeader>
      )}
      {!props.inDialog && (
        <div className="entity-dialog-header">
          <h2>{editing ? "Edit health check" : "Create health check"}</h2>
          <FormField label="Enabled">
            <Switch
              checked={value.enabled}
              disabled={busy}
              onCheckedChange={(enabled) => change({ enabled })}
            />
          </FormField>
        </div>
      )}
      <ScrollArea className="health-editor-body">
        <div className="health-editor-panels">
          {configurationPanel}
          {(preview || testing || testError) && (
            <div className="health-diagnostics">{diagnostics}</div>
          )}
        </div>
      </ScrollArea>
      {credentials.error && !error && (
        <DialogFeedback
          title="Credential choices could not be loaded"
          message={credentials.error}
        />
      )}
      {!error && !testError && Object.keys(errors).length > 0 && (
        <DialogFeedback
          title="Check the highlighted health check fields"
          focusInvalid
        />
      )}
      {error ? (
        <DialogFeedback
          message={error}
          focusInvalid={Object.keys(errors).length > 0}
          title={
            saved
              ? "Health check saved"
              : "Health monitoring could not be configured."
          }
        >
          {!saved ? (
            <Button size="sm" type="submit" disabled={busy}>
              Retry
            </Button>
          ) : null}
        </DialogFeedback>
      ) : null}
      <DialogFooter className="health-editor-footer">
        <div className="health-editor-actions">{actions}</div>
      </DialogFooter>
    </form>
  );
}
