import { notify } from "./ui/sonner";
import { useEffect, useState } from "react";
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
  DialogForm,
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
  const [errors, setErrors] = useState<
    Partial<Record<keyof HealthCheckValue, string>>
  >({});
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [testing, setTesting] = useState(false);
  const [preview, setPreview] = useState<HealthPreview>();
  const [providers, setProviders] = useState<HealthProvider[]>([]);
  const [providerError, setProviderError] = useState(false);
  const [options, setOptions] = useState<Record<string, string>>(
    props.check?.metadata ?? {},
  );
  const [changedOptions, setChangedOptions] = useState(false);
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
  function change(patch: Partial<HealthCheckValue>) {
    setValue((current) => ({ ...current, ...patch }));
    setErrors({});
    setError("");
    setPreview(undefined);
  }
  function setConfiguration(key: string, val: string) {
    setOptions((current) => ({ ...current, [key]: val }));
    setChangedOptions(true);
    setPreview(undefined);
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
    if (busy || !value.instanceId) return;
    setTesting(true);
    setError("");
    setPreview(undefined);
    try {
      setPreview(
        await testHealthCheck({
          instanceId: value.instanceId,
          endpointId: value.endpointId,
          type: value.type,
          timeoutSeconds: value.timeoutSeconds,
          metadata: configuration(),
        }),
      );
    } catch (failure) {
      setError(
        failure instanceof Error
          ? failure.message
          : "Unable to test this check.",
      );
    } finally {
      setTesting(false);
    }
  }
  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy || saved) return;
    const validation = (
      editing ? healthCheckEditSchema : healthCheckSchema
    ).safeParse(value);
    const next: typeof errors = {};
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
      let message =
        e instanceof Error ? e.message : "Could not save health monitoring.";
      if (e instanceof APIError && e.code === "already_exists") {
        message = "A check with this name already exists on this instance.";
      }
      setError(message);
    } finally {
      setSaving(false);
    }
  }
  return (
    <DialogForm
      inDialog={props.inDialog}
      onSubmit={submit}
      actions={
        <>
          <Button variant="ghost" disabled={busy} onClick={props.onCancel}>
            Cancel
          </Button>
          <Button
            disabled={busy || !value.instanceId}
            loading={testing}
            onClick={() => void test()}
          >
            Test check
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
      }
    >
      {preview && (
        <Alert
          tone={
            preview.status === "Healthy"
              ? "success"
              : preview.status === "Unhealthy"
                ? "danger"
                : "warning"
          }
          title={`${preview.status} · ${preview.reasonCode}`}
        >
          <p>
            {preview.executionSource} · {preview.verificationLevel} ·{" "}
            {preview.durationMs} ms
          </p>
          {preview.message && <p>{preview.message}</p>}
        </Alert>
      )}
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
          <p>The instance and its endpoints already exist.</p>
          {!saved ? (
            <Button size="sm" type="submit" disabled={busy}>
              Retry
            </Button>
          ) : null}
        </Alert>
      ) : null}
      <div className="grid min-w-0 gap-4 sm:grid-cols-2">
        <h3 className="text-sm font-semibold sm:col-span-2">General</h3>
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
          <p className="sm:col-span-2 text-xs text-[var(--text-muted)]">
            {provider.verificationLevel} · {provider.description}
          </p>
        )}
        <h3 className="text-sm font-semibold sm:col-span-2">Target</h3>
        {!editing && props.services && !props.serviceId ? (
          <FormField label="Service">
            <ServiceIdentityPicker services={props.services}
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
        ) : (
          <p className="text-xs text-[var(--text-muted)] sm:col-span-2">
            {props.instances.find((i) => i.id === value.instanceId)?.name ||
              "Instance"}
          </p>
        )}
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
        <FormField label="Endpoint" error={errors.endpointId}>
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
          <FormField label="Port override">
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
        {selectedInstance && (
          <p className="sm:col-span-2 text-xs text-[var(--text-muted)]">
            Test target{" "}
            <span className="font-mono break-all">
              {selectedEndpoint?.address || selectedInstance.address}
              {supportsPort && effectivePort ? `:${effectivePort}` : ""}
            </span>
          </p>
        )}
        {(usesHttp || Boolean(provider?.fields.length)) && (
          <h3 className="text-sm font-semibold sm:col-span-2">
            Check configuration
          </h3>
        )}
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
            <FormField key={field.key} label={field.label}>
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
        <div className="sm:col-span-2">
          <h3 className="text-sm font-semibold">Execution policy</h3>
          <p className="text-xs text-[var(--text-muted)]">
            Execution source: Core
          </p>
        </div>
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
              step={1}
              value={value[key]}
              onChange={(e) => change({ [key]: Number(e.target.value) })}
            />
          </FormField>
        ))}
        <FormField label="Enabled">
          <Switch
            disabled={busy}
            checked={value.enabled}
            onCheckedChange={(enabled) => change({ enabled })}
          />
        </FormField>
        <FormField label="Impact">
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
        <details className="sm:col-span-2">
          <summary>Advanced settings</summary>
          <div className="mt-2 grid gap-4 sm:grid-cols-2">
            {(
              [
                ["failuresBeforeUnhealthy", "Failure threshold"],
                ["successesBeforeHealthy", "Recovery threshold"],
              ] as const
            ).map(([key, label]) => (
              <FormField key={key} label={label}>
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
              <FormField key={key} label={label}>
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
            <FormField label="Description" className="sm:col-span-2">
              <Textarea
                disabled={busy}
                value={value.description}
                onChange={(e) => change({ description: e.target.value })}
              />
            </FormField>
          </div>
        </details>
      </div>
    </DialogForm>
  );
}
