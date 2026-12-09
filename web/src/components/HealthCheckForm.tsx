import { HealthStatusVisibility } from "./StatusPublication";
import { agentsURL, testAgent, type Agent } from "./Agents";
import { useAdminData, send } from "./AdministrationUI";
import { notify } from "./ui/sonner";
import { useCheckCredentials, CredentialFields } from "./HealthCredentials";
import { useEffect, useRef, useState } from "react";
import { ShieldCheck, TriangleAlert } from "lucide-react";
import { tlsLabels, tlsDescriptions, tlsModes } from "./health-transport";
import { diagnosticTarget, TestDiagnostics } from "./HealthDiagnostics";
import "./health-check-dialog.css";
import "./secret-groups.css";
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
  const [value, setValue] = useState(() =>
    healthCheckDefaults(
      props.check
        ? {
            ...props.check,
            path: props.check.metadata?.path || "",
            expectedStatus: props.check.metadata?.expectedStatus || "",
          }
        : {
            instanceId: props.instanceId || props.initialInstanceId || "",
            endpointId: props.endpointId || "",
          },
    ),
  );
  const [service, setService] = useState(props.serviceId || "");
  const [environment, setEnvironment] = useState(props.environmentId || "");
  const [scope, setScope] = useState("Instance");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [testing, setTesting] = useState(false);
  const [agentTestState, setAgentTestState] = useState<"Pending" | "Running">();
  const [preview, setPreview] = useState<{
    result: HealthPreview;
    key: string;
    timeout: number;
  }>();
  const [testError, setTestError] = useState("");
  const testRequest = useRef<AbortController>();
  const savePending = useRef(false);
  const [providers, setProviders] = useState<HealthProvider[]>([]);
  const [providerError, setProviderError] = useState(false);
  const [agentAdministration, setAgentAdministration] = useState(false);
  const [canAuthenticate, setCanAuthenticate] = useState(false);
  const [canConfigureDirect, setCanConfigureDirect] = useState(false);
  const [directUser, setDirectUser] = useState("");
  const [directSecret, setDirectSecret] = useState("");
  const [removeDirect, setRemoveDirect] = useState(false);
  const [credentialEdit, setCredentialEdit] = useState(0);
  const [minimumTLSMode, setMinimumTLSMode] = useState("disable");
  const [cleartextProtocols, setCleartextProtocols] = useState<string[]>([]);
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
          agentAdministration,
          minimumTLSMode,
          cleartextAuthenticationProtocols,
        }) => {
          if (!controller.signal.aborted) {
            setMinimumTLSMode(minimumTLSMode ?? "disable");
            setCleartextProtocols(cleartextAuthenticationProtocols ?? []);
          }
          if (!controller.signal.aborted)
            setAgentAdministration(Boolean(agentAdministration));
          if (!controller.signal.aborted)
            setCanAuthenticate(Boolean(externalAuthenticationAvailable));
          if (!controller.signal.aborted)
            setCanConfigureDirect(Boolean(directAuthenticationAvailable));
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
  const [agentRevision, refreshAgents] = useState(0);
  const sources = useAdminData<{
    agents: Agent[];
    canAssign: boolean;
    requiresReassignment?: boolean;
  }>(
    props.check && agentAdministration
      ? agentsURL + "/options/checks/" + props.check.id
      : "",
    agentRevision,
  );
  const assignedAgent = sources.data?.agents?.find(
    (a) => a.assignedCheck === props.check?.id,
  );
  const needsReplacement = Boolean(sources.data?.requiresReassignment);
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
  const httpOperation =
    usesHttp && (!operation || operation === "http-request");
  const operationOverride =
    !authenticated &&
    provider?.operations &&
    props.check?.metadata?.operation &&
    props.check.metadata.operation !== provider.defaultOperation;
  const immutable = editing;
  const targets = props.instances.filter((instance) => {
    const d = props.deployments?.find((d) => d.id === instance.deploymentId);
    return (
      (!service || !props.deployments || d?.serviceId === service) &&
      (!environment || !props.deployments || d?.environmentId === environment)
    );
  });
  const endpoints = props.endpoints.filter(
    (endpoint) => endpoint.instanceId === value.instanceId,
  );
  const selectedInstance = targets.find(
    (instance) => instance.id === value.instanceId,
  );
  const deployment = props.deployments?.find(
    (item) => item.id === selectedInstance?.deploymentId,
  );
  const selectedService = props.services?.find(
    (item) => item.id === (deployment?.serviceId || service),
  );
  const selectedEndpoint = endpoints.find(
    (endpoint) => endpoint.id === value.endpointId,
  );
  const supportsPort = value.type !== "HEALTH_CHECK_TYPE_DNS";
  const effectivePort =
    options.portOverride || selectedEndpoint?.port || selectedInstance?.port;
  const effectiveHost = supportsPort
    ? selectedInstance?.address
    : options.recordName || selectedInstance?.address;
  const effectiveTarget = diagnosticTarget(
    effectiveHost,
    supportsPort ? effectivePort : undefined,
  );
  // configuration() reads this while testInput is initialized below.
  const authSupported =
    ["https", "postgres", "redis"].includes(provider?.id ?? "") ||
    (provider?.id === "http" &&
      (actualMode === "verify-full" || authenticated));
  const testInput = {
    instanceId: value.instanceId,
    endpointId: value.endpointId,
    type: value.type,
    timeoutSeconds: value.timeoutSeconds,
    intervalSeconds: value.intervalSeconds,
    metadata: configuration(),
  };
  const modePermitted = (mode: string) =>
    tlsModes.indexOf(mode) >= tlsModes.indexOf(minimumTLSMode) &&
    (!authenticated ||
      mode === "verify-full" ||
      (!direct &&
        mode === "disable" &&
        cleartextProtocols.includes(provider?.id ?? "")));
  const transportApplies =
    !!provider &&
    provider.id !== "dns" &&
    provider.verificationLevel !== "Network" &&
    operation !== "connect";
  const transportDenied = transportApplies && !modePermitted(actualMode);
  const transportError = transportDenied
    ? tlsModes.indexOf(actualMode) < tlsModes.indexOf(minimumTLSMode)
      ? "The deployment minimum prohibits this transport mode."
      : direct
        ? "Direct credentials require full server identity verification."
        : "Secret Provider credentials require full verification or an exact deployment cleartext authorization."
    : errors.tlsMode;
  const external = authenticationMode === "ExternalSecretProvider";
  const directPath = "/api/v1/security/health-credentials/";
  const directSaved = useAdminData<{ configured: boolean }>(
    direct && canConfigureDirect && props.check
      ? directPath + encodeURIComponent(props.check.id)
      : "",
  );
  const directInput =
    direct && directSecret && !removeDirect
      ? { username: directUser || undefined, secret: directSecret }
      : undefined;
  const credentials = useCheckCredentials(
    props.check?.id ?? "",
    testInput,
    external && !!value.instanceId,
    props.check?.metadata?.authenticationMode === "ExternalSecretProvider",
  );
  useDialogFormState({
    dirty:
      !saved &&
      (currentForm !== initialForm.current ||
        credentials.dirty ||
        credentialEdit > 0 ||
        sourceChoice !== undefined),
    saving,
  });
  const pendingCheck = useRef<HealthCheck>();
  const testKey = JSON.stringify([
    assignedAgent?.id,
    credentialEdit,
    external ? credentials.selection : null,
    testInput,
    effectiveTarget,
    selectedEndpoint?.path,
  ]);
  function change(patch: Partial<HealthCheckValue>) {
    setValue((current) => ({ ...current, ...patch }));
    setErrors({});
    setError("");
    setTestError("");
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
      const fieldValue =
        key === "path"
          ? value.path
          : key === "expectedStatus"
            ? value.expectedStatus
            : options[key];
      if (fieldValue) data[key] = fieldValue;
    }
    if (tlsChoices) data.tlsMode = selectedMode;
    if (
      options.authenticationMode &&
      ["http", "https", "postgres", "redis"].includes(provider?.id ?? "")
    )
      data.authenticationMode = options.authenticationMode;
    if (operation) data.operation = operation;
    if (usesHttp && options.scheme) data.scheme = options.scheme;
    return data;
  }
  async function applyExecutionSource() {
    const check = props.check;
    const agentID = sourceChoice || assignedAgent?.id;
    if (!check || !agentID || sourceChoice === undefined || busy) return;
    setSaving(true);
    setError("");
    try {
      await send(agentsURL + "/" + agentID + "/assignment", "PUT", {
        checkId: sourceChoice ? check.id : "",
        expectedCheck: assignedAgent?.assignedCheck ?? "",
      });
      setSourceChoice(undefined);
      refreshAgents((r) => r + 1);
    } catch (failure) {
      setError(
        failure instanceof Error ? failure.message : "Assignment failed.",
      );
    } finally {
      setSaving(false);
    }
  }
  async function test() {
    if (testRequest.current || savePending.current || !value.instanceId) return;
    const invalid = executionErrors();
    if (Object.keys(invalid).length) {
      setErrors(invalid);

      return;
    }
    const controller = new AbortController();
    testRequest.current = controller;
    setAgentTestState(assignedAgent ? "Pending" : undefined);
    setTesting(true);

    setTestError("");
    setPreview(undefined);
    try {
      if (
        sourceChoice !== undefined ||
        (assignedAgent && currentForm !== initialForm.current)
      ) {
        throw Error(
          "Save the check and apply its execution source before testing.",
        );
      }
      const result = assignedAgent
        ? await testAgent(
            assignedAgent,
            {
              host: effectiveHost ?? "",
              port: Number(effectivePort),
              protocol: provider?.id ?? "",
            },
            controller.signal,
            setAgentTestState,
          )
        : await testHealthCheck(
            {
              ...testInput,
              ...(props.check ? { checkId: props.check.id } : {}),
              ...(external ? { credentialMapping: credentials.selection } : {}),
              ...(directInput ? { directCredentials: directInput } : {}),
            },
            controller.signal,
          );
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
  function cancelTest() {
    testRequest.current?.abort();
    testRequest.current = undefined;
    setTesting(false);
  }
  function executionErrors() {
    const next: Record<string, string> = {};
    if (direct && (scope !== "Instance" || (!editing && !directInput)))
      next.authenticationMode = "Enter credentials for an instance check.";
    if (external && (!credentials.valid || scope !== "Instance"))
      next.authenticationMode =
        "Select compatible approved references for an instance check.";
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
      supportsPort &&
      override &&
      (!/^[0-9]+$/.test(override) ||
        Number(override) < 1 ||
        Number(override) > 65535)
    )
      next.portOverride = "Use a port from 1 to 65535.";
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
    if (sourceChoice !== undefined)
      next.executionSource =
        "Apply or cancel the execution source change before saving.";
    if (!validation.success)
      for (const issue of validation.error.issues)
        next[issue.path[0] as keyof HealthCheckValue] = issue.message;
    if (
      !editing &&
      !targets.some((instance) => instance.id === value.instanceId)
    )
      next.instanceId = "Select an instance in this scope.";
    if (
      !editing &&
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
              enabled: value.enabled,
              intervalSeconds: value.intervalSeconds,
              timeoutSeconds: value.timeoutSeconds,
              failuresBeforeUnhealthy: value.failuresBeforeUnhealthy,
              successesBeforeHealthy: value.successesBeforeHealthy,
              description: value.description,
              ...(changedOptions ||
              props.check?.metadata?.reconfigurationRequired
                ? { metadata: configuration(), replaceConfiguration: true }
                : {}),
            })
          : scope !== "Instance" && selectedService
            ? await saveHealthPolicy(selectedService.name, {
                instanceId: value.instanceId,
                environmentId:
                  scope === "Environment"
                    ? (deployment?.environmentId ?? "")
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
        setRemoveDirect(false);
      }
      if (external) {
        try {
          await credentials.persist(
            check.id,
            authenticationMode,
            props.check?.metadata?.authenticationMode ===
              "ExternalSecretProvider",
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
        message = "A check with this name already exists on this instance.";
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
      <Button
        disabled={
          busy ||
          !value.instanceId ||
          transportDenied ||
          needsReplacement ||
          removeDirect
        }
        loading={testing}
        onClick={() => void test()}
      >
        {testing ? "Testing…" : "Test check"}
      </Button>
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
          <Select
            disabled={immutable || busy}
            value={value.type}
            onChange={(e) => {
              const type = e.target.value;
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
          >
            {providers.length
              ? [...new Set(providers.map(({ category }) => category))].map(
                  (category) => (
                    <optgroup key={category} label={category}>
                      {providers
                        .filter((item) => item.category === category)
                        .map((item) => (
                          <option key={item.id} value={item.type}>
                            {item.name}
                          </option>
                        ))}
                    </optgroup>
                  ),
                )
              : ["HTTP", "HTTPS", "TCP", "GRPC"].map((t) => (
                  <option key={t} value={`HEALTH_CHECK_TYPE_${t}`}>
                    {t === "GRPC" ? "gRPC" : t}
                  </option>
                ))}
            {editing &&
            !provider &&
            !["HTTP", "HTTPS", "TCP", "GRPC"].some(
              (type) => `HEALTH_CHECK_TYPE_${type}` === value.type,
            ) ? (
              <option value={value.type}>
                {value.type.replace("HEALTH_CHECK_TYPE_", "")}
              </option>
            ) : null}
          </Select>
        </FormField>

        <FormField label="Check name" error={errors.name}>
          <Input
            readOnly={immutable}
            value={value.name}
            disabled={busy}
            onChange={(e) => change({ name: e.target.value })}
          />
        </FormField>
      </section>
      <section className="health-form-section" aria-label="Connection">
        <h3>Connection</h3>
        <FormField
          label="Endpoint"
          error={errors.endpointId}
          className="health-form-wide"
        >
          <Select
            disabled={immutable || busy}
            value={value.endpointId}
            onChange={(e) => change({ endpointId: e.target.value })}
          >
            <option value="">Instance address</option>
            {endpoints.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name} · :{e.port}
              </option>
            ))}
          </Select>
        </FormField>
        {supportsPort && (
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
          {editing &&
          sources.data &&
          (sources.data.agents.length > 0 || needsReplacement) ? (
            <>
              <Select
                value={sourceChoice ?? assignedAgent?.id ?? ""}
                disabled={busy || !sources.data.canAssign}
                onChange={(event) => {
                  const selected = event.target.value;
                  setSourceChoice(
                    selected === (assignedAgent?.id ?? "")
                      ? undefined
                      : selected,
                  );
                }}
              >
                <option value="" disabled={needsReplacement}>
                  {needsReplacement
                    ? "Assign a replacement agent"
                    : "Alauda Core"}
                </option>
                {sources.data.agents
                  .filter((a) => !assignedAgent || a.id === assignedAgent.id)
                  .map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} / {a.readiness}
                    </option>
                  ))}
              </Select>
              {needsReplacement && (
                <small role="status">
                  The assigned agent was deleted. Execution stays unavailable
                  until a replacement agent is assigned.
                </small>
              )}
              {sourceChoice !== undefined && (
                <Button
                  type="button"
                  disabled={busy || currentForm !== initialForm.current}
                  onClick={applyExecutionSource}
                >
                  Apply execution source
                </Button>
              )}
            </>
          ) : (
            <Input
              value={
                sources.loading
                  ? "Loading execution source"
                  : sources.error
                    ? "See saved assignment in Agents"
                    : "Alauda Core"
              }
              readOnly
            />
          )}
        </FormField>
        {effectiveTarget && (
          <p className="health-form-description">
            Target:{" "}
            <span className="font-mono break-all">{effectiveTarget}</span>
          </p>
        )}
        {!editing && props.services && !props.serviceId ? (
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
        ) : null}
        {!editing && props.environments && !props.environmentId ? (
          <FormField label="Environment">
            <Select
              value={environment}
              disabled={busy || saved}
              onChange={(e) => {
                setScope("Instance");
                setEnvironment(e.target.value);
                change({ instanceId: "", endpointId: "" });
              }}
            >
              <option value="">All environments</option>
              {props.environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
          </FormField>
        ) : null}
        {!props.instanceId && !editing ? (
          <FormField label="Instance" error={errors.instanceId}>
            <Select
              value={value.instanceId}
              disabled={busy || saved}
              onChange={(e) =>
                change({ instanceId: e.target.value, endpointId: "" })
              }
            >
              <option value="">Select instance</option>
              {targets.map((i) => (
                <option key={i.id} value={i.id}>
                  {i.name} · {i.address}
                </option>
              ))}
            </Select>
          </FormField>
        ) : null}
        {!editing && !props.instanceId && selectedService && deployment && (
          <FormField label="Apply to">
            <Select
              value={scope}
              disabled={busy}
              onChange={(event) => setScope(event.target.value)}
            >
              <option>Instance</option>
              <option>Environment</option>
              <option>Service</option>
            </Select>
          </FormField>
        )}
        {usesHttp && (
          <FormField label="HTTP path" error={errors.path}>
            <Input
              disabled={busy}
              placeholder={selectedEndpoint?.path || "/"}
              value={value.path}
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
                  onChange={(event) =>
                    setConfiguration("tlsMode", event.target.value)
                  }
                >
                  {tlsChoices.map((mode) => (
                    <option
                      key={mode}
                      value={mode}
                      disabled={!modePermitted(mode)}
                    >
                      {tlsLabels[mode]}
                      {tlsModes.indexOf(mode) < tlsModes.indexOf(minimumTLSMode)
                        ? " (deployment minimum)"
                        : !modePermitted(mode)
                          ? " (credential restriction)"
                          : ""}
                    </option>
                  ))}
                </Select>
              </FormField>
            ) : (
              <p>{tlsLabels[actualMode]}</p>
            )}
            {actualMode !== "verify-full" && (
              <p className="health-form-description health-transport-warning">
                <TriangleAlert size={14} aria-hidden="true" />{" "}
                {tlsDescriptions[actualMode]}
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
                delete next.operation;
                if (source === "None") delete next.credentialOperation;
                return next;
              });
              setChangedOptions(true);
              setDirectUser("");
              setDirectSecret("");
              setRemoveDirect(false);
              setCredentialEdit((n) => n + 1);
              setErrors({});
            }}
            binding={credentials}
            disabled={busy}
            directAvailable={canConfigureDirect}
            externalAvailable={canAuthenticate}
          />
          {authenticated && usesHttp && (
            <FormField label="HTTP authentication">
              <Select
                value={options.credentialOperation || "HttpsBearer"}
                disabled={busy}
                onChange={(e) =>
                  setConfiguration("credentialOperation", e.target.value)
                }
              >
                <option value="HttpsBearer">Bearer token</option>
                <option value="HttpsBasic">Basic authentication</option>
                <option value="HttpsApiKey">X-API-Key</option>
              </Select>
            </FormField>
          )}
          {direct && canConfigureDirect && (
            <div className="health-advanced-fields">
              {(!usesHttp || options.credentialOperation === "HttpsBasic") && (
                <FormField
                  label={
                    provider?.id === "redis"
                      ? "Username (optional)"
                      : "Username"
                  }
                >
                  <Input
                    autoComplete="off"
                    disabled={busy || removeDirect}
                    value={directUser}
                    onChange={(e) => {
                      setDirectUser(e.target.value);
                      setCredentialEdit((n) => n + 1);
                    }}
                  />
                </FormField>
              )}
              <FormField
                label={
                  usesHttp && options.credentialOperation !== "HttpsBasic"
                    ? "Token or API key"
                    : "Password"
                }
              >
                <Input
                  type="password"
                  autoComplete="new-password"
                  disabled={busy || removeDirect}
                  placeholder={directSaved.data?.configured ? "????????" : ""}
                  value={directSecret}
                  onChange={(e) => {
                    setDirectSecret(e.target.value);
                    setCredentialEdit((n) => n + 1);
                  }}
                />
              </FormField>
              {directSaved.data?.configured && (
                <label>
                  <input
                    type="checkbox"
                    checked={removeDirect}
                    disabled={busy}
                    onChange={(e) => {
                      setRemoveDirect(e.target.checked);
                      setCredentialEdit((n) => n + 1);
                    }}
                  />
                  Remove stored credentials
                </label>
              )}
            </div>
          )}
          {errors.authenticationMode && (
            <p role="alert">{errors.authenticationMode}</p>
          )}
        </>
      )}
      <section className="health-form-section" aria-label="Verification">
        <h3>Verification</h3>
        {operationOverride ? (
          <FormField label="Operation" error={errors.operation}>
            <Select
              value={operation}
              disabled={busy}
              onChange={(e) => setConfiguration("operation", e.target.value)}
            >
              {provider.operations
                ?.filter(
                  (id) =>
                    id !== "postgres-readiness" &&
                    (id !== "tls-handshake" ||
                      actualMode !== "disable" ||
                      id === operation),
                )
                .map((id) => (
                  <option key={id} value={id}>
                    {healthOperationLabels[id]}
                  </option>
                ))}
            </Select>
          </FormField>
        ) : (
          <p className="health-form-description">
            {healthOperationLabels[operation] ?? "Successful connection"}
          </p>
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
              ![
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
        <HealthStatusVisibility
          checkId={props.check?.id}
          name={value.name}
          locked={
            busy || currentForm !== initialForm.current || credentials.dirty
          }
        />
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
      runningLabel={agentTestState}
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
          title="Secret groups could not be loaded"
          message={credentials.error}
        />
      )}
      {!error && !testError && Object.keys(errors).length > 0 && (
        <DialogFeedback
          title="Check the highlighted health check fields"
          focusInvalid
        />
      )}
      {!error && testError && (
        <DialogFeedback title="Health check test failed" message={testError} />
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
