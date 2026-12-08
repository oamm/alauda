import { AdministrationLayout, administrationRoute, navigateAdministration, replaceAdministrationSearch, useAdministrationLocation } from "./AdministrationLayout";
import { createContext, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import {
  ArrowRight,
  Check,
  Ban,
  Globe,
  LockKeyhole,
  Info,
  Server,
  Settings2,
  Activity,
  Plus,
  Shield,
  ShieldAlert,
  ShieldCheck,
  ShieldX,
  SlidersHorizontal,
  ArrowUpRight,
} from "lucide-react";
import * as Popover from "@radix-ui/react-popover";
import { restRequest, type Environment, type Service } from "../api";
import { SecurityWorkspace } from "./SecurityWorkspace";
import { CredentialManagement } from "./CredentialManagement";
import { ManagedNetworksDialog } from "./ManagedNetworksDialog";
import { defaultPolicyLabel, DefaultNetworkPolicyDialog, DeploymentNetworkDialog, EffectiveNetworkConfiguration, type NetworkConfiguration } from "./NetworkPolicyConfiguration";
import "./network-security.css";
import {
  DialogFeedback,
  ActionMenu,
  Alert,
  Button,
  ContextualAction,
  Dialog,
  DialogBody,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Drawer,
  DrawerContent,
  FilterChip,
  FormField,
  Input,
  StatusIndicator,
  Switch,
  Textarea,
} from "./ui";
import {
  AdminTable,
  Choice,
  date,
  DetailsList,
  errorText,
  Field,
  Metrics,
  networkURL,
  options,
  send,
  State,
  useAdminData,
  useAdminPage,
  type Page,
} from "./AdministrationUI";

export type PolicyContext = {
  environments: Environment[];
  services: Service[];
};
export const PolicyAccess = createContext<PolicyContext | null>(null);
export type Connection = {
  host: string;
  port: number;
  protocol: string;
  environmentId: string;
  serviceId: string;
  executionSource: string;
};
type Rule = {
  id?: string;
  name: string;
  action: string;
  destinationType: string;
  destination: string;
  ports: string;
  protocol: string;
  environmentId: string;
  serviceId: string;
  executionSource: string;
  justification: string;
  enabled: boolean;
  description?: string;
  origin?: string;
  isSystemManaged?: boolean;
  version?: number;
  expiresAtUtc?: string;
  updatedBy?: string;
  updatedAtUtc?: string;
};
export type Decision = {
  destination: Connection;
  decision: string;
  reasonCode: string;
  message: string;
  policyOrigin?: string;
  policyVersion?: string;
  matchedRuleId?: string;
  matchedRuleName?: string;
  candidateRuleId?: string;
  candidateRuleName?: string;
  executionSource: string;
  networkConnectivity: string;
  setting?: string;
  trace?: {
    layer: string;
    status: string;
    message: string;
    origin: string;
    matchingRule?: string;
  }[];
};
type Blocked = Connection & {
  service: string;
  environment: string;
  reason: string;
  attempts: number;
  lastSeenUtc: string;
  firstSeenUtc: string;
  policyVersion: string;
  matchedRuleId?: string;
  policyOrigin: string;
  healthCheckId: string;
  instanceId: string;
};
type Audit = {
  id: string;
  timestamp: string;
  actor: string;
  action: string;
  resourceType: string;
  resourceId: string;
  status: string;
  changes?: string;
  changeDescription?: string;
  metadata?: Record<string, string>;
};
type NetworkPage = Page<Rule> & {
  allowRules: number;
  denyRules: number;
  blockedAttempts?: number;
  defaultAction?: NetworkConfiguration["defaultAction"];
};

const scopes = {
  environments: (items: Environment[]) =>
    items.map((item) => ({ value: item.id, label: item.name })),
  services: (items: Service[]) =>
    items.map((item) => ({
      value: item.id,
      label: item.displayName || item.name,
    })),
};
const core = options("Core");
const protocols = [
  ["tcp", "TCP"],
  ["http", "HTTP"],
  ["https", "HTTPS"],
  ["secret-provider-https","Secret provider HTTPS"],
  ["postgres", "PostgreSQL"],
  ["redis", "Redis"],
  ["grpc", "gRPC"],
  ["mysql", "MySQL"],
  ["tls", "TLS"],
].map(([value, label]) => ({ value, label }));
const providerProtocol = "secret-provider-https";
const purposeOptions = options(
  "Health check",
  "Secret provider",
  "All existing purposes",
);
const purposeOf = (protocol: string) =>
  protocol === providerProtocol
    ? "Secret provider"
    : protocol === "*"
      ? "All existing purposes"
      : "Health check";
const protocolOptions = (protocol: string) =>
  protocol === providerProtocol
    ? [{ value: providerProtocol, label: "HTTPS" }]
    : protocols.filter((p) => p.value !== providerProtocol);
const initialRule: Rule = {
  name: "",
  action: "Allow",
  destinationType: "IP",
  destination: "",
  ports: "",
  protocol: "",
  environmentId: "",
  serviceId: "",
  executionSource: "",
  justification: "",
  enabled: true,
};
const valueLabel = (
  value: string,
  choices: { value: string; label: string }[],
  fallback = "Select a value",
) => choices.find((o) => o.value === value)?.label ?? (value || fallback);
const all = (label: string) => ({ value: "*", label });
const target = (host: string, port: number) =>
  !port ? host : `${host.includes(":") ? "[" + host + "]" : host}:${port}`;
const blockedURL = "/api/v1/security/blocked-destinations";
const configURL = networkURL + "/configuration";

const emptyConnection: Connection = {
  host: "", port: 0, protocol: "", environmentId: "", serviceId: "", executionSource: "Core",
};

// Rule and history rows have read-only evidence fields. Only send connection
// configuration to the strict evaluator request.
function connectionFields({ host, port, protocol, environmentId, serviceId, executionSource }: Connection): Connection {
  return { host, port, protocol, environmentId, serviceId, executionSource };
}

function ruleConnection(rule: Rule): Connection {
  return {
    host: rule.destinationType === "CIDR" || !rule.destinationType ? "" : rule.destination,
    port: Number(/^\d+/.exec(rule.ports)?.[0]) || 0,
    protocol: rule.protocol === "*" ? "" : rule.protocol,
    environmentId: rule.environmentId === "*" ? "" : rule.environmentId,
    serviceId: rule.serviceId === "*" ? "" : rule.serviceId,
    executionSource: rule.executionSource === "*" ? "Core" : rule.executionSource,
  };
}

function allowDraft(input: Connection): Partial<Rule> {
  return {
    action: "Allow", destination: input.host, ports: String(input.port), protocol: input.protocol,
    destinationType: input.host.includes(":") || /^\d+(\.\d+){3}$/.test(input.host) ? "IP" : "Hostname",
    environmentId: input.environmentId, serviceId: input.protocol === providerProtocol ? "*" : input.serviceId, executionSource: input.executionSource,
  };
}

type EvaluationActions = {
  deployment?: () => void;
  networks?: () => void;
  rule?: (id: string) => void;
  create?: (input: Connection) => void;
};

function EvaluationRecommendation({ result, input, actions }: { result: Decision; input: Connection; actions?: EvaluationActions }) {
  const provider = input.protocol === providerProtocol;
  if (result.decision === "Allowed") return <p>{provider ? "Test the configured provider connection to verify HTTPS and authentication." : "Run the relevant health check to verify connectivity."} {result.executionSource === "Agent" && "The assigned agent and its installed executor still apply their own restrictions."}</p>;
  if (result.decision === "Indeterminate") return <p>{provider ? "Review the hostname, then test the configured provider." : "Review the hostname, then run the relevant health check."} Core checks the resolved addresses and the connected peer at execution time.</p>;
  if (["ManagedNetworkDenied", "PublicHostnameAuthorizationDisabled"].includes(result.reasonCode)) return <div><p>{result.message}</p>{actions?.networks && <Button size="sm" onClick={actions.networks}>Manage networks</Button>}</div>;
  if (result.policyOrigin === "Deployment") return <div>
    <p>Ask the deployment administrator to review <code>{result.setting || "health.allowedNetworks"}</code>. Managed rules cannot expand this boundary.</p>
    {actions?.deployment && <Button size="sm" onClick={actions.deployment}>View deployment configuration</Button>}
  </div>;
  if (result.matchedRuleId === "system:protected") return <p>This destination is protected by the system. Review the registered destination and use its supported service endpoint.</p>;
  if (result.reasonCode === "NoMatchingAllowRule") return <div>
    <p>No applicable authorization covers this connection. Review the connection purpose, environment and execution source before creating a scoped rule.</p>
    {actions?.create && <Button size="sm" onClick={() => actions.create?.({ ...input, host: result.destination.host })}>Create Allow rule</Button>}
  </div>;
  if (result.reasonCode === "ExplicitDenyRule" && result.matchedRuleId) return <div>
    <p>Review the scope and purpose of the matching Deny rule.</p>
    {actions?.rule && <Button size="sm" onClick={() => actions.rule?.(result.matchedRuleId!)}>View matching rule</Button>}
  </div>;
  return <p>Review the destination configuration and technical details before making any changes.</p>;
}

export function PolicyEvaluator({
  catalog,
  initial,
  actions,
}: {
  catalog: PolicyContext;
  initial?: Connection;
  actions?: EvaluationActions;
}) {
  const [input, setInput] = useState<Connection>(
    initial ? connectionFields(initial) : emptyConnection,
  );
  const [answer, setAnswer] = useState<{
    input: Connection;
    result?: Decision;
    error?: string;
  }>();
  const [working, setWorking] = useState(false);
  const pending = useRef<AbortController>();
  useEffect(() => () => pending.current?.abort(), []);
  const matching = answer?.input === input ? answer : undefined;
  function set<K extends keyof Connection>(key: K, value: Connection[K]) {
    pending.current?.abort();
    pending.current = undefined;
    setWorking(false);
    setInput((current) => ({
      ...current, [key]: value,
      ...(key === "protocol" && value === providerProtocol
        ? { serviceId: "", executionSource: "Core" }
        : {}),
      ...(key === "protocol" && value !== "tcp" && value !== "tls" && current.executionSource === "Agent"
        ? { executionSource: "Core" } : {}),
    }));
    setAnswer(undefined);
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    event.stopPropagation();
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setWorking(true);
    setAnswer(undefined);
    try {
      const result = await send<Decision>(networkURL + "/evaluate", "POST", input, controller.signal);
      if (!controller.signal.aborted) setAnswer({ input, result });
    } catch (error) {
      if (!controller.signal.aborted) setAnswer({ input, error: errorText(error) });
    } finally {
      if (pending.current === controller) {
        pending.current = undefined;
        setWorking(false);
      }
    }
  }
  const result = matching?.result;
  return (
    <div className="admin-evaluator">
      <section className="admin-stack">
        <h3>Connection configuration</h3>
        <form className="admin-stack" onSubmit={submit}>
          <Choice
            label="Connection purpose"
            value={purposeOf(input.protocol)}
            choices={purposeOptions.filter(
              (p) => p.value !== "All existing purposes",
            )}
            set={(value) =>
              set(
                "protocol",
                value === "Secret provider" ? providerProtocol : "https",
              )
            }
          />

          <Field
            label="Destination"
            value={input.host}
            set={(value) => set("host", value)}
            required
          />
          <div className="admin-form-row">
            <Field
              label="Port"
              value={input.port || ""}
              set={(value) => set("port", Number(value))}
              type="number"
              required
            />
            <Choice
              label="Protocol"
              value={input.protocol}
              choices={protocolOptions(input.protocol)}
              set={(value) => set("protocol", value)}
              placeholder="Select protocol"
              required
            />
          </div>
          <div className="admin-form-row">
            <Choice
              label="Environment"
              value={input.environmentId}
              choices={[...scopes.environments(catalog.environments), all("Unscoped environment")]}
              set={(value) => set("environmentId", value)}
              placeholder="Select environment"
              required
            />
            <Choice
              label="Execution source"
              value={input.executionSource}
              choices={["tcp","tls"].includes(input.protocol)?options("Core","Agent"):core}
              set={(value) => set("executionSource", value)}
              required
            />
          </div>
          {input.protocol !== providerProtocol && (
            <Choice
            label="Service"
            value={input.serviceId}
            choices={[...scopes.services(catalog.services), all("Unscoped service")]}
            set={(value) => set("serviceId", value)}
            placeholder="Select service"
            required
          />
          )}
          <div>
            <Button type="submit" disabled={working}>
              {working ? "Evaluating…" : "Evaluate policy"}
            </Button>
          </div>
          <small className="admin-secondary">
            No network connection or DNS lookup will be performed.
          </small>
        </form>
      </section>
      <section className="admin-stack" aria-live="polite">
        <h3>Evaluation result</h3>
        {matching?.error && (
          <DialogFeedback
            title="Evaluation unavailable"
            message={matching.error}
          >
            <p>
              Review the destination, port and execution source. Agent evaluations require a permitted literal IP address and TCP or TLS.
            </p>
            {input.executionSource === "Agent" && (
              <p>
                <a href="/agents" target="_blank" rel="noopener noreferrer">Review Agent configuration</a></p>
            )}
          </DialogFeedback>
        )}
        {result ? (
          <>
            <State value={result.decision} />
            <p>{result.message}</p>
            <DetailsList
              items={[
                ["Policy origin", result.policyOrigin],
                [result.candidateRuleId && !result.matchedRuleId ? "Candidate rule" : "Matching rule", result.matchedRuleName || result.candidateRuleName || "None"],
                ["Policy version", result.policyVersion],
                ["Execution source", result.executionSource],
                ["Network connectivity", "Not tested"],
              ]}
            />
            {result.trace?.length ? (
              <section aria-label="Policy evaluation trace">
                <h4>Policy evaluation trace</h4>
                <ol className="network-policy-trace">
                  {result.trace.map((stage) => (
                    <li key={stage.layer}>
                    <div><strong>{stage.layer}</strong><State value={stage.status} /></div>
                    <p className="admin-secondary">{[stage.message, stage.origin, stage.matchingRule].filter(Boolean).join(" · ")}</p>
                  </li>
                  ))}
                </ol>
              </section>
            ) : null}
            <section className="network-recommendation">
              <h4>Recommended resolution</h4>
              <EvaluationRecommendation input={input} result={result} actions={actions} />
            </section>
            <details>
              <summary>Technical details</summary>
              <DetailsList items={[["Reason code", <code>{result.reasonCode}</code>], ["Setting", result.setting]]} />
            </details>
          </>
        ) : (
          <p className="admin-secondary">
            {working
              ? "Evaluating the current policy…"
              : "Evaluate a destination to see its effective policy."}
          </p>
        )}
      </section>
    </div>
  );
}

export function PolicyEvaluatorDialog({
  catalog, initial, actions, onClose,
}: {
  catalog: PolicyContext;
  initial?: Connection;
  actions?: EvaluationActions;
  onClose: () => void;
}) {
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent size="lg" className="network-evaluator-dialog">
        <DialogHeader>
          <DialogTitle>Evaluate network policy</DialogTitle>
          <DialogDescription>Inspect the effective authorization of an outbound connection without establishing network connectivity.</DialogDescription>
        </DialogHeader>
        <DialogBody><PolicyEvaluator catalog={catalog} initial={initial} actions={actions} /></DialogBody>
        <DialogFooter><Button onClick={onClose}>Close</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

const pendingPreview = { warnings: [] as string[] };
export function NetworkRuleDialog({
  initial = initialRule,
  catalog,
  mode,
  onClose,
  onSaved,
}: {
  initial?: Partial<Rule>;
  catalog: PolicyContext;
  mode: "create" | "edit" | "duplicate" | "delete";
  onClose: () => void;
  onSaved: (rule: Rule) => void;
}) {
  const [rule, setRule] = useState<Rule>(() => ({
    ...initialRule,
    ...initial,
    serviceId: initial.serviceId || "*",
    ...(initial.protocol === providerProtocol
      ? { executionSource: "Core", serviceId: "*" }
      : {}),
    justification: "",
    id: mode === "duplicate" ? undefined : initial.id,
  }));
  const [expiry, setExpiry] = useState(() =>
    rule.expiresAtUtc
      ? new Date(
          Date.parse(rule.expiresAtUtc) -
            new Date(rule.expiresAtUtc).getTimezoneOffset() * 60000,
        )
          .toISOString()
          .slice(0, 16)
      : "",
  );
  const [scope, setScope] = useState(() =>
    rule.serviceId && rule.serviceId !== "*"
      ? "Service"
      : rule.environmentId === "*"
        ? "Global"
        : "Environment",
  );
  const healthSelection = useRef<{
    protocol: string;
    executionSource: string;
    serviceId: string;
    scope: string;
  }>();
  function choosePurpose(value: string) {
    if (value === purposeOf(rule.protocol)) return;
    if (value === "Secret provider") {
      healthSelection.current = {
        protocol: rule.protocol,
        executionSource: rule.executionSource,
        serviceId: rule.serviceId,
        scope,
      };
      setRule((current) => ({
        ...current,
        protocol: providerProtocol,
        executionSource: "Core",
        serviceId: "*",
      }));
      if (scope === "Service")
        setScope(rule.environmentId === "*" ? "Global" : "Environment");
    } else if (rule.protocol === providerProtocol) {
      const previous = healthSelection.current;
      const protocol =
        value === "All existing purposes"
          ? "*"
          : previous?.protocol === "*"
            ? ""
            : (previous?.protocol ?? initialRule.protocol);
      const executor = previous?.executionSource ?? initialRule.executionSource;
      setRule((current) => ({
        ...current,
        protocol,
        executionSource:
          executor === "Agent" && !["tcp", "tls"].includes(protocol)
            ? initialRule.executionSource
            : executor,
        serviceId: previous?.serviceId ?? current.serviceId,
      }));
      setScope(previous?.scope ?? scope);
    } else {
      setRule((current) => ({
        ...current,
        protocol: value === "All existing purposes" ? "*" : "",
        executionSource:
          current.executionSource === "Agent"
            ? initialRule.executionSource
            : current.executionSource,
      }));
    }
    setDirty(true);
    setError("");
  }
  function chooseScope(value: string) {
    if (rule.protocol === providerProtocol && healthSelection.current) {
      healthSelection.current = {
        ...healthSelection.current,
        scope: value,
        serviceId: "*",
      };
    }
    setScope(value);
    setRule((current) => ({
      ...current,
      environmentId:
        value === "Global"
          ? "*"
          : current.environmentId === "*"
            ? ""
            : current.environmentId,
      serviceId:
        value === "Service"
          ? current.serviceId === "*"
            ? ""
            : current.serviceId
          : "*",
    }));
    setDirty(true);
    setError("");
  }
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [validation, setValidation] = useState<Record<string, string>>({});
  function validateFields(form: HTMLFormElement) {
    const fields = Array.from(
      form.querySelectorAll<
        HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement
      >("input, select, textarea"),
    );
    const invalid = fields.filter((field) => !field.validity.valid);
    const messages = Object.fromEntries(
      invalid.map((field) => [
        field.labels?.[0]?.querySelector("span")?.textContent?.trim() ??
          "Configuration",
        field.validationMessage,
      ]),
    );
    setValidation(messages);
    return invalid;
  }
  const formRef = useRef<HTMLFormElement>(null);
  const hasValidation = Object.keys(validation).length > 0;
  useEffect(() => {
    if (hasValidation && formRef.current) validateFields(formRef.current);
  }, [
    rule.protocol,
    rule.executionSource,
    rule.environmentId,
    rule.serviceId,
    scope,
    hasValidation,
  ]);
  const [report, setReport] = useState<{
    key: string;
    warnings: string[];
    error?: string;
  }>({ key: "", ...pendingPreview });
  const deleting = mode === "delete";
  const title = deleting
    ? "Delete network policy"
    : mode === "edit"
      ? "Edit network policy"
      : "Create network policy";
  const proposed = JSON.stringify({
    ...rule,
    justification: rule.justification || "Preview",
    expiresAtUtc: undefined,
  });
  useEffect(() => {
    if (
      deleting ||
      !rule.name ||
      !rule.destination ||
      !rule.ports ||
      !rule.protocol ||
      !rule.environmentId ||
      !rule.serviceId ||
      !rule.executionSource
    )
      return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      send<{ warnings: string[] }>(
        networkURL + "/preview",
        "POST",
        JSON.parse(proposed),
        controller.signal,
      ).then(
        (value) => {
          if (!controller.signal.aborted)
            setReport({ key: proposed, warnings: value.warnings });
        },
        (error) => {
          if (!controller.signal.aborted)
            setReport({ key: proposed, warnings: [], error: errorText(error) });
        },
      );
    }, 800);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [
    proposed,
    deleting,
    rule.name,
    rule.destination,
    rule.ports,
    rule.protocol,
    rule.environmentId,
    rule.serviceId,
    rule.executionSource,
  ]);
  function set<K extends keyof Rule>(key: K, value: Rule[K]) {
    setRule((current) => ({
      ...current,
      [key]: value,
      ...(key === "protocol" &&
      current.executionSource === "Agent" &&
      value !== "tcp" &&
      value !== "tls"
        ? { executionSource: initialRule.executionSource }
        : {}),
    }));
    setDirty(true);
    setError("");
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    event.stopPropagation();
    if (saving) return;
    setValidation({});
    setSaving(true);
    setError("");
    try {
      const method = deleting ? "DELETE" : mode === "edit" ? "PUT" : "POST";
      const path =
        method === "POST"
          ? networkURL
          : networkURL + "/" + encodeURIComponent(rule.id!);
      const value = await send<Rule>(path, method, {
        ...rule,
        expiresAtUtc: expiry ? new Date(expiry).toISOString() : undefined,
      });
      onSaved(value);
    } catch (error) {
      setError(errorText(error));
    } finally {
      setSaving(false);
    }
  }
  const environments = [
    all("All environments"),
    ...scopes.environments(catalog.environments),
  ];
  const services = [all("All services"), ...scopes.services(catalog.services)];
  const sources = [
    ...core,
    ...(["tcp", "tls"].includes(rule.protocol) ? options("Agent") : []),
    all(rule.action === "Allow" ? "Core health checks" : "Core and Agents"),
  ];
  const ruleProtocols = [
    ...protocolOptions(rule.protocol),
    ...(rule.protocol === providerProtocol
      ? []
      : [all("All connection protocols")]),
  ];
  const previewReady = !!(
    rule.name &&
    rule.destination &&
    rule.ports &&
    rule.protocol &&
    rule.environmentId &&
    rule.serviceId &&
    rule.executionSource
  );
  const justification = (
    <FormField label="Justification" error={validation.Justification}>
      <Textarea
        value={rule.justification}
        required
        maxLength={1000}
        onChange={(e) => set("justification", e.target.value)}
      />
    </FormField>
  );
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        className={
          deleting ? undefined : "admin-policy-modal network-rule-dialog"
        }
        dismissDirty={dirty}
        dismissLocked={saving}
      >
        <DialogHeader>
          {!deleting && (
            <span className="network-rule-heading-icon">
              <Shield size={22} aria-hidden="true" />
            </span>
          )}
          <div className="network-rule-title">
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>
              {deleting
                ? rule.name
                : "Configure an outbound connection authorization rule."}
            </DialogDescription>
          </div>
          {!deleting && (
            <div className="network-rule-status" data-enabled={rule.enabled}>
              <span>Rule status</span>
              <div>
                <span>{rule.enabled ? "Enabled" : "Disabled"}</span>
                <Switch
                  aria-label="Rule status"
                  checked={rule.enabled}
                  onCheckedChange={(enabled) => set("enabled", enabled)}
                  disabled={saving}
                />
              </div>
            </div>
          )}
        </DialogHeader>
        <form
          ref={formRef}
          className="admin-editor-form"
          data-validation-feedback="custom"
          onSubmit={submit}
          onInvalidCapture={(event) => {
            event.preventDefault();
            const fields = validateFields(event.currentTarget);
            if (event.target === fields[0]) fields[0]?.focus();
          }}
          onChangeCapture={(event) => {
            if (!Object.keys(validation).length) return;
            const form = event.currentTarget;
            window.requestAnimationFrame(() => {
              if (form.isConnected) validateFields(form);
            });
          }}
        >
          {deleting ? (
            <DialogBody>
              <div className="admin-stack">
                <p>Remove this rule from the effective policy?</p>
                {justification}
              </div>
            </DialogBody>
          ) : (
            <DialogBody className="network-rule-content">
              <div className="network-rule-layout">
                <div className="network-rule-configuration">
                  <section
                    className="network-rule-section"
                    aria-labelledby="network-rule-general"
                  >
                    <h3 id="network-rule-general">
                      <Settings2 size={16} aria-hidden="true" /> General
                      configuration
                    </h3>
                    <div className="network-rule-fields">
                      <div className="network-rule-wide">
                        <Field
                          label="Rule name"
                          value={rule.name}
                          set={(v) => set("name", v)}
                          maxLength={120}
                          required
                          error={validation["Rule name"]}
                        />
                      </div>
                      <Choice
                        label="Connection purpose"
                        value={purposeOf(rule.protocol)}
                        choices={purposeOptions}
                        set={choosePurpose}
                      />
                      <fieldset className="network-rule-action">
                        <legend>Action</legend>
                        <div className="network-action-segments">
                          {["Allow", "Deny"].map((value) => {
                            const Icon = value === "Allow" ? Check : Ban;
                            return (
                              <label
                                key={value}
                                data-action={value}
                                data-selected={rule.action === value}
                              >
                                <input
                                  type="radio"
                                  name="action"
                                  value={value}
                                  checked={rule.action === value}
                                  onChange={() => set("action", value)}
                                />
                                <Icon size={16} aria-hidden="true" /> {value}
                              </label>
                            );
                          })}
                        </div>
                      </fieldset>
                      {(rule.protocol === "*" ||
                        rule.protocol === providerProtocol) && (
                        <p className="network-rule-context network-rule-wide">
                          <Info size={16} aria-hidden="true" />
                          <span>
                            {rule.protocol === providerProtocol
                              ? "Provider credential access requires an exact hostname or IP, one port and Core execution."
                              : "Existing protocol wildcards do not grant application Secret Provider access."}
                          </span>
                        </p>
                      )}
                    </div>
                  </section>
                  <section
                    className="network-rule-section"
                    aria-labelledby="network-rule-destination"
                  >
                    <h3 id="network-rule-destination">
                      <Globe size={16} aria-hidden="true" /> Destination
                    </h3>
                    <div className="network-rule-fields">
                      <Choice
                        label="Destination type"
                        value={rule.destinationType}
                        choices={options("IP", "CIDR", "Hostname")}
                        set={(v) => set("destinationType", v)}
                        required
                        error={validation["Destination type"]}
                      />
                      {rule.protocol === providerProtocol ? (
                        <FormField label="Protocol">
                          <div
                            className="network-rule-readonly"
                            title="The Secret provider purpose requires HTTPS."
                          >
                            <Input
                              value="HTTPS"
                              readOnly
                              title="The Secret provider purpose requires HTTPS."
                            />
                            <LockKeyhole size={14} aria-hidden="true" />
                          </div>
                        </FormField>
                      ) : (
                        <Choice
                          label="Protocol"
                          value={rule.protocol}
                          choices={ruleProtocols}
                          set={(v) => set("protocol", v)}
                          required
                          placeholder="Select protocol"
                          error={validation.Protocol}
                        />
                      )}
                      <Field
                        label="Address"
                        value={rule.destination}
                        set={(v) => set("destination", v)}
                        required
                        maxLength={253}
                        error={validation.Address}
                      />
                      <Field
                        label="Ports"
                        value={rule.ports}
                        set={(v) => set("ports", v)}
                        required
                        placeholder={
                          rule.protocol === providerProtocol
                            ? "443"
                            : "5432, 8000-8010"
                        }
                        error={validation.Ports}
                      />
                    </div>
                  </section>
                  <section
                    className="network-rule-section"
                    aria-labelledby="network-rule-scope"
                  >
                    <h3 id="network-rule-scope">
                      <Shield size={16} aria-hidden="true" /> Scope and
                      execution
                    </h3>
                    <div className="network-rule-fields">
                      <Choice
                        label="Policy scope"
                        value={scope}
                        choices={options(
                          ...(rule.protocol === providerProtocol
                            ? ["Global", "Environment"]
                            : ["Global", "Environment", "Service"]),
                        )}
                        set={chooseScope}
                      />
                      {scope !== "Global" && (
                        <Choice
                          label="Environment"
                          value={rule.environmentId}
                          choices={
                            scope === "Service"
                              ? environments
                              : environments.filter((e) => e.value !== "*")
                          }
                          set={(v) => set("environmentId", v)}
                          required
                          placeholder="Select environment"
                          error={validation.Environment}
                        />
                      )}
                      {scope === "Service" &&
                        rule.protocol !== providerProtocol && (
                          <Choice
                            label="Service"
                            value={rule.serviceId}
                            choices={services.filter((v) => v.value !== "*")}
                            set={(v) => set("serviceId", v)}
                            required
                            placeholder="Select service"
                            error={validation.Service}
                          />
                        )}
                      {rule.protocol === providerProtocol &&
                      rule.executionSource === "Core" ? (
                        <FormField label="Execution source">
                          <div
                            className="network-rule-readonly"
                            title="Secret providers execute on Alauda Core."
                          >
                            <Input
                              value="Core"
                              readOnly
                              title="Secret providers execute on Alauda Core."
                            />
                            <LockKeyhole size={14} aria-hidden="true" />
                          </div>
                        </FormField>
                      ) : (
                        <Choice
                          label="Execution source"
                          value={rule.executionSource}
                          choices={
                            rule.protocol === providerProtocol
                              ? [
                                  ...core,
                                  ...(rule.executionSource === "*"
                                    ? [all("Core health checks")]
                                    : []),
                                ]
                              : sources
                          }
                          set={(v) => set("executionSource", v)}
                          required
                          placeholder="Select executor"
                          error={validation["Execution source"]}
                        />
                      )}
                      <Field
                        label="Expiration"
                        value={expiry}
                        set={(v) => {
                          setExpiry(v);
                          setDirty(true);
                        }}
                        type="datetime-local"
                        error={validation.Expiration}
                      />
                      <div className="network-rule-wide">{justification}</div>
                    </div>
                  </section>
                </div>
                <aside
                  className="network-rule-preview"
                  aria-label="Policy preview"
                >
                  <h3>Policy preview</h3>
                  <p className="admin-secondary">Proposed configuration</p>
                  <State
                    value={previewReady ? rule.action : "Not configured"}
                  />
                  <DetailsList
                    items={[
                      [
                        "Destination",
                        <code>{rule.destination || "Not configured"}</code>,
                      ],
                      ["Ports", <code>{rule.ports || "Required"}</code>],
                      ["Connection purpose", purposeOf(rule.protocol)],
                      [
                        "Protocol",
                        valueLabel(rule.protocol, ruleProtocols, "Required"),
                      ],
                      ["Scope", scope],
                      ["Rule status", rule.enabled ? "Enabled" : "Disabled"],
                      ...(scope !== "Global"
                        ? [
                            [
                              "Environment",
                              valueLabel(
                                rule.environmentId,
                                environments,
                                "Required",
                              ),
                            ] as [string, ReactNode],
                          ]
                        : []),
                      ...(scope === "Service"
                        ? [
                            [
                              "Service",
                              valueLabel(rule.serviceId, services, "Required"),
                            ] as [string, ReactNode],
                          ]
                        : []),
                      [
                        "Executor",
                        valueLabel(rule.executionSource, sources, "Required"),
                      ],
                      ["Expiration", expiry ? date(expiry) : "No expiration"],
                    ]}
                  />
                  <h4>Connection scope</h4>
                  <div
                    className="network-rule-flow"
                    data-action={
                      rule.enabled && previewReady ? rule.action : "Incomplete"
                    }
                  >
                    <span>
                      <Server size={22} aria-hidden="true" />
                      <small>
                        {rule.executionSource === "Core"
                          ? "Alauda Core"
                          : rule.executionSource === "Agent"
                            ? "Alauda Agent"
                            : "Executor"}
                      </small>
                    </span>
                    <ArrowRight size={16} aria-hidden="true" />
                    <span className="network-flow-decision">
                      {rule.action === "Allow" ? (
                        <Check size={20} aria-hidden="true" />
                      ) : (
                        <Ban size={20} aria-hidden="true" />
                      )}
                      <small>{rule.action}</small>
                    </span>
                    <ArrowRight size={16} aria-hidden="true" />
                    <span>
                      <Globe size={22} aria-hidden="true" />
                      <small>{rule.destination || "Destination"}</small>
                    </span>
                  </div>
                  {!rule.enabled && (
                    <p className="network-rule-disabled-note">
                      Disabled rules do not participate in policy evaluation.
                      Other rules and mandatory security boundaries still apply.
                    </p>
                  )}
                  <div className="network-rule-boundaries">
                    <LockKeyhole size={16} aria-hidden="true" />
                    <div>
                      <strong>Security boundaries apply</strong>
                      <p>
                        Mandatory network restrictions remain enforced.
                        Connectivity is evaluated separately.
                      </p>
                    </div>
                  </div>
                  {report.key === proposed && report.error && !error && (
                    <DialogFeedback
                      title="Rule preview unavailable"
                      message={report.error}
                    />
                  )}
                  {report.key === proposed &&
                    !report.error &&
                    report.warnings.length > 0 && (
                      <Alert tone="warning" title="Policy preview">
                        <ul>
                          {report.warnings.map((warning, i) => (
                            <li key={i}>{warning}</li>
                          ))}
                        </ul>
                      </Alert>
                    )}
                </aside>
              </div>
            </DialogBody>
          )}
          {!error && Object.keys(validation).length > 0 && (
            <DialogFeedback
              tone="warning"
              title="Complete the required configuration"
              message={Object.keys(validation).join(", ") + " need attention."}
              focusInvalid
            />
          )}
          {error && (
            <DialogFeedback
              title="Network rule operation failed"
              message={error}
            />
          )}
          <DialogFooter>
            <span className="admin-state">
              <Shield size={16} /> Changes are audited
            </span>
            <div className="admin-actions">
              <DialogCancel type="button" onClick={onClose}>
                Cancel
              </DialogCancel>
              <Button
                type="submit"
                variant={deleting ? "danger" : "primary"}
                disabled={saving}
                aria-busy={saving}
              >
                {saving
                  ? "Saving…"
                  : deleting
                    ? "Delete rule"
                    : mode === "edit"
                      ? "Save changes"
                      : "Create rule"}
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function NetworkPolicies({
  catalog,
  review,
  evaluate,
  showRule,
  blockedDetails,
  configuration,
  viewConfiguration,
  configurePolicy,
  manageNetworks,
  refresh,
  search,
  setSearch,
}: {
  catalog: PolicyContext;
  review: () => void;
  evaluate: (c?: Connection) => void;
  showRule: (id: string) => void;
  blockedDetails: (row: Blocked, hours: string) => void;
  configuration: ReturnType<typeof useAdminData<NetworkConfiguration>>;
  viewConfiguration: () => void;
  configurePolicy: () => void;
  manageNetworks: () => void;
  refresh: number;
  search: string;
  setSearch: (v: string) => void;
}) {
  const [env, setEnv] = useState("");
  const [action, setAction] = useState("");
  const [advanced, setAdvanced] = useState({
    source: "",
    status: "",
    origin: "",
  });
  const [draft, setDraft] = useState(advanced);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const { source, status, origin } = advanced;
  const emptyAdvanced = { source: "", status: "", origin: "" };
  const extraCount = Object.values(advanced).filter(Boolean).length;
  const environments = [
    all("All environments scope"),
    ...scopes.environments(catalog.environments),
  ];
  const sources = [...options("Core", "Agent"), all("All sources scope")];
  const chips = [
    { label: "Search", value: search, remove: () => setSearch("") },
    {
      label: "Environment",
      value: env && valueLabel(env, environments),
      remove: () => setEnv(""),
    },
    { label: "Action", value: action, remove: () => setAction("") },
    {
      label: "Execution source",
      value: source && valueLabel(source, sources),
      remove: () => setAdvanced({ ...advanced, source: "" }),
    },
    {
      label: "Status",
      value: status,
      remove: () => setAdvanced({ ...advanced, status: "" }),
    },
    {
      label: "Origin",
      value: origin,
      remove: () => setAdvanced({ ...advanced, origin: "" }),
    },
  ].filter((chip) => chip.value);
  function clearFilters() {
    setSearch("");
    setEnv("");
    setAction("");
    setAdvanced(emptyAdvanced);
  }
  const [revision, setRevision] = useState(0);
  const [editor, setEditor] = useState<{
    mode: "create" | "edit" | "duplicate" | "delete";
    rule?: Rule;
  }>();
  const [loadError, setLoadError] = useState("");
  const page = useAdminPage<Rule>(
    networkURL,
    {
      search,
      environmentId: env,
      source,
      action,
      status,
      origin,
      summary: "true",
    },
    revision + refresh,
  );
  const summary = page.data as NetworkPage | undefined;
  const recent = useAdminData<Page<Blocked>>(blockedURL + "?pageSize=5");
  async function open(
    rule: Rule,
    mode: "edit" | "duplicate" | "delete",
    toggle = false,
  ) {
    try {
      const value = await restRequest<Rule>(
        networkURL + "/" + encodeURIComponent(rule.id!),
      );
      setEditor({
        mode,
        rule: toggle ? { ...value, enabled: !value.enabled } : value,
      });
      setLoadError("");
    } catch (error) {
      setLoadError(errorText(error));
    }
  }
  const rows = page.data?.items ?? [];
  const end = page.offset + rows.length;
  const defaultAction =
    configuration.data?.defaultAction ?? summary?.defaultAction;
  const onlyManaged =
    page.data &&
    !chips.length &&
    !page.offset &&
    !page.data.nextPageToken &&
    rows.length > 0 &&
    rows.every((rule) => rule.isSystemManaged);
  return (
    <div className="network-policies">
      <section aria-label="Security overview">
        <Metrics
          items={[
            {
              label: "Default policy",
              value: defaultPolicyLabel(defaultAction),
              note: "Core fallback",
              role: defaultAction === "Allow" ? "warning" : "neutral",
              icon: Shield,
            },
            {
              label: "Active Allow rules",
              icon: ShieldCheck,
              role: "success",
              value: summary?.allowRules ?? "—",
              note: "Active authorizations",
            },
            {
              label: "Active Deny rules",
              icon: ShieldX,
              role: "danger",
              value: summary?.denyRules ?? "—",
              note: "Active denials",
            },
            {
              label: "Blocked attempts",
              icon: ShieldAlert,
              role: summary?.blockedAttempts ? "warning" : "neutral",
              value: summary?.blockedAttempts ?? "—",
              note: "Last 24 hours",
            },
          ]}
        />
      </section>
      <ContextualAction
        label="Evaluate policy"
        icon={Activity}
        variant="secondary"
        onClick={() => evaluate()}
      />
      <ContextualAction
        label="Create rule"
        icon={Plus}
        onClick={() => setEditor({ mode: "create" })}
      />
      <EffectiveNetworkConfiguration
        configuration={configuration.data}
        error={configuration.error}
        loading={configuration.loading}
        view={viewConfiguration}
        configure={configurePolicy}
        manage={manageNetworks}
      />
      <section
        className="network-panel"
        aria-labelledby="network-rules-heading"
      >
        <header className="network-panel-heading">
          <div>
            <h2 id="network-rules-heading">Network rules</h2>
            <p>Manage destination authorization rules.</p>
          </div>
          {page.data && (
            <span className="network-count">
              {rows.length} {rows.length === 1 ? "rule" : "rules"}
              {page.offset || page.data.nextPageToken ? " on this page" : ""}
            </span>
          )}
        </header>
        <div className="network-toolbar">
          <Field
            label="Search"
            placeholder="Search policies…"
            value={search}
            set={setSearch}
          />
          <Choice
            label="Environment"
            value={env}
            set={setEnv}
            choices={environments}
            placeholder="Any environment"
          />
          <Choice
            label="Action"
            value={action}
            set={setAction}
            choices={options("Allow", "Deny")}
            placeholder="Any action"
          />
          <Popover.Root
            open={filtersOpen}
            onOpenChange={(open) => {
              if (open) setDraft(advanced);
              setFiltersOpen(open);
            }}
          >
            <Popover.Trigger asChild>
              <Button variant="secondary">
                <SlidersHorizontal size={15} />
                Filters{extraCount > 0 && ` (${extraCount})`}
              </Button>
            </Popover.Trigger>
            <Popover.Portal>
              <Popover.Content
                aria-label="Additional rule filters"
                className="alauda-options network-filter-popover"
                align="end"
                sideOffset={6}
                collisionPadding={12}
              >
                <Choice
                  label="Execution source"
                  value={draft.source}
                  set={(source) => setDraft({ ...draft, source })}
                  choices={sources}
                  placeholder="Any source"
                />
                <Choice
                  label="Status"
                  value={draft.status}
                  set={(status) => setDraft({ ...draft, status })}
                  choices={options("Active", "Disabled", "Expired")}
                  placeholder="Any status"
                />
                <Choice
                  label="Origin"
                  value={draft.origin}
                  set={(origin) => setDraft({ ...draft, origin })}
                  choices={options(
                    "System",
                    "Deployment",
                    "Migrated",
                    "Custom",
                  )}
                  placeholder="Any origin"
                />
                <div className="network-filter-actions">
                  <Button onClick={() => setDraft(emptyAdvanced)}>Reset</Button>
                  <Button
                    variant="primary"
                    onClick={() => {
                      setAdvanced(draft);
                      setFiltersOpen(false);
                    }}
                  >
                    Apply
                  </Button>
                </div>
              </Popover.Content>
            </Popover.Portal>
          </Popover.Root>
        </div>
        {chips.length > 0 && (
          <div className="network-filter-chips" aria-label="Active filters">
            {chips.map((chip) => (
              <FilterChip
                key={chip.label}
                label={chip.label}
                value={chip.value}
                onRemove={chip.remove}
              />
            ))}
            <Button size="sm" variant="link" onClick={clearFilters}>
              Clear all
            </Button>
          </div>
        )}
        {loadError && (
          <Alert tone="danger" title="Rule unavailable">
            {loadError}
          </Alert>
        )}
        <AdminTable
          label="Outbound network policies"
          empty={
            chips.length ? (
              <>
                No policies match these filters.{" "}
                <Button variant="link" onClick={clearFilters}>
                  Clear filters
                </Button>
              </>
            ) : (
              "No user-managed rules configured."
            )
          }
          loading={page.loading}
          error={page.error}
          columns={[
            "Name / Destination",
            "Ports",
            "Environment",
            "Execution source",
            "Action",
            "Status",
            "Origin",
            "Actions",
          ]}
          rows={(page.data?.items ?? []).map((rule) => [
            <span className="network-rule-name">
              <strong>{rule.name}</strong>
              {rule.destinationType ? (
                <code>{rule.destination}</code>
              ) : (
                <small>{rule.destination}</small>
              )}
            </span>,
            <code>{rule.ports === "*" ? "All" : rule.ports}</code>,
            valueLabel(rule.environmentId, [
              all("All"),
              ...scopes.environments(catalog.environments),
            ]),
            rule.executionSource === "*" ? "All" : rule.executionSource,
            <StatusIndicator
              domain="policy"
              status={rule.enabled ? rule.action : "disabled"}
              label={
                rule.origin === "Deployment" &&
                rule.action === "Allow" &&
                configuration.data?.deploymentBoundary?.boundaryOnly
                  ? "Boundary"
                  : rule.action
              }
              variant="badge"
            />,
            <State
              value={
                rule.isSystemManaged
                  ? "Protected"
                  : !rule.enabled
                    ? "Disabled"
                    : rule.expiresAtUtc &&
                        Date.parse(rule.expiresAtUtc) <= Date.now()
                      ? "Expired"
                      : "Active"
              }
            />,
            <span className="admin-secondary">
              {rule.origin}
              {rule.isSystemManaged ? " · System-managed" : ""}
            </span>,
            <ActionMenu
              label={`Actions for ${rule.name}`}
              items={[
                { label: "View details", onSelect: () => showRule(rule.id!) },
                ...(rule.destinationType
                  ? [
                      {
                        label: "Evaluate rule",
                        onSelect: () => evaluate(ruleConnection(rule)),
                      },
                    ]
                  : []),
                ...(rule.isSystemManaged
                  ? []
                  : [
                      {
                        label: "Edit",
                        onSelect: () => void open(rule, "edit"),
                      },
                      {
                        label: "Duplicate as draft",
                        onSelect: () => void open(rule, "duplicate"),
                      },
                      {
                        label: rule.enabled ? "Disable" : "Enable",
                        onSelect: () => void open(rule, "edit", true),
                      },
                      {
                        label: "Delete",
                        destructive: true,
                        onSelect: () => void open(rule, "delete"),
                      },
                    ]),
              ]}
            />,
          ])}
        />
        {page.data && (
          <footer className="network-table-footer">
            <div>
              {rows.length
                ? `Showing ${page.offset + 1}–${end}${page.data.nextPageToken ? "" : " of " + end} ${end === 1 && !page.data.nextPageToken ? "rule" : "rules"}`
                : "0 rules"}
              {onlyManaged && <small>No user-managed rules configured.</small>}
            </div>
            {page.pagination}
          </footer>
        )}
      </section>
      <section
        className="network-panel"
        aria-labelledby="recent-network-heading"
      >
        <header className="network-panel-heading">
          <div>
            <h2 id="recent-network-heading">Recently blocked destinations</h2>
            <p>Security activity during the last 24 hours.</p>
          </div>
          <Button size="sm" onClick={review}>
            View all <ArrowUpRight size={14} />
          </Button>
        </header>
        {recent.data &&
        !recent.error &&
        !recent.loading &&
        recent.data.items.length === 0 ? (
          <div className="network-empty">
            <ShieldCheck size={22} aria-hidden="true" />
            <strong>No blocked destinations</strong>
            <p>No blocked connections recorded in the last 24 hours.</p>
          </div>
        ) : (
          <BlockedTable
            label="Recently blocked destinations"
            items={recent.data?.items}
            loading={recent.loading}
            error={recent.error}
            details={(row) => blockedDetails(row, "24")}
            evaluate={evaluate}
          />
        )}
      </section>
      {editor && (
        <NetworkRuleDialog
          catalog={catalog}
          mode={editor.mode}
          initial={editor.rule}
          onClose={() => setEditor(undefined)}
          onSaved={() => {
            setEditor(undefined);
            setRevision(revision + 1);
          }}
        />
      )}
    </div>
  );
}

function NetworkRuleDetails({ id, catalog, close }: { id: string; catalog: PolicyContext; close: () => void;
}) {
  const selected = useAdminData<Rule>(networkURL + "/" + encodeURIComponent(id));
  const rule = selected.data;
  return (
    <DetailDrawer title="Network policy details" close={close} error={selected.error}>
      {selected.loading && <p role="status">Loading rule…</p>}
      {rule && (
        <div className="network-rule-details"><DetailsList items={[
        ["Name", rule.name], ["Description", rule.description], ["Action", <State value={rule.action} />],
        ["Origin", rule.origin], ["Destination", <code>{rule.destination}</code>], ["Ports", rule.ports], ["Protocol", rule.protocol],
        ["Environment", valueLabel(rule.environmentId, [all("All"), ...scopes.environments(catalog.environments)])],
        ["Service", valueLabel(rule.serviceId, [all("All"), ...scopes.services(catalog.services)])],
        ["Execution source", rule.executionSource], ["Justification", rule.justification || undefined],
        ["Expiration", rule.expiresAtUtc ? date(rule.expiresAtUtc) : "No expiration"], ["Version", rule.version || undefined],
      ]} /></div>
      )}
    </DetailDrawer>
  );
}

export function DetailDrawer({
  title,
  close,
  children,
  error,
}: {
  title: string;
  close: () => void;
  children: React.ReactNode;
  error?: string;
}) {
  return (
    <Drawer
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <DrawerContent className="admin-drawer">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>Record details</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <div className="admin-stack">
            {error ? (
              <Alert tone="danger" title="Details unavailable">
                {error}
              </Alert>
            ) : (
              children || "Loading details…"
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button onClick={close}>Close</Button>
        </DialogFooter>
      </DrawerContent>
    </Drawer>
  );
}

function BlockedDestinations({
  catalog,
  evaluate,
  details,
}: {
  catalog: PolicyContext;
  evaluate: (c: Connection) => void;
  details: (row: Blocked, hours: string) => void;
}) {
  const [hours, setHours] = useState("24");
  const [search, setSearch] = useState("");
  const [env, setEnv] = useState("");
  const [source, setSource] = useState("");
  const [reason, setReason] = useState("");
  const page = useAdminPage<Blocked>(blockedURL, {
    hours,
    search,
    environmentId: env,
    source,
    reason,
  });
  return (
    <div className="admin-stack">
      <div className="admin-filters">
        <Choice
          label="Time window"
          value={hours}
          choices={[
            { value: "24", label: "Last 24 hours" },
            { value: "72", label: "Last 3 days" },
            { value: "168", label: "Last 7 days" },
          ]}
          set={setHours}
        />
        <Field label="Search" value={search} set={setSearch} />
        <Choice
          label="Environment"
          placeholder="Any environment"
          value={env}
          choices={scopes.environments(catalog.environments)}
          set={setEnv}
        />
        <Choice
          label="Source"
          placeholder="Any source"
          value={source}
          choices={options("Core", "Agent")}
          set={setSource}
        />
        <Choice
          label="Reason"
          placeholder="Any reason"
          value={reason}
          choices={options(
            "NoMatchingAllowRule",
            "ExplicitDenyRule",
            "DeploymentNetworkDenied",
            "ExternalDeploymentDenied",
            "ManagedNetworkDenied",
            "PublicHostnameAuthorizationDisabled",
            "PortNotAllowed",
            "AddressRangeDenied",
            "PolicyUnavailable",
            "PolicyConfigurationError",
          )}
          set={setReason}
        />
      </div>
      <BlockedTable
        label="Blocked destinations"
        empty={search || env || source || reason || hours !== "24" ? (
            <>
              No blocked destinations match these filters.{" "}
              <Button variant="link" onClick={() => {
            setSearch(""); setEnv(""); setSource(""); setReason(""); setHours("24");
          }}>Clear filters</Button></>
          ) : (
            "No blocked destinations in the last 24 hours."
          )
        }
        error={page.error}
        loading={page.loading}
        items={page.data?.items}
        evaluate={evaluate}
        details={(row) => details(row, hours)}
      />
      {page.pagination}
    </div>
  );
}

function BlockedTable({
  label, items, loading, error, empty, evaluate, details,
}: {
  label: string; items?: Blocked[]; loading: boolean; error?: string; empty?: ReactNode;
  evaluate: (row: Blocked) => void; details: (row: Blocked) => void;
}) {
  return (
    <AdminTable label={label}
    empty={empty ?? "No blocked destinations in the last 24 hours."}
    columns={["Destination", "Service", "Environment", "Execution source", "Reason", "Attempts", "Last occurrence", "Actions"]}
    loading={loading} error={error}
    rows={(items ?? []).map((row) => [
      <span className="admin-stacked"><code>{target(row.host, row.port)}</code><small className="admin-secondary">{row.protocol?.toUpperCase()}</small></span>,
      row.service, row.environment, row.executionSource,
      <StatusIndicator domain="policy" status="blocked" label={row.reason || "Unknown"} />,
      row.attempts, date(row.lastSeenUtc),
      <ActionMenu label={`Actions for ${target(row.host, row.port)}`} items={[
        { label: "Details", onSelect: () => details(row) },
        ...(protocols.some((protocol) => protocol.value === row.protocol) && row.port > 0
          ? [{ label: "Review", onSelect: () => evaluate(row) }] : []),
      ]} />,
    ])} />
  );
}

type HistoricalAttempt = { observedUtc: string; policyOrigin: string; policyVersion: string; matchedRuleId: string; healthCheckId: string;
};

function BlockedHistoryDialog({ row, hours, close, evaluate }: { row: Blocked; hours: string; close: () => void; evaluate: () => void;
}) {
  const history = useAdminPage<HistoricalAttempt>(blockedURL + "/attempts", {
    host: row.host, port: String(row.port), protocol: row.protocol, serviceId: row.serviceId,
    environmentId: row.environmentId, source: row.executionSource, reason: row.reason, hours,
  });
  return (
    <Dialog open onOpenChange={(open) => { if (!open) close(); }}>
      <DialogContent size="lg" className="network-config-dialog">
        <DialogHeader>
          <DialogTitle>Blocked destination details</DialogTitle>
          <DialogDescription>Historical attempts for {target(row.host, row.port)}. Review evaluates the current policy.</DialogDescription>
        </DialogHeader>
        <DialogBody className="admin-stack">
          <DetailsList items={[
            ["Historical denial", row.reason || "Unknown"], ["Service", row.service], ["Environment", row.environment],
            ["Execution source", row.executionSource], ["Attempts", row.attempts], ["First occurrence", date(row.firstSeenUtc)],
            ["Last occurrence", date(row.lastSeenUtc)],
          ]} />
          <AdminTable label="Historical attempts" columns={["Observed", "Origin", "Policy version", "Matched rule", "Health result"]}
            loading={history.loading} error={history.error}
            rows={(history.data?.items ?? []).map((attempt) => [
              date(attempt.observedUtc), attempt.policyOrigin || "Unknown", attempt.policyVersion || "Unknown",
              attempt.matchedRuleId || "None",
              attempt.healthCheckId ? (
                <a href={`/health/results?checkId=${encodeURIComponent(attempt.healthCheckId)}`}>View health results</a>
              ) : (
                "Unavailable"
              ),
            ])} />
          {history.pagination}
        </DialogBody>
        <DialogFooter>
          <Button onClick={close}>Close</Button>
          {row.port > 0 && protocols.some((protocol) => protocol.value === row.protocol) && (
              <Button variant="primary" onClick={evaluate}>Review current policy</Button>
            )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function AuditLog() {
  const base = "/api/v1/security/audit";
  const emptyFilter = { actor: "", action: "", resourceType: "", status: "", from: "", to: "" };
  const [filter, setFilter] = useState(emptyFilter);
  const [selection, setSelection] = useState("");
  const page = useAdminPage<Audit>(base, {
    ...filter,
    from: filter.from ? new Date(filter.from).toISOString() : "",
    to: filter.to ? new Date(filter.to).toISOString() : "",
  });
  const detail = useAdminData<Audit>(
    selection ? base + "/" + encodeURIComponent(selection) : "",
  );
  return (
    <div className="admin-stack">
      <div className="admin-filters">
        {(
          [
            ["Actor", "actor"],
            ["Action", "action"],
            ["Entity", "resourceType"],
            ["Result", "status"],
            ["From", "from"],
            ["To", "to"],
          ] as const
        ).map(([label, key]) => (
          <Field
            key={key}
            label={label}
            type={key === "from" || key === "to" ? "datetime-local" : "text"}
            value={filter[key]}
            set={(value) => setFilter({ ...filter, [key]: value })}
          />
        ))}
      </div>
      <AdminTable
        label="Audit log"
        empty={Object.values(filter).some(Boolean) ? (
            <>
              No audit events match these filters.{" "}
              <Button variant="link" onClick={() => setFilter(emptyFilter)}>Clear filters</Button></>
          ) : (
            "No audit events yet."
          )
        }
        columns={["Time", "Actor", "Action", "Entity", "Result", "Details"]}
        error={page.error}
        loading={page.loading}
        rows={(page.data?.items ?? []).map((row) => [
          date(row.timestamp),
          row.actor,
          row.action,
          row.resourceType,
          row.status,
          <Button size="sm" onClick={() => setSelection(row.id)}>
            View
          </Button>,
        ])}
      />
      {page.pagination}
      {selection && (
        <DetailDrawer
          title="Audit event"
          close={() => setSelection("")}
          error={detail.error}
        >
          {detail.data && (
            <>
              <DetailsList
                items={[
                  ["Time", date(detail.data.timestamp)],
                  ["Actor", detail.data.actor],
                  ["Action", detail.data.action],
                  ["Entity", detail.data.resourceId],
                  ["Result", detail.data.status],
                  ["Justification", detail.data.changeDescription],
                  ["Correlation ID", detail.data.metadata?.correlationId],
                ]}
              />
              {detail.data.changes && (
                <pre className="admin-diff">
                  {formatChanges(detail.data.changes)}
                </pre>
              )}
            </>
          )}
        </DetailDrawer>
      )}
    </div>
  );
}

function formatChanges(changes: string) {
  try {
    return JSON.stringify(JSON.parse(changes), null, 2);
  } catch {
    return changes;
  }
}

export function SecurityAdministration({ catalog }: { catalog: PolicyContext;
}) {
  const location = useAdministrationLocation();
  const route = administrationRoute("security", location);
  const leaf = route.id;
  const query = new URLSearchParams(route.path.split("?")[1]);
  const destination = query.get("destination") ?? "";
  const [search, setSearch] = useState(destination);
  useEffect(() => setSearch(destination), [destination]);
  const enforcement = useAdminData<{ policyVersion?: string }>(networkURL + "?pageSize=1");
  const [refresh, setRefresh] = useState(0);
  const configuration = useAdminData<NetworkConfiguration>(leaf === "network-policies" || leaf === "blocked-destinations" ? configURL : "", refresh);
  type Overlay =
    | { kind: "evaluate"; initial?: Connection }
    | { kind: "deployment" | "default" | "networks" }
    | { kind: "rule"; id: string }
    | { kind: "create"; initial: Connection }
    | { kind: "blocked"; row: Blocked; hours: string };
  const [overlay, setOverlay] = useState<Overlay>();
  useEffect(() => setOverlay(undefined), [leaf]);
  const legacy = leaf === "network-policies" && query.get("evaluate") === "1";
  function open(next?: Overlay) {
    if (legacy) {
      query.delete("evaluate");
      replaceAdministrationSearch(query);
    }
    setOverlay(next);
  }
  const evaluate = (initial?: Connection) => open({ kind: "evaluate", initial });
  const showRule = (id: string) => open({ kind: "rule", id });
  const blockedDetails = (row: Blocked, hours: string) => open({ kind: "blocked", row, hours });
  const review = (destination: string) => navigateAdministration("security", destination);
  const state = window.history.state as { initial?: Connection } | null;
  const active = overlay ?? (legacy ? ({ kind: "evaluate", initial: state?.initial } as const)
      : undefined);
  const effective = configuration.data?.deploymentBoundary;
  const enforced = leaf === "network-policies"
    ? Boolean(effective && ["Enforced", "No networks authorized", "Not configured", "Explicitly empty ceiling", "Port restrictions only"].includes(effective.status) && configuration.data?.protectedDestinations === "Enforced")
    : effective ? !["Invalid configuration", "Deployment policy mismatch"].includes(effective.status) : Boolean(enforcement.data?.policyVersion);
  function saved() {
    open();
    setRefresh((value) => value + 1);
  }
  const access = leaf === "users" ? "users" : leaf === "api-tokens" ? "tokens" :
    leaf === "application-keys" ? "keys" : leaf === "sessions" ? "sessions" : undefined;
  return (
    <AdministrationLayout area="security" description={leaf === "network-policies" ? "Manage outbound connectivity and destination authorization." : undefined} status={
      enforced
        ? (
          <StatusIndicator domain="policy" status="enforced" />
        ) : (
          <span className="admin-secondary">{(effective?.status === "Enforced" ? configuration.data?.protectedDestinations : effective?.status) ?? ((leaf === "network-policies" ? configuration.loading : enforcement.loading) ? "Checking policy" : "Policy status unavailable")}</span>
        )
      }
    >
      {access && (
        <SecurityWorkspace key={access} tab={access} environments={catalog.environments} />
      )}
      {leaf === "network-policies" && (
        <NetworkPolicies catalog={catalog} search={search} setSearch={setSearch}
        review={() => review("blocked-destinations")} evaluate={evaluate} configuration={configuration} refresh={refresh}
        showRule={showRule} blockedDetails={blockedDetails}
        viewConfiguration={() => open({ kind: "deployment" })} configurePolicy={() => open({ kind: "default" })} manageNetworks={() => open({ kind: "networks" })} />
      )}
      {leaf === "blocked-destinations" && (
        <BlockedDestinations catalog={catalog} evaluate={evaluate} details={blockedDetails} />
      )}
      {leaf === "credential-management" && <CredentialManagement />}
      {leaf === "audit-log" && <AuditLog />}
      {active?.kind === "evaluate" && (
        <PolicyEvaluatorDialog catalog={catalog} initial={active.initial} onClose={() => open()} actions={{
        deployment: effective ? () => open({ kind: "deployment" }) : undefined,
        networks: configuration.data?.canManageNetworks ? () => open({ kind: "networks" }) : undefined,
        rule: showRule,
        create: (initial) => open({ kind: "create", initial }),
      }} />
      )}
      {active?.kind === "deployment" && effective && (
        <DeploymentNetworkDialog boundary={effective} onClose={() => open()} />
      )}
      {active?.kind === "networks" && configuration.data?.canManageNetworks && <ManagedNetworksDialog configuration={configuration.data} onClose={() => open()} onSaved={saved} />}
      {active?.kind === "default" && configuration.data && (
        <DefaultNetworkPolicyDialog configuration={configuration.data} onClose={() => open()} onSaved={saved} />
      )}
      {active?.kind === "rule" && (
        <NetworkRuleDetails id={active.id} catalog={catalog} close={() => open()} />
      )}
      {active?.kind === "create" && (
        <NetworkRuleDialog mode="create" catalog={catalog} initial={allowDraft(active.initial)} onClose={() => open()} onSaved={saved} />
      )}
      {active?.kind === "blocked" && (
        <BlockedHistoryDialog row={active.row} hours={active.hours} close={() => open()} evaluate={() => evaluate(active.row)} />
      )}
    </AdministrationLayout>
  );
}
