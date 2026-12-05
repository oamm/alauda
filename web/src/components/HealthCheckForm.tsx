import { notify } from "./ui/sonner";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { ShieldCheck } from "lucide-react";
import { diagnosticTarget, TestDiagnostics } from "./HealthDiagnostics";
import "./health-check-dialog.css";
import { ServiceIdentityPicker } from "./ServiceCategoryPicker";
import {
  APIError,
  createHealthCheck,
  updateHealthCheck,
  listHealthProviders,
  testHealthCheck,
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
  healthCheckSchema,
  healthCheckEditSchema,
  type HealthCheckValue,
} from "../lib/health-check-form";
import {
  Dialog,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  ScrollArea,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  useDialogFormState,
  Alert,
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
  const instance = props.instances.find(
    (item) =>
      item.id ===
      (props.check?.instanceId || props.instanceId || props.initialInstanceId),
  );
  const deployment = props.deployments?.find(
    (item) => item.id === instance?.deploymentId,
  );
  const service = props.services?.find(
    (item) => item.id === (deployment?.serviceId || props.serviceId),
  );
  const context = [
    service?.displayName || service?.name || instance?.name,
    props.check?.name,
  ]
    .filter(Boolean)
    .join(" / ");
  return (
    <Dialog open onOpenChange={(open) => !open && props.onCancel()}>
      <DialogContent size="lg" className="health-check-dialog">
        <DialogHeader>
          <DialogTitle>
            {props.check ? "Edit health check" : "Create health check"}
          </DialogTitle>
          <DialogDescription title={context}>
            {context || "Define how Alauda monitors this service."}
          </DialogDescription>
        </DialogHeader>
        <HealthCheckForm {...props} inDialog />
      </DialogContent>
    </Dialog>
  );
}

const compactQuery = "(width < 900px)";
function subscribeCompact(change: () => void) {
  const query = window.matchMedia?.(compactQuery);
  query?.addEventListener("change", change);
  return () => query?.removeEventListener("change", change);
}
const compactSnapshot = () =>
  window.matchMedia?.(compactQuery)?.matches ?? false;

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
  const [preview, setPreview] = useState<{
    result: HealthPreview;
    key: string;
    timeout: number;
  }>();
  const [testError, setTestError] = useState("");
  const testRequest = useRef<AbortController>();
  const savePending = useRef(false);
  const [activeTab, setActiveTab] = useState("configuration");
  const compact = useSyncExternalStore(subscribeCompact, compactSnapshot);
  const [providers, setProviders] = useState<HealthProvider[]>([]);
  const [providerError, setProviderError] = useState(false);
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
  useDialogFormState({
    dirty: !saved && currentForm !== initialForm.current,
    saving,
  });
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
      .then(({ providers }) => {
        if (!controller.signal.aborted && Array.isArray(providers))
          setProviders(providers);
      })
      .catch(() => {
        if (!controller.signal.aborted) setProviderError(true);
      });
    return () => controller.abort();
  }, []);
  const busy = saving || testing;
  const provider = providers.find((item) => item.type === value.type);
  const usesHttp = value.type.startsWith("HEALTH_CHECK_TYPE_HTTP");
  const editing = !!props.check;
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
  const testInput = {
    instanceId: value.instanceId,
    endpointId: value.endpointId,
    type: value.type,
    timeoutSeconds: value.timeoutSeconds,
    intervalSeconds: value.intervalSeconds,
    metadata: configuration(),
  };
  const testKey = JSON.stringify([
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
    setOptions((current) => ({ ...current, [key]: val }));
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
    ]) {
      const fieldValue =
        key === "path"
          ? value.path
          : key === "expectedStatus"
            ? value.expectedStatus
            : options[key];
      if (fieldValue) data[key] = fieldValue;
    }
    if (provider || changedOptions) data.policyVersion = "1";
    if (usesHttp && options.scheme) data.scheme = options.scheme;
    return data;
  }
  async function test() {
    if (testRequest.current || savePending.current || !value.instanceId) return;
    const invalid = executionErrors();
    if (Object.keys(invalid).length) {
      setErrors(invalid);
      setActiveTab("configuration");
      return;
    }
    const controller = new AbortController();
    testRequest.current = controller;
    setTesting(true);
    setTestError("");
    setPreview(undefined);
    try {
      const result = await testHealthCheck(testInput, controller.signal);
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
    if (savePending.current || testRequest.current || saved) return;
    const validation = (
      editing ? healthCheckEditSchema : healthCheckSchema
    ).safeParse(value);
    const next = executionErrors();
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
      setActiveTab("configuration");
      return;
    }
    savePending.current = true;
    setSaving(true);
    setError("");
    try {
      const check = editing
        ? await updateHealthCheck({
            id: props.check!.id,
            enabled: value.enabled,
            intervalSeconds: value.intervalSeconds,
            timeoutSeconds: value.timeoutSeconds,
            failuresBeforeUnhealthy: value.failuresBeforeUnhealthy,
            successesBeforeHealthy: value.successesBeforeHealthy,
            description: value.description,
            ...(changedOptions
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
      setActiveTab("configuration");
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
        disabled={busy || !value.instanceId}
        loading={testing}
        onClick={() => void test()}
      >
        {testing ? "Testing…" : "Test check"}
      </Button>
      <Button
        type="submit"
        variant="primary"
        disabled={busy || saved}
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
      {error ? (
        <Alert
          tone="danger"
          title={
            saved
              ? "Health check saved"
              : "Health monitoring could not be configured."
          }
        >
          {error}
          {!saved ? (
            <Button size="sm" type="submit" disabled={busy}>
              Retry
            </Button>
          ) : null}
        </Alert>
      ) : null}
      <section
        className="health-form-section"
        aria-label="General configuration"
      >
        <h3>General configuration</h3>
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
              setOptions(defaults);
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
        {provider && (
          <p className="health-form-description">{provider.description}</p>
        )}
      </section>
      <section className="health-form-section" aria-label="Target">
        <h3>Target</h3>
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
          <Input value="Alauda Core" readOnly />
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
      </section>
      <section className="health-form-section" aria-label="Execution settings">
        <h3>Execution settings</h3>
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
        {usesHttp && (
          <>
            <FormField label="Path" error={errors.path}>
              <Input
                disabled={busy}
                value={value.path}
                onChange={(e) => {
                  setChangedOptions(true);
                  change({ path: e.target.value });
                }}
              />
            </FormField>
            <FormField label="Expected status" error={errors.expectedStatus}>
              <Input
                disabled={busy}
                value={value.expectedStatus}
                onChange={(e) => {
                  setChangedOptions(true);
                  change({ expectedStatus: e.target.value });
                }}
              />
            </FormField>
          </>
        )}
        {provider?.fields
          .filter(({ key }) => key !== "path" && key !== "expectedStatus")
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
        <FormField label="Enabled">
          <Switch
            disabled={busy}
            checked={value.enabled}
            onCheckedChange={(enabled) => change({ enabled })}
          />
        </FormField>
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
      target={effectiveTarget}
      timeout={preview?.timeout ?? value.timeoutSeconds}
      running={testing}
      stale={stale}
      error={testError}
      onCancel={cancelTest}
    />
  );
  return (
    <form className="health-check-editor" onSubmit={submit} noValidate>
      {props.inDialog && compact ? (
        <Tabs
          className="health-editor-tabs"
          value={activeTab}
          onValueChange={setActiveTab}
        >
          <TabsList aria-label="Health check editor">
            <TabsTrigger value="configuration">Configuration</TabsTrigger>
            <TabsTrigger value="diagnostics">
              Test diagnostics
              {testing
                ? " · Running"
                : stale
                  ? " · Stale"
                  : testError
                    ? " · Error"
                    : preview
                      ? ` · ${preview.result.diagnostics?.executionStatus ?? preview.result.status}`
                      : ""}
            </TabsTrigger>
          </TabsList>
          <TabsContent value="configuration">
            <ScrollArea className="health-form-scroll">
              {configurationPanel}
            </ScrollArea>
          </TabsContent>
          <TabsContent value="diagnostics">
            <ScrollArea className="health-diagnostic-scroll">
              {diagnostics}
            </ScrollArea>
          </TabsContent>
        </Tabs>
      ) : (
        <div className="health-editor-panels">
          <ScrollArea className="health-form-scroll">
            {configurationPanel}
          </ScrollArea>
          <ScrollArea className="health-diagnostic-scroll">
            {diagnostics}
          </ScrollArea>
        </div>
      )}
      <DialogFooter className="health-editor-footer">
        <span className="health-editor-security">
          <ShieldCheck size={16} aria-hidden="true" />
          Security enforced
        </span>
        <div className="health-editor-actions">{actions}</div>
      </DialogFooter>
    </form>
  );
}
