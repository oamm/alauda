import { DateTimePicker } from "./ui/date-time";
import { parseDateTime } from "@internationalized/date";
import { AdministrationLayout, administrationRoute, replaceAdministrationSearch, useAdministrationLocation } from "./AdministrationLayout";
import { createContext, useContext, useEffect, useId, useRef, useState, type ComponentPropsWithRef, type FormEvent, type ReactNode } from "react";
import {
  Check,
  Ban,
  Globe,
  Info,
  Settings2,
  Activity,
  Plus,
  Shield,
  ShieldAlert,
  ShieldCheck,
  ShieldX,
  SlidersHorizontal,
} from "lucide-react";
import * as Popover from "@radix-ui/react-popover";
import { queryHealthChecks, runHealthCheck, type HealthCheckRecord, type HealthResult, restRequest, type Environment, type Service } from "../api";
import { HealthExecutionStatus } from "./HealthDiagnostics";
import { agentsURL } from "./agent-inventory";
import { requestMonitorExecution, type MonitorSynchronization } from "./ExecutionQueue";
import { agentReadinessExplanation } from "./agent-inventory";
import { SecurityWorkspace } from "./SecurityWorkspace";
import { CredentialManagement } from "./CredentialManagement";
import { useCoreBuild } from "./ApplicationBuild";
import { NetworkEvaluationResult, useNetworkEvaluation, type EvaluationContext } from "./NetworkEvaluation";
import { defaultPolicyLabel, DeploymentNetworkDialog, NetworkBoundaryDiagnostics, type NetworkConfiguration } from "./NetworkPolicyConfiguration";
import "./network-security.css";
import {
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
  MultiSelect,
  RadioGroup,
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
  agentId?: string;
  httpPath?: string;
  httpMethod?: string;
};
type RuleDestination = { type: string; value: string; pathPrefix?: string };
type Rule = {
  destinations?: RuleDestination[];
  protocols?: string[];
  environmentIds?: string[];
  executionSources?: string[];
  httpMethods?: string[];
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
  legacyPublicOnly?: boolean;
  version?: number;
  expiresAtUtc?: string;
  updatedBy?: string;
  updatedAtUtc?: string;
};
export type Decision = {
  evaluationMode?: "policy-only" | "validate-destination";
  dnsStatus?: string;
  destinationSecurity?: string;
  resolvedAddress?: string;
  canRunSavedCheck?: boolean;
  assignedAgent?: { id: string; name: string; hostname: string; connectivity: string; readiness: string; reasonCode?: string };
  addresses?: { address: string; decision: string; reasonCode: string; matchedRuleId?: string; matchedRuleName?: string; policyOrigin?: string; setting?: string; message: string }[];
  staticPolicyMatch?: string;
  effectiveAuthorization?: string;
  staticOutcome?: string;
  evaluatedAtUtc?: string;
  hypothetical?: boolean;
  draftMatched?: boolean;
  pendingRuntimeValidations?: string[];
  ruleDiagnostics?: { ruleId: string; ruleName: string; action: string; origin: string; matched: boolean; attributes: { attribute: string; status: string; expected: string; requested: string }[] }[];
  environmentId?: string;
  serviceId?: string;
  evaluationPhase?: string;
  recommendedResolution?: string;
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
  ["nats", "NATS"],
  ["smtp", "SMTP"],
  ["kafka", "Apache Kafka"],
  ["rabbitmq", "RabbitMQ (AMQP)"],
  ["tls", "TLS"],
].map(([value, label]) => ({ value, label }));
const providerProtocol = "secret-provider-https";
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
function connectionFields({ host, port, protocol, environmentId, serviceId, executionSource, agentId, httpPath, httpMethod }: Connection): Connection {
  return { host, port, protocol, environmentId, serviceId, executionSource, agentId: executionSource === "Agent" ? agentId : undefined,
    httpPath: ["http", "https"].includes(protocol) ? httpPath : undefined,
    httpMethod: ["http", "https"].includes(protocol) ? httpMethod : undefined };
}

function ruleConnection(rule: Rule): Connection {
  return {
    host: rule.destinationType === "CIDR" || !rule.destinationType ? "" : rule.destination,
    port: /^\d+$/.test(rule.ports) ? Number(rule.ports) : 0,
    protocol: rule.protocol === "*" ? "" : rule.protocol,
    environmentId: rule.environmentId === "*" ? "" : rule.environmentId,
    serviceId: rule.serviceId === "*" ? "" : rule.serviceId,
    executionSource: rule.executionSource === "*" ? "Core" : rule.executionSource,
  };
}

function allowDraft(input: Connection): Partial<Rule> {
  const rule: Partial<Rule> = {
    action: "Allow", destination: input.host, ports: String(input.port), protocol: input.protocol,
    destinationType: input.host.includes(":") || /^\d+(\.\d+){3}$/.test(input.host) ? "IP" : "Hostname",
    environmentId: input.environmentId, serviceId: input.protocol === providerProtocol ? "*" : (input.serviceId || "*"), executionSource: input.executionSource,
  };
  if (input.executionSource === "Agent" && input.agentId) {
    rule.executionSources = [input.agentId];
    rule.executionSource = "";
  }
  return rule;
}

type EvaluationActions = {
  deployment?: () => void;
  rule?: (id: string) => void;
  create?: (input: Connection) => void;
};

function EvaluationRecommendation({ result, input, actions }: { result: Decision; input: Connection; actions?: EvaluationActions }) {
  if (result.policyOrigin === "Deployment" && actions?.deployment)
    return <Button size="sm" onClick={actions.deployment}>View deployment configuration</Button>;
  if (result.reasonCode === "ExplicitDenyRule" && result.matchedRuleId && result.policyOrigin !== "System" && actions?.rule)
    return <Button size="sm" onClick={() => actions.rule?.(result.matchedRuleId!)}>View matching rule</Button>;
  if (result.reasonCode === "NoMatchingAllowRule" && result.policyOrigin !== "Deployment" && result.policyOrigin !== "System" && input.environmentId !== "*" && (input.protocol === providerProtocol || input.serviceId && input.serviceId !== "*") && actions?.create)
    return <Button size="sm" onClick={() => actions.create?.({...input, host:result.destination.host})}>Create Allow rule</Button>;
  return null;
}

function SavedCheckTest({ id, decision }: { id: string; decision: Decision }) {
  const [working, setWorking] = useState(false);
  const [result, setResult] = useState<HealthResult>();
  const [requestID, setRequestID] = useState("");
  const [error, setError] = useState("");
  const request = useRef<AbortController>();
  useEffect(() => () => request.current?.abort(), []);
  const agent = decision.assignedAgent;
  const assignments = useAdminData<MonitorSynchronization[]>(agent ? agentsURL + "/" + encodeURIComponent(agent.id) + "/monitors" : "");
  const monitor = assignments.data?.find((item) => item.id === id);
  const canRequest = monitor?.status === "Synchronized" && decision.canRunSavedCheck;
  async function run() {
    const controller = new AbortController();
    request.current = controller;
    setWorking(true);
    setResult(undefined);
    setRequestID("");
    setError("");
    try {
      if (agent) {
        if (!canRequest || !monitor) return;
        const job = await requestMonitorExecution(agent.id, monitor, controller.signal);
        if (!controller.signal.aborted) setRequestID(job.id);
        return;
      }
      const observation = await runHealthCheck(id);
      if (!observation.result)
        throw new Error("No health observation was returned.");
      setResult(observation.result);
    } catch (err) {
      if (!controller.signal.aborted) setError(errorText(err));
    } finally {
      if (!controller.signal.aborted) setWorking(false);
    }
  }
  return (
    <section aria-label="Saved check execution">
      <Button size="sm" disabled={working || (agent ? !canRequest : !decision.canRunSavedCheck)} onClick={run}>
        {working ? "Running saved check…" : agent ? "Request execution" : "Run saved health check"}
      </Button>
      {error && <p role="alert">{error}</p>}
      {result && (
        <div role="status">
          <h4>Saved check result</h4>
          <HealthExecutionStatus result={result} />
        </div>
      )}
      {agent && !canRequest && <p>{assignments.error || "Agent execution requires a synchronized monitor and an available Agent."}</p>}
      {requestID && <p role="status">Execution requested. <a href={`/execution-queue?requestId=${encodeURIComponent(requestID)}`}>View request status</a></p>}
    </section>
  );
}

function evaluationContext(
  input: Connection,
  catalog: PolicyContext,
): EvaluationContext {
  return {
    connection: input,
    protocol: valueLabel(input.protocol, [
      ...protocols,
      { value: "dns", label: "DNS question" },
    ]),
    environment:
      input.environmentId === "*"
        ? "Unscoped environment"
        : valueLabel(
            input.environmentId,
            scopes.environments(catalog.environments),
          ),
    service:
      input.protocol === providerProtocol
        ? "Not applicable"
        : !input.serviceId
          ? "No registered service"
        : input.serviceId === "*"
          ? "Unscoped service"
          : valueLabel(input.serviceId, scopes.services(catalog.services)),
  };
}

type ConnectionSet = <K extends keyof Connection>(
  key: K,
  value: Connection[K],
) => void;

function ConnectionFields({
  input,
  set,
  catalog,
  pick,
  standalone = false,
}: {
  input: Connection;
  set: ConnectionSet;
  catalog: PolicyContext;
  pick: Partial<Record<keyof Connection, boolean>>;
  standalone?: boolean;
}) {
  const required = standalone;
  const [chooseAgent, setChooseAgent] = useState(Boolean(input.agentId));
  const agents = useAdminData<{ agents: { id: string; name: string }[] }>(standalone && input.executionSource === "Agent" && chooseAgent ? agentsURL : "");
  return (
    <div className="network-connection-fields">
      {pick.host && (
        <Field
          label="Destination"
          value={input.host}
          set={(value) => set("host", value)}
          required={required}
          maxLength={253}
        />
      )}
      {pick.protocol && (
        <Choice
          label="Protocol"
          value={input.protocol}
          choices={
            standalone
              ? [...protocols, { value: "dns", label: "DNS question" }]
              : protocols
          }
          set={(value) => set("protocol", value)}
          placeholder="Select protocol"
          required={required}
        />
      )}
      {pick.port && input.protocol !== "dns" && (
        <Field
          label="Port"
          value={input.port || ""}
          set={(value) => set("port", Number(value))}
          type="number"
          required={required}
        />
      )}
      {pick.environmentId && (
        <Choice
          label="Environment"
          value={input.environmentId}
          choices={[
            ...scopes.environments(catalog.environments),
            ...(standalone ? [all("Unscoped environment")] : []),
          ]}
          set={(value) => set("environmentId", value)}
          placeholder="Select environment"
          required={required}
        />
      )}
      {pick.executionSource && (
        <Choice
          label="Execution source"
          value={input.executionSource}
          choices={
            ["tcp", "tls", "http", "https"].includes(input.protocol) || standalone && input.executionSource === "Agent"
              ? options("Core", "Agent")
              : core
          }
          set={(value) => set("executionSource", value)}
          required={required}
        />
      )}
      {standalone && input.executionSource === "Agent" && !chooseAgent && (
        <Button size="sm" type="button" onClick={() => setChooseAgent(true)}>Choose a specific agent</Button>
      )}
      {standalone && input.executionSource === "Agent" && chooseAgent && (
        <Choice label="Agent" value={input.agentId ?? ""} set={(value) => set("agentId", value || undefined)}
          placeholder="Any agent" choices={(agents.data?.agents ?? []).map(({id, name}) => ({value: id, label: name}))} />
      )}
      {standalone && ["http", "https"].includes(input.protocol) && <>
        <Field label="HTTP path" value={input.httpPath ?? ""} set={(value) => set("httpPath", value || undefined)} maxLength={512} />
        <Choice label="HTTP method" value={input.httpMethod ?? ""} choices={options("GET", "HEAD")}
          placeholder="Select method" set={(value) => set("httpMethod", value || undefined)} />
      </>}
      {pick.serviceId && input.protocol !== providerProtocol && (
        <Choice
          label="Service"
          value={input.serviceId}
          choices={[
            ...scopes.services(catalog.services),
            ...(standalone ? [all("Unscoped service")] : []),
          ]}
          set={(value) => set("serviceId", value)}
          placeholder="Select service"
          required={required}
        />
      )}
    </div>
  );
}


function savedConnection(result: Decision): Connection {
  return connectionFields({
    ...result.destination,
    environmentId: result.environmentId ?? "",
    serviceId: result.serviceId ?? "",
    executionSource: result.executionSource,
  });
}

function SavedConnectionFields({
  result,
  catalog,
}: {
  result: Decision;
  catalog: PolicyContext;
}) {
  const input = savedConnection(result);
  const context = evaluationContext(input, catalog);
  return (
    <div className="network-connection-fields">
      {(
        [
          ["Destination", input.host],
          ["Protocol", context.protocol],
          ["Port", input.port || "System resolver"],
          ["Environment", context.environment],
          ["Execution source", input.executionSource],
          ...(result.assignedAgent ? [
            ["Assigned Agent", result.assignedAgent.name],
            ["Agent connectivity", result.assignedAgent.connectivity],
            ["Agent readiness", result.assignedAgent.readiness],
          ] as const : []),
          ["Service", context.service],
        ] as const
      ).map(([label, value]) => (
        <FormField key={label} label={label}>
          <Input value={value} readOnly />
        </FormField>
      ))}
      {result.assignedAgent && <small>{agentReadinessExplanation({ ...result.assignedAgent, readinessReason: result.assignedAgent.reasonCode })}</small>}
    </div>
  );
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
  const [source, setSource] = useState("manual");
  const [preferredMode, setPreferredMode] = useState("validate-destination");
  const [search, setSearch] = useState("");
  const [checks, setChecks] = useState<HealthCheckRecord[]>([]);
  const [catalogError, setCatalogError] = useState("");
  const [saved, setSaved] = useState<HealthCheckRecord>();
  const [selection, setSelection] = useState<{
    id: string;
    result?: Decision;
    error?: string;
  }>();
  const savedId = saved?.id;
  const savedView = source === "saved";
  const currentSelection = selection?.id === savedId ? selection : undefined;
  const savedResult = currentSelection?.result;
  const scope = savedView ? savedResult && savedConnection(savedResult) : input;
  const supportsValidation =
    !!scope &&
    scope.executionSource === "Core" &&
    scope.protocol !== "dns" &&
    scope.protocol !== providerProtocol;
  const unsupportedAgent = !savedView && scope?.executionSource === "Agent" && !["dns", "tcp", "tls", "http", "https"].includes(scope.protocol);
  const mode = supportsValidation ? preferredMode : "policy-only";
  const key = JSON.stringify({
    source,
    scope,
    savedId: savedView ? savedId : undefined,
    mode,
  });
  const evaluation = useNetworkEvaluation(key, useCoreBuild());

  useEffect(() => {
    if (!savedView) return;
    const controller = new AbortController();
    const timer = window.setTimeout(
      () => {
        setCatalogError("");
        void queryHealthChecks(
          new URLSearchParams({ pageSize: "100", search: search.trim() }),
          controller.signal,
        ).then(
          (value) => {
            if (!controller.signal.aborted) setChecks(value.items);
          },
          (error) => {
            if (!controller.signal.aborted) setCatalogError(errorText(error));
          },
        );
      },
      search ? 180 : 0,
    );
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [savedView, search]);

  useEffect(() => {
    if (!savedView || !savedId) return;
    const controller = new AbortController();
    setSelection(undefined);
    // This request reads the authoritative saved context through policy-only
    // evaluation. An administrator must explicitly start destination validation.
    void send<Decision>(
      networkURL + "/evaluate",
      "POST",
      { healthCheckId: savedId },
      controller.signal,
    ).then(
      (result) => {
        if (!controller.signal.aborted) setSelection({ id: savedId, result });
      },
      (error) => {
        if (!controller.signal.aborted)
          setSelection({ id: savedId, error: errorText(error) });
      },
    );
    return () => controller.abort();
  }, [savedView, savedId]);

  const set: ConnectionSet = (field, value) => {
    setInput((current) => ({
      ...current,
      [field]: value,
      ...(field === "protocol" && value === "dns"
        ? { port: 0 }
        : {}),
      ...(field === "protocol" && value === providerProtocol
        ? { serviceId: "" }
        : {}),
    }));
  };

  const evidence = evaluation.evidence;
  const listedChecks =
    saved && !checks.some((check) => check.id === saved.id)
      ? [saved, ...checks]
      : checks;
  const evaluate = (event: FormEvent) => {
    event.preventDefault();
    if (unsupportedAgent) return;
    if (savedView) {
      if (!savedId || !savedResult) return;
      void evaluation.evaluate(
        {
          healthCheckId: savedId,
          ...(mode === "validate-destination" ? { mode } : {}),
        },
        (result) => ({
          ...evaluationContext(savedConnection(result), catalog),
          savedCheckId: savedId,
        }),
      );
    } else {
      void evaluation.evaluate(
        {
          ...connectionFields(input),
          ...(mode === "validate-destination" ? { mode } : {}),
        },
        evaluationContext(input, catalog),
      );
    }
  };
  return (
    <div className="network-utility">
      <form
        aria-label="Connection configuration"
        aria-busy={evaluation.working}
        onSubmit={evaluate}
      >
        <RadioGroup
          aria-label="Connection source"
          value={source}
          onValueChange={setSource}
          options={[
            { value: "manual", label: "Manual configuration" },
            { value: "saved", label: "Saved health check" },
          ]}
        />
        {savedView ? (
          <>
            <div className="network-saved-picker">
              <Field
                label="Find health checks"
                value={search}
                set={setSearch}
                maxLength={128}
              />
              <Choice
                label="Saved health check"
                value={savedId || ""}
                choices={listedChecks.map((check) => ({
                  value: check.id,
                  label: [check.name, check.environment, check.service]
                    .filter(Boolean)
                    .join(" · "),
                }))}
                placeholder="Select a saved check"
                set={(id) =>
                  setSaved(listedChecks.find((check) => check.id === id))
                }
              />
            </div>
            {(catalogError || currentSelection?.error) && (
              <p role="alert">{catalogError || currentSelection?.error}</p>
            )}
            {savedResult ? (
              <SavedConnectionFields result={savedResult} catalog={catalog} />
            ) : (
              savedId &&
              !currentSelection?.error && (
                <p role="status">Loading saved connection…</p>
              )
            )}
          </>
        ) : (
          <ConnectionFields
            input={input}
            set={set}
            catalog={catalog}
            standalone
            pick={{
              host: true,
              port: true,
              protocol: true,
              environmentId: true,
              serviceId: true,
              executionSource: true,
            }}
          />
        )}
        <div className="network-utility-submit">
          <div>
            <RadioGroup
              aria-label="Evaluation mode"
              value={mode}
              onValueChange={setPreferredMode}
              options={[
                { value: "policy-only", label: "Policy only" },
                {
                  value: "validate-destination",
                  label: "Validate destination",
                  disabled: !supportsValidation,
                },
              ]}
            />
            <small className="admin-secondary">
              {unsupportedAgent
                ? "Select DNS, TCP, TLS, HTTP or HTTPS for Agent evaluation, or explicitly choose Core for this protocol."
                : mode === "validate-destination"
                ? "Resolve DNS and validate destination addresses without connecting to the service."
                : scope && !supportsValidation
                  ? scope.executionSource === "Agent"
                    ? "Policy evaluation runs in Core. Use an Agent destination test for an environment-scoped target or select a saved check for service scope."
                    : "This execution context supports Policy only. No DNS lookup will be performed."
                  : "Evaluate configured rules without DNS resolution."}
            </small>
          </div>
          <Button
            type="submit"
            variant="primary"
            disabled={evaluation.working || !scope || unsupportedAgent}
          >
            <Activity size={16} aria-hidden="true" />
            {evaluation.working ? "Evaluating…" : "Evaluate"}
          </Button>
        </div>
      </form>
      <section
        className="network-utility-result"
        aria-label="Evaluation result"
      >
        {evaluation.error && (
          <Alert tone="danger" title="Evaluation failed">
            {evaluation.error}
          </Alert>
        )}
        {evidence ? (
          <NetworkEvaluationResult key={evidence.timestamp} evidence={evidence}>
            <EvaluationRecommendation
              result={evidence.result}
              input={evidence.context.connection}
              actions={actions}
            />
          </NetworkEvaluationResult>
        ) : (
          !evaluation.error && (
            <div
              className="network-evaluation-empty network-utility-ready"
              aria-live="polite"
            >
              <strong>
                {evaluation.working
                  ? "Evaluation running"
                  : "Ready to evaluate"}
              </strong>
              <span>
                {evaluation.working
                  ? "Inspecting the selected connection."
                  : "Configure a connection to inspect its outbound authorization."}
              </span>
            </div>
          )
        )}
      </section>
      {!savedView && scope?.executionSource === "Agent" && !unsupportedAgent && <p>Use a synchronized health check to request Agent execution. Static policy evaluation remains available here.</p>}
      {savedView && savedId && savedResult && (savedResult.canRunSavedCheck || savedResult.assignedAgent) && (
        <SavedCheckTest key={savedId} id={savedId} decision={savedResult} />
      )}
    </div>
  );
}

export function PolicyEvaluatorDialog({
  catalog,
  initial,
  actions,
  onClose,
}: {
  catalog: PolicyContext;
  initial?: Connection;
  actions?: EvaluationActions;
  onClose: () => void;
}) {
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        size="lg"
        className="network-evaluator-dialog"
        dismissDirty={false}
      >
        <DialogHeader>
          <div className="network-evaluator-heading">
            <span>
              <Activity size={19} aria-hidden="true" />
            </span>
            <div>
              <DialogTitle>Network policy evaluator</DialogTitle>
              <DialogDescription>
                Inspect outbound authorization and validate destination
                security.
              </DialogDescription>
            </div>
          </div>
        </DialogHeader>
        <DialogBody>
          <PolicyEvaluator
            catalog={catalog}
            initial={initial}
            actions={actions}
          />
        </DialogBody>
        <DialogFooter>
          <Button onClick={onClose}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ruleScopeLabel(rule: Rule, catalog: PolicyContext) {
  const environment =
    rule.environmentIds?.length
      ? rule.environmentIds.map((id) => id === "*" ? "all environments" : valueLabel(id, scopes.environments(catalog.environments))).join(", ")
      : rule.environmentId === "*"
      ? "all environments"
      : valueLabel(
          rule.environmentId,
          scopes.environments(catalog.environments),
          "the selected environment",
        );
  if (rule.protocol === providerProtocol && rule.serviceId === "*")
    return "Secret provider connections in " + environment;
  if (rule.serviceId === "*") return "All services in " + environment;
  return (
    valueLabel(
      rule.serviceId,
      scopes.services(catalog.services),
      "Selected service",
    ) +
    " in " +
    environment
  );
}

function ruleSourceLabel(rule: Rule, agents: { id: string; name: string }[] = []) {
  if (rule.executionSources?.length)
    return rule.executionSources.map((source) => source === "Core" ? "Core health checks" : source === "Agent" ? "All agents" :
      agents.find(({ id }) => id === source)?.name ?? source).join(", ");
  if (rule.executionSource === "Core")
    return rule.protocol === providerProtocol
      ? "Alauda Core"
      : "Core health checks";
  if (rule.executionSource === "Agent") return "Agent health checks";
  if (rule.executionSource === "*")
    return rule.action === "Deny"
      ? "Core and Agents"
      : "Core (legacy wildcard)";
  return "Select execution source";
}

function ruleDestinationLabel(rule: Rule) {
  if (rule.destinations?.length)
    return rule.destinations.map(({ value, pathPrefix }) => value + (pathPrefix || "")).join(", ") + " · ports " + rule.ports;
  if (!rule.ports) return rule.destination;
  if (/^\d+$/.test(rule.ports) && rule.destinationType !== "CIDR") {
    return target(rule.destination, Number(rule.ports));
  }
  return rule.destination + " · ports " + rule.ports;
}

function draftConnection(rule: Rule, example: Connection) {
  const pick = {
    host: rule.destinationType === "CIDR",
    port: !/^\s*[1-9]\d{0,4}\s*$/.test(rule.ports),
    protocol: rule.protocol === "*",
    environmentId: rule.environmentId === "*",
    serviceId: rule.serviceId === "*",
    executionSource: rule.executionSource === "*",
  };
  const input: Connection = {
    host: (pick.host ? example.host : rule.destination).trim(),
    port: pick.port ? example.port : Number(rule.ports),
    protocol: pick.protocol ? example.protocol : rule.protocol,
    environmentId: pick.environmentId
      ? example.environmentId
      : rule.environmentId,
    serviceId: pick.serviceId ? example.serviceId : rule.serviceId,
    executionSource: pick.executionSource
      ? example.executionSource
      : rule.executionSource,
  };
  if (input.protocol === providerProtocol) {
    input.serviceId = "";
    if (pick.executionSource) input.executionSource = "Core";
  }
  return { input, pick };
}

function DraftPolicyEvaluation({
  rule,
  catalog,
  existingId,
}: {
  rule: Rule;
  catalog: PolicyContext;
  existingId?: string;
}) {
  const [example, setExample] = useState<Connection>(emptyConnection);
  const { input, pick } = draftConnection(rule, example);
  const key = JSON.stringify({ rule, input });
  const evaluation = useNetworkEvaluation(key, useCoreBuild());
  const ready = Boolean(
    rule.name.trim() &&
    rule.destination.trim() &&
    rule.ports.trim() &&
    rule.protocol &&
    rule.environmentId &&
    rule.serviceId &&
    rule.executionSource,
  );
  const complete = Boolean(
    input.host.trim() &&
    input.port &&
    input.protocol &&
    input.environmentId &&
    input.executionSource &&
    (input.protocol === providerProtocol || input.serviceId),
  );
  const exampleFields = Object.entries(pick).filter(
    ([field, needed]) =>
      needed &&
      (input.protocol !== providerProtocol ||
        (field !== "serviceId" && field !== "executionSource")),
  );
  const evidence = evaluation.evidence;
  const set: ConnectionSet = (field, value) =>
    setExample((current) => ({
      ...current,
      [field]: value,
      ...(field === "protocol" &&
      value !== "tcp" &&
      value !== "tls" &&
      current.executionSource === "Agent"
        ? { executionSource: "Core" }
        : {}),
    }));

  function evaluate() {
    void evaluation.evaluate(
      { ...input, candidateRule: rule, replaceRuleId: existingId },
      {
        ...evaluationContext(input, catalog),
        draft: {
          name: rule.name,
          action: rule.action,
          enabled: rule.enabled,
          scope: ruleScopeLabel(rule, catalog),
          destination: ruleDestinationLabel(rule),
          protocol: rule.protocol,
          source: ruleSourceLabel(rule),
          expiresAt: rule.expiresAtUtc,
          revision: existingId ? rule.version : undefined,
          retainedPublicScope:
            !!existingId &&
            rule.legacyPublicOnly &&
            rule.destinationType === "Hostname",
        },
      },
    );
  }

  return (
    <section
      className="network-inline-evaluation"
      aria-label="Evaluate this policy"
    >
      <div className="network-evaluation-heading">
        <Activity size={18} aria-hidden="true" />
        <div>
          <h3>Evaluate this policy</h3>
          <p>Evaluate the current rule against effective network policies.</p>
        </div>
        <Button
          type="button"
          variant="primary"
          size="sm"
          disabled={!ready || !complete || evaluation.working}
          aria-busy={evaluation.working}
          onClick={evaluate}
        >
          {evaluation.working ? "Evaluating…" : "Evaluate"}
        </Button>
      </div>
      {ready && exampleFields.length > 0 && (
        <fieldset
          className="network-example"
          data-single={exampleFields.length === 1}
        >
          <legend>Representative connection</legend>
          <div>
            <p>The result applies to the selected connection.</p>
            <ConnectionFields
              input={input}
              set={set}
              catalog={catalog}
              pick={pick}
            />
          </div>
        </fieldset>
      )}
      {evaluation.error && (
        <Alert tone="danger" title="Evaluation failed">
          {evaluation.error}
        </Alert>
      )}
      {evidence ? (
        <NetworkEvaluationResult key={evidence.timestamp} evidence={evidence} />
      ) : (
        !evaluation.error && (
          <p className="network-evaluation-empty" aria-live="polite">
            {evaluation.working
              ? "Evaluating the draft…"
              : "Evaluate the current configuration to inspect its authorization outcome."}
          </p>
        )
      )}
    </section>
  );
}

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
  const [rule, setRule] = useState<Rule>(() => toEditorRule({
    ...initialRule,
    ...initial,
    serviceId: initial.serviceId || "*",
    justification: initial.justification || "",
    ...(mode === "duplicate"
      ? { id: undefined, version: undefined, legacyPublicOnly: undefined }
      : {}),
  }));
  const [expiry, setExpiry] = useState(() =>
    rule.expiresAtUtc
      ? parseDateTime(new Date(rule.expiresAtUtc).toISOString().slice(0, 23))
      : null,
  );
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [validation, setValidation] = useState<Record<string, string>>({});
  const [preview, setPreview] = useState<{
    key: string;
    warnings: string[];
    error?: string;
  }>();
  const formId = useId();
  const formRef = useRef<HTMLFormElement>(null);
  const priorHealthScope = useRef<{
    serviceId: string;
    executionSource: string;
  }>();
  const deleting = mode === "delete";
  const editing = mode === "edit";
  const structured = rule.destinations !== undefined;
  const choiceAgents = useAdminData<{ agents: { id: string; name: string }[] }>(structured && !deleting ? agentsURL : "");
  const provider = rule.protocol === providerProtocol;
  const title = deleting
    ? "Delete network policy"
    : editing
      ? "Edit network policy"
      : "Create network policy";
  const configured: Rule = {
    ...rule,
    expiresAtUtc: expiry
      ? new Date(expiry.toString() + "Z").toISOString()
      : undefined,
  };
  const proposed = JSON.stringify(configured);
  const ready = !!(
    rule.name.trim() &&
    (structured ? rule.destinations?.length && rule.destinations.every(({ value }) => value.trim()) : rule.destination.trim()) &&
    rule.ports.trim() &&
    (structured ? rule.protocols?.length : rule.protocol) &&
    (structured ? rule.environmentIds?.length : rule.environmentId) &&
    rule.serviceId &&
    (structured ? rule.executionSources?.length : rule.executionSource)
  );

  useEffect(() => {
    if (deleting || !ready) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void send<{ warnings: string[] }>(
        networkURL + "/preview",
        "POST",
        JSON.parse(proposed),
        controller.signal,
      ).then(
        (value) => {
          if (!controller.signal.aborted)
            setPreview({
              key: proposed,
              warnings: value.warnings.filter(
                (warning) =>
                  ![
                    "This rule covers all environments.",
                    "This rule covers all execution sources.",
                  ].includes(warning),
              ),
            });
        },
        (problem) => {
          if (!controller.signal.aborted)
            setPreview({
              key: proposed,
              warnings: [],
              error: errorText(problem),
            });
        },
      );
    }, 800);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [deleting, ready, proposed]);

  function set<K extends keyof Rule>(key: K, value: Rule[K]) {
    setRule((current) => ({ ...current, [key]: value }));
    setDirty(true);
    setError("");
  }

  function chooseProtocol(protocol: string) {
    if (protocol === rule.protocol) return;
    if (protocol === providerProtocol) {
      priorHealthScope.current = {
        serviceId: rule.serviceId,
        executionSource: rule.executionSource,
      };
    }
    const restored =
      rule.protocol === providerProtocol ? priorHealthScope.current : undefined;
    const source =
      protocol === providerProtocol
        ? "Core"
        : (restored?.executionSource ?? (provider ? "" : rule.executionSource));
    setRule((current) => ({
      ...current,
      protocol,
      serviceId:
        protocol === providerProtocol
          ? "*"
          : (restored?.serviceId ?? current.serviceId),
      executionSource:
        source === "Agent" && !["tcp", "tls", "http", "https"].includes(protocol) ? "" : source,
    }));
    setDirty(true);
    setError("");
  }

  function useMultipleScopes() {
    setRule((current) => toEditorRule(current, true));
    setDirty(true);
  }

  function editDestination(index: number, next: RuleDestination) {
    set("destinations", rule.destinations?.map((item, at) => at === index ? next : item));
  }

  function validateFields(form: HTMLFormElement) {
    const fields = Array.from(
      form.querySelectorAll<
        HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement
      >("input, select, textarea"),
    );
    const invalid = fields.filter((field) => !field.validity.valid);
    setValidation(
      Object.fromEntries(
        invalid.map((field) => [
          field.labels?.[0]?.querySelector("span")?.textContent?.trim() ??
            "Configuration",
          field.validationMessage,
        ]),
      ),
    );
    return invalid;
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    event.stopPropagation();
    if (saving) return;
    if (!deleting && !ready) {
      setError("Provide a destination, protocol, environment, and execution source.");
      return;
    }
    setSaving(true);
    setError("");
    setValidation({});
    try {
      const method = deleting ? "DELETE" : editing ? "PUT" : "POST";
      const path =
        method === "POST"
          ? networkURL
          : networkURL + "/" + encodeURIComponent(rule.id!);
      onSaved(await send<Rule>(path, method, configured));
    } catch (problem) {
      setError(errorText(problem));
    } finally {
      setSaving(false);
    }
  }

  const environments = [
    all("All environments"),
    ...scopes.environments(catalog.environments),
  ];
  const services = [all("All services"), ...scopes.services(catalog.services)];
  const sources = provider
    ? [
        { value: "Core", label: "Alauda Core" },
        ...(rule.executionSource === "*" ? [all("Legacy wildcard")] : []),
      ]
    : [
        { value: "Core", label: "Core health checks" },
        ...(["tcp", "tls", "http", "https"].includes(rule.protocol)
          ? [{ value: "Agent", label: "Agent health checks" }]
          : []),
        ...(rule.action === "Deny"
          ? [all("Core and Agents")]
          : rule.executionSource === "*"
            ? [all("Core (legacy wildcard)")]
            : []),
      ];
  const ruleProtocols = [...protocols, all("All connection protocols")];
  const destinationTypes = [
    { value: "Hostname", label: "Hostname" },
    { value: "IP", label: "IP address" },
    { value: "CIDR", label: "CIDR" },
  ];
  const extendedDestinationTypes = [...destinationTypes, { value: "Wildcard", label: "Wildcard domain" }, { value: "URL", label: "Exact URL" }];
  const structuredHTTP = !!rule.protocols?.length && rule.protocols.every((value) => value === "http" || value === "https");
  const publicScope =
    editing && rule.legacyPublicOnly && rule.destinationType === "Hostname";
  const currentPreview = preview?.key === proposed ? preview : undefined;
  const destination = rule.destination || structured
    ? ruleDestinationLabel(rule)
    : "Select destination";
  const protocol = structured ? (rule.protocols ?? []).map((value) => valueLabel(value, ruleProtocols)).join(", ") : valueLabel(
    rule.protocol,
    ruleProtocols,
    "Selected protocol",
  );
  const expiryText = expiry ? expiry.toString().replace("T", " ") + " UTC" : "";
  const expired = configured.expiresAtUtc
    ? Date.parse(configured.expiresAtUtc) <= Date.now()
    : false;
  const justification = (
    <FormField label="Justification" error={validation.Justification}>
      <Textarea
        value={rule.justification}
        placeholder="Optional"
        maxLength={1000}
        onChange={(event) => set("justification", event.target.value)}
      />
      {!deleting && (
        <small className="network-justification-count">
          {rule.justification.length} / 1000
        </small>
      )}
    </FormField>
  );
  const formProps = {
    id: formId,
    ref: formRef,
    "data-validation-feedback": "custom",
    onSubmit: submit,
    onInvalidCapture: (event) => {
      event.preventDefault();
      const fields = validateFields(event.currentTarget);
      if (event.target === fields[0]) {
        fields[0]?.focus();
        fields[0]?.scrollIntoView?.({ block: "nearest" });
      }
    },
    onChangeCapture: () => {
      if (!Object.keys(validation).length) return;
      window.requestAnimationFrame(() => {
        if (formRef.current) validateFields(formRef.current);
      });
    },
  } satisfies ComponentPropsWithRef<"form"> & {
    "data-validation-feedback": string;
  };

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
        <div className="admin-editor-form">
          {deleting ? (
            <DialogBody>
              <form {...formProps} className="admin-stack">
                <p>Remove this rule from the effective policy?</p>
                {error && (
                  <Alert tone="danger" title="Network rule operation failed">
                    {error}
                  </Alert>
                )}
                {justification}
              </form>
            </DialogBody>
          ) : (
            <DialogBody className="network-rule-content">
              {error && (
                <Alert tone="danger" title="Network rule operation failed">
                  {error}
                </Alert>
              )}
              <div className="network-rule-layout">
                <form {...formProps} className="network-rule-configuration">
                  <section className="network-rule-section">
                    <h3>
                      <Settings2 size={16} aria-hidden="true" />
                      General configuration
                    </h3>
                    <div className="network-rule-fields">
                      <div className="network-rule-wide">
                        <Field
                          label="Rule name"
                          value={rule.name}
                          set={(value) => set("name", value)}
                          required
                          maxLength={120}
                          error={validation["Rule name"]}
                        />
                      </div>
                      <fieldset className="network-rule-action network-rule-wide">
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
                                <Icon size={16} aria-hidden="true" />
                                {value}
                              </label>
                            );
                          })}
                        </div>
                      </fieldset>
                    </div>
                  </section>
                  <section className="network-rule-section">
                    <h3>
                      <Globe size={16} aria-hidden="true" />
                      Destination
                    </h3>
                    {!structured && !provider && (
                      <Button type="button" size="sm" onClick={useMultipleScopes}>Multiple destinations and scopes</Button>
                    )}
                    {structured && (
                      <div className="network-rule-fields">
                        {rule.destinations?.map((item, index) => (
                          <fieldset className="network-rule-fields network-rule-wide network-rule-destination" key={index}>
                            <legend>Destination {index + 1}</legend>
                            <Choice label="Destination type" value={item.type} choices={extendedDestinationTypes}
                              set={(type) => editDestination(index, { ...item, type, pathPrefix: undefined })} required />
                            <Field label="Destination address" value={item.value} set={(value) => editDestination(index, { ...item, value })} maxLength={1024} required />
                            {structuredHTTP && (item.type === "Hostname" || item.type === "Wildcard") && (
                              <Field label="Path prefix" value={item.pathPrefix ?? ""} placeholder="/health/"
                                set={(pathPrefix) => editDestination(index, { ...item, pathPrefix })} maxLength={512} />
                            )}
                            <Button className="network-remove-destination" type="button" size="sm" disabled={rule.destinations?.length === 1}
                              onClick={() => set("destinations", rule.destinations?.filter((_, at) => at !== index))}>Remove destination {index + 1}</Button>
                          </fieldset>
                        ))}
                        <Button type="button" size="sm" disabled={(rule.destinations?.length ?? 0) >= 32}
                          onClick={() => set("destinations", [...(rule.destinations ?? []), { type: "Hostname", value: "" }])}>Add destination</Button>
                        <FormField label="Protocols">
                          <MultiSelect options={ruleProtocols.filter(({ value }) => value !== providerProtocol)}
                            value={rule.protocols ?? []} onValueChange={(value) => set("protocols", value)} />
                        </FormField>
                        {structuredHTTP && <FormField label="HTTP methods">
                          <MultiSelect options={options("GET", "HEAD")} value={rule.httpMethods ?? []}
                            onValueChange={(value) => set("httpMethods", value)} placeholder="All supported methods" />
                        </FormField>}
                      </div>
                    )}
                    <div className="network-rule-fields">
                      {!structured && <>
                      <Choice
                        label="Destination type"
                        value={rule.destinationType}
                        choices={destinationTypes}
                        set={(value) => set("destinationType", value)}
                        required
                        error={validation["Destination type"]}
                      />
                      <Choice
                        label="Protocol"
                        value={rule.protocol}
                        choices={ruleProtocols}
                        set={chooseProtocol}
                        required
                        placeholder="Select protocol"
                        error={validation.Protocol}
                      />
                      <Field
                        label="Address"
                        value={rule.destination}
                        set={(value) => set("destination", value)}
                        required
                        maxLength={253}
                        error={validation.Address}
                      />
                      </>}
                      <Field
                        label="Ports"
                        value={rule.ports}
                        set={(value) => set("ports", value)}
                        required
                        placeholder={provider ? "443" : "5432, 8000-8010"}
                        error={validation.Ports}
                      />
                      {provider && (
                        <p className="network-rule-context network-rule-wide">
                          <Info size={15} aria-hidden="true" />
                          Provider access requires an exact hostname or IP, one
                          port and Core execution.
                        </p>
                      )}
                      {rule.protocol === "*" && rule.action === "Allow" && (
                        <p className="network-rule-context network-rule-wide">
                          <Info size={15} aria-hidden="true" />
                          Secret provider access requires a dedicated Secret
                          provider HTTPS rule.
                        </p>
                      )}
                    </div>
                  </section>
                  <section className="network-rule-section">
                    <h3>
                      <Shield size={16} aria-hidden="true" />
                      Scope and execution
                    </h3>
                    <div className="network-rule-fields">
                      {structured ? <>
                        <FormField label="Environments">
                          <MultiSelect options={environments} value={rule.environmentIds ?? []}
                            onValueChange={(value) => set("environmentIds", value)} />
                        </FormField>
                        <FormField label="Execution sources">
                          <MultiSelect options={[
                            { value: "Core", label: "Alauda Core" },
                            { value: "Agent", label: "All agents" },
                            ...(choiceAgents.data?.agents ?? []).map(({ id, name }) => ({ value: id, label: name })),
                          ]} value={rule.executionSources ?? []} onValueChange={(value) => set("executionSources", value)} />
                        </FormField>
                      </> : <>
                      <Choice
                        label="Environment"
                        value={rule.environmentId}
                        choices={environments}
                        set={(value) => set("environmentId", value)}
                        required
                        placeholder="Select environment"
                        error={validation.Environment}
                      />
                      <Choice
                        label="Execution source"
                        value={rule.executionSource}
                        choices={sources}
                        set={(value) => set("executionSource", value)}
                        required
                        placeholder="Select executor"
                        error={validation["Execution source"]}
                      />
                      </>}
                      {(!provider || rule.serviceId !== "*") && (
                        <div className="network-rule-wide">
                          <Choice
                            label="Service scope"
                            value={rule.serviceId}
                            choices={services}
                            set={(value) => set("serviceId", value)}
                            required
                            error={validation["Service scope"]}
                          />
                        </div>
                      )}
                    </div>
                  </section>
                  <section className="network-rule-section">
                    <h3>
                      <SlidersHorizontal size={16} aria-hidden="true" />
                      Additional settings
                    </h3>
                    <div className="network-rule-fields">
                      <div className="network-expiration network-rule-wide">
                        <DateTimePicker
                          label="Expiration (UTC)"
                          value={expiry}
                          onChange={(value) => {
                            setExpiry(value);
                            setDirty(true);
                            setError("");
                          }}
                          validationBehavior="native"
                        />
                        <div className="network-expiration-actions">
                          {expiry ? (
                            <Button
                              type="button"
                              size="sm"
                              onClick={() => {
                                setExpiry(null);
                                setDirty(true);
                              }}
                            >
                              Clear expiration
                            </Button>
                          ) : (
                            <small className="admin-secondary">
                              No expiration
                            </small>
                          )}
                        </div>
                      </div>
                      <div className="network-rule-wide">{justification}</div>
                    </div>
                  </section>
                </form>
                <aside
                  className="network-rule-sidebar"
                  aria-label="Policy preview and evaluation"
                >
                  <section
                    className="network-rule-preview"
                    aria-label="Policy preview"
                  >
                    <h3>Policy preview</h3>
                    <p>
                      {!rule.enabled
                        ? "This rule is disabled."
                        : expired
                          ? "This rule has expired."
                          : ready
                            ? (rule.action === "Allow" ? "Allow " : "Deny ") +
                              protocol +
                              " connections to " +
                              destination +
                              " for " +
                              ruleScopeLabel(rule, catalog).replace(
                                /^All services/,
                                "all services",
                              ) +
                              " using " +
                              ruleSourceLabel(rule, choiceAgents.data?.agents) +
                              "."
                            : "Complete the destination and scope to preview this rule."}
                    </p>
                    <DetailsList
                      items={[
                        ["Action", <State value={rule.action} />],
                        ["Service scope", ruleScopeLabel(rule, catalog)],
                        ["Destination", destination],
                        ["Execution source", ruleSourceLabel(rule, choiceAgents.data?.agents)],
                        ...(expiryText
                          ? [["Expiration", expiryText] as [string, ReactNode]]
                          : []),
                        ...(publicScope
                          ? [
                              [
                                "Migration note",
                                "This migrated rule retains its public address scope.",
                              ] as [string, ReactNode],
                            ]
                          : []),
                      ]}
                    />
                    {currentPreview?.error && !error && (
                      <p className="network-preview-warning" role="status">
                        {currentPreview.error}
                      </p>
                    )}
                    {!!currentPreview?.warnings.length && (
                      <ul className="network-preview-warning">
                        {currentPreview.warnings.map((warning) => (
                          <li key={warning}>{warning}</li>
                        ))}
                      </ul>
                    )}
                  </section>
                  {!structured && <DraftPolicyEvaluation
                    rule={configured}
                    catalog={catalog}
                    existingId={editing ? rule.id : undefined}
                  />}
                </aside>
              </div>
            </DialogBody>
          )}
          <DialogFooter>
            <span className="network-audit-label">
              <ShieldCheck size={16} aria-hidden="true" />
              Changes are audited
            </span>
            <div className="admin-actions">
              <DialogCancel type="button" onClick={onClose}>
                Cancel
              </DialogCancel>
              <Button
                type="submit"
                form={formId}
                variant={deleting ? "danger" : "primary"}
                disabled={saving}
                aria-busy={saving}
              >
                {saving
                  ? "Saving…"
                  : deleting
                    ? "Delete rule"
                    : editing
                      ? "Save changes"
                      : "Create rule"}
              </Button>
            </div>
          </DialogFooter>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function toEditorRule(rule: Rule, structured = false): Rule {
  if (!structured && !rule.destinations && !rule.protocols && !rule.environmentIds && !rule.executionSources && !rule.httpMethods) return rule;
  return {
    ...rule,
    destinations: rule.destinations ?? [{ type: rule.destinationType, value: rule.destination }],
    protocols: rule.protocols ?? (rule.protocol ? [rule.protocol] : []),
    environmentIds: rule.environmentIds ?? (rule.environmentId ? [rule.environmentId] : []),
    executionSources: rule.executionSources ?? (rule.executionSource === "*"
      ? rule.action === "Deny" ? ["Core", "Agent"] : ["Core"]
      : rule.executionSource ? [rule.executionSource] : []),
    destination: "", destinationType: "", protocol: "", environmentId: "", executionSource: "",
  };
}

export function MonitorNetworkAuthorization({ checkId, reason }: { checkId: string; reason: string }) {
  const catalog = useContext(PolicyAccess);
  const [review, setReview] = useState(false);
  const [ruleId, setRuleId] = useState("");
  const [editing, setEditing] = useState<{ initial: Partial<Rule>; mode: "create" | "edit" }>();
  const [error, setError] = useState("");
  const evaluation = useNetworkEvaluation(checkId, useCoreBuild());
  const result = evaluation.evidence?.result;
  const deploymentBlocked = reason === "AgentDeploymentRestriction" || result?.assignedAgent?.reasonCode === "AgentDeploymentRestriction";
  const noAllow = result?.reasonCode === "NoMatchingAllowRule" || result?.assignedAgent?.reasonCode === "NoMatchingAllowRule";
  const editable = review && noAllow && !deploymentBlocked && result?.environmentId && result.environmentId !== "*";
  const choices = useAdminData<NetworkPage>(editable ? networkURL + "?" + new URLSearchParams({
    action: "Allow", origin: "Custom", environmentId: result.environmentId!, pageSize: "100",
  }) : "");
  if (!catalog || !["AgentDeploymentRestriction", "NoMatchingAllowRule", "ExplicitDenyRule", "ProtectedDestination", "AgentNetworkPolicyDenied"].includes(reason)) return null;
  const run = () => evaluation.evaluate({ healthCheckId: checkId }, (value) => evaluationContext(savedConnection(value), catalog));
  const context = result && { ...savedConnection(result), agentId: result.assignedAgent?.id };
  async function openExisting() {
    if (!context || !ruleId) return;
    try {
      const current = await restRequest<Rule>(networkURL + "/" + encodeURIComponent(ruleId));
      const draft = toEditorRule(current, true);
      const entry = allowDraft(context);
      const destination = { type: entry.destinationType!, value: entry.destination! };
      setEditing({ mode: "edit", initial: { ...draft, destinations: [
        ...(draft.destinations ?? []),
        ...(draft.destinations?.some(({ type, value }) => type === destination.type && value === destination.value) ? [] : [destination]),
      ] } });
      setError("");
    } catch (problem) { setError(errorText(problem)); }
  }
  return <div className="admin-stack">
    <Button size="sm" type="button" onClick={() => { setReview(true); void run(); }}>Review network authorization</Button>
    {review && <>
      {evaluation.error && <Alert tone="warning" title="Evaluation unavailable">{evaluation.error}</Alert>}
      {evaluation.evidence && <NetworkEvaluationResult evidence={evaluation.evidence} />}
      {deploymentBlocked && <p>Review the operator-owned boundary in the assigned Agent’s Network access details.</p>}
      {editable && context && <>
        <Button size="sm" type="button" onClick={() => setEditing({
          mode: "create", initial: { ...allowDraft(context), name: context.protocol + " " + context.host },
        })}>Create reusable Allow rule</Button>
        {!!choices.data?.items.length && <div className="network-rule-fields">
          <Choice label="Existing Allow rule" value={ruleId} set={setRuleId} placeholder="Select rule"
            choices={choices.data.items.map(({ id, name }) => ({ value: id!, label: name }))} />
          <Button size="sm" type="button" disabled={!ruleId} onClick={() => void openExisting()}>Add destination to rule</Button>
        </div>}
        {error && <Alert tone="warning" title="Rule unavailable">{error}</Alert>}
      </>}
    </>}
    {editing && <NetworkRuleDialog catalog={catalog} mode={editing.mode} initial={editing.initial}
      onClose={() => setEditing(undefined)} onSaved={() => { setEditing(undefined); void run(); }} />}
  </div>;
}


function NetworkPolicies({
  catalog,
  evaluate,
  showRule,
  configuration,
  refresh,
  search,
  setSearch,
}: {
  catalog: PolicyContext;
  evaluate: (c?: Connection) => void;
  showRule: (id: string) => void;
  configuration: ReturnType<typeof useAdminData<NetworkConfiguration>>;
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
  const [showPolicySync, setShowPolicySync] = useState(false);
  const policyAgents = useAdminData<{ agents: { id: string; name: string; connectivity: string; synchronization?: {
    appliedNetworkRevision?: string; authorizedUntilMs?: number;
  } }[] }>(showPolicySync || filtersOpen ? agentsURL : "", refresh);
  const { source, status, origin } = advanced;
  const emptyAdvanced = { source: "", status: "", origin: "" };
  const extraCount = Object.values(advanced).filter(Boolean).length;
  const environments = [
    all("All environments scope"),
    ...scopes.environments(catalog.environments),
  ];
  const sources = [
    ...options("Core", "Agent"), all("All sources scope"),
    ...(policyAgents.data?.agents ?? []).map(({ id, name }) => ({value: id, label: name})),
  ];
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
      origin: origin || "Custom",
      summary: "true",
    },
    revision + refresh,
  );
  const summary = page.data as NetworkPage | undefined;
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
      <details onToggle={(event) => setShowPolicySync(event.currentTarget.open)}>
        <summary>Agent policy synchronization{configuration.data?.policyVersion ? " · revision " + configuration.data.policyVersion : ""}</summary>
        {showPolicySync && (
          <div className="admin-stack">
            {policyAgents.error && <Alert tone="warning" title="Agent synchronization unavailable">{policyAgents.error}</Alert>}
            {policyAgents.loading && <p role="status">Loading Agent revisions…</p>}
            {(policyAgents.data?.agents ?? []).map((agent) => {
              const applied = agent.synchronization?.appliedNetworkRevision;
              const current = agent.connectivity === "Online" && applied === configuration.data?.policyVersion &&
                (agent.synchronization?.authorizedUntilMs ?? 0) > Date.now();
              return <div key={agent.id}>
                <a href={"/agents?agentId=" + encodeURIComponent(agent.id)}>{agent.name}</a>
                {" · "}{applied ? "Applied revision " + applied + (current ? " · Synchronized" : " · Stale") : "No applied network revision"}
              </div>;
            })}
          </div>
        )}
      </details>
      <section aria-label="Network overview">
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
              note: "Includes system protections",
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
      {configuration.error && <Alert tone="danger" title="Configuration unavailable">{configuration.error}</Alert>}
      {configuration.data && <NetworkBoundaryDiagnostics configuration={configuration.data} />}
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
              Clear filters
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
          empty={chips.length
            ? "No policies match these filters."
            : "No user-managed rules configured."}
          loading={page.loading}
          error={page.error}
          columns={[
            "Name / Destination",
            "Protocol / Ports",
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
                <small>{rule.destinationType} <code>{rule.destination}</code></small>
              ) : (
                <small>{rule.destination}</small>
              )}
            </span>,
            <span>{valueLabel(rule.protocol, protocols)} / <code>{rule.ports === "*" ? "All" : rule.ports}</code></span>,
            valueLabel(rule.environmentId, [
              all("All"),
              ...scopes.environments(catalog.environments),
            ]),
            rule.executionSource === "*" ? "All" : rule.executionSource,
            <StatusIndicator
              domain="policy"
              status={rule.enabled ? rule.action : "disabled"}
              label={
                rule.action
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
            "ExternalDeploymentDenied",
            "PortNotAllowed",
            "AddressRangeDenied",
            "ResolvedAddressDenied",
            "MixedAddressScope",
            "ConnectedPeerMismatch",
            "TransportPolicyDenied",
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
      {source === "Agent" && <p className="admin-secondary">Executor-local denials are recorded in the assigned <a href="/agents">Agent’s run history</a>.</p>}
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

function BlockedHistoryDialog({ row, hours, close, evaluate, showRule }: { row: Blocked; hours: string; close: () => void; evaluate: () => void; showRule: (id: string) => void;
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
              row.reason === "ExplicitDenyRule" && attempt.policyOrigin === "Custom" && attempt.matchedRuleId
                ? <Button size="sm" variant="link" onClick={() => showRule(attempt.matchedRuleId)}>Inspect Deny rule</Button>
                : attempt.matchedRuleId || "None",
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

export function SecurityAdministration({ catalog, area }: { catalog: PolicyContext; area?: "security" | "network";
}) {
  const location = useAdministrationLocation();
  const route = administrationRoute(area ?? (location.startsWith("/network") ? "network" : "security"), location);
  const leaf = route.id;
  const query = new URLSearchParams(route.path.split("?")[1]);
  const destination = query.get("destination") ?? "";
  const [search, setSearch] = useState(destination);
  useEffect(() => setSearch(destination), [destination]);
  const [refresh, setRefresh] = useState(0);
  const configuration = useAdminData<NetworkConfiguration>(route.area === "network" ? configURL : "", refresh);
  type Overlay =
    | { kind: "evaluate"; initial?: Connection }
    | { kind: "deployment" }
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
  const state = window.history.state as { initial?: Connection } | null;
  const active = overlay ?? (legacy ? ({ kind: "evaluate", initial: state?.initial } as const)
      : undefined);
  const effective = configuration.data?.deploymentBoundary;
  const enforced = Boolean(effective && ["Enforced", "No networks authorized", "Not configured", "Explicitly empty ceiling", "Port restrictions only"].includes(effective.status) && configuration.data?.protectedDestinations === "Enforced");
  function saved() {
    open();
    setRefresh((value) => value + 1);
  }
  const access = leaf === "users" ? "users" : leaf === "api-tokens" ? "tokens" :
    leaf === "application-keys" ? "keys" : leaf === "sessions" ? "sessions" : undefined;
  return (
    <AdministrationLayout area={route.area} description={leaf === "network-policies" ? "Manage outbound connectivity and destination authorization." : undefined} status={route.area === "network" && (
      enforced
        ? (
          <StatusIndicator domain="policy" status="enforced" />
        ) : (
          <span className="admin-secondary">{(effective?.status === "Enforced" ? configuration.data?.protectedDestinations : effective?.status) ?? (configuration.loading ? "Checking policy" : "Policy status unavailable")}</span>
        )
      )}
    >
      {access && (
        <SecurityWorkspace key={access} tab={access} environments={catalog.environments} />
      )}
      {leaf === "network-policies" && (
        <NetworkPolicies catalog={catalog} search={search} setSearch={setSearch}
        evaluate={evaluate} configuration={configuration} refresh={refresh}
        showRule={showRule}
        />
      )}
      {leaf === "policy-evaluator" && <PolicyEvaluator catalog={catalog} initial={state?.initial} actions={{rule: showRule, create: initial => open({kind:"create", initial})}} />}
      {leaf === "blocked-destinations" && (
        <BlockedDestinations catalog={catalog} evaluate={evaluate} details={blockedDetails} />
      )}
      {leaf === "credential-management" && <CredentialManagement />}
      {leaf === "audit-log" && <AuditLog />}
      {active?.kind === "evaluate" && (
        <PolicyEvaluatorDialog catalog={catalog} initial={active.initial} onClose={() => open()} actions={{
        deployment: effective ? () => open({ kind: "deployment" }) : undefined,
        rule: showRule,
        create: (initial) => open({ kind: "create", initial }),
      }} />
      )}
      {active?.kind === "deployment" && effective && (
        <DeploymentNetworkDialog boundary={effective} onClose={() => open()} />
      )}
      {active?.kind === "rule" && (
        <NetworkRuleDetails id={active.id} catalog={catalog} close={() => open()} />
      )}
      {active?.kind === "create" && (
        <NetworkRuleDialog mode="create" catalog={catalog} initial={allowDraft(active.initial)} onClose={() => open()} onSaved={saved} />
      )}
      {active?.kind === "blocked" && (
        <BlockedHistoryDialog row={active.row} hours={active.hours} close={() => open()} evaluate={() => evaluate(active.row)} showRule={showRule} />
      )}
    </AdministrationLayout>
  );
}
