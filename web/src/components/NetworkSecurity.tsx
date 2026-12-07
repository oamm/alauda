import { AdministrationLayout, administrationRoute, navigateAdministration, useAdministrationLocation } from "./AdministrationLayout";
import { createContext, useEffect, useState, type FormEvent } from "react";
import {
  ArrowDown,
  Plus,
  Shield,
  ShieldAlert,
  ShieldCheck,
  ShieldX,
} from "lucide-react";
import { restRequest, type Environment, type Service } from "../api";
import { SecurityWorkspace } from "./SecurityWorkspace";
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
  FormField,
  resolveStatus,
  StatusIndicator,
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
  SplitEditor,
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
  executionSource: string;
  networkConnectivity: string;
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

export function PolicyEvaluator({
  catalog,
  initial,
  onReview,
}: {
  catalog: PolicyContext;
  initial?: Connection;
  onReview?: () => void;
}) {
  const [input, setInput] = useState<Connection>(
    initial ?? {
      host: "",
      port: 0,
      protocol: "",
      environmentId: "",
      serviceId: "",
      executionSource: "Core",
    },
  );
  const [answer, setAnswer] = useState<{
    input: Connection;
    result?: Decision;
    error?: string;
  }>();
  const [working, setWorking] = useState(false);
  const matching = answer?.input === input ? answer : undefined;
  function set<K extends keyof Connection>(key: K, value: Connection[K]) {
    setInput((current) => ({ ...current, [key]: value }));
    setAnswer(undefined);
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    event.stopPropagation();
    setWorking(true);
    setAnswer(undefined);
    try {
      setAnswer({
        input,
        result: await send<Decision>(networkURL + "/evaluate", "POST", input),
      });
    } catch (error) {
      setAnswer({ input, error: errorText(error) });
    } finally {
      setWorking(false);
    }
  }
  const result = matching?.result;
  return (
    <div className="admin-evaluator">
      <section className="admin-stack">
        <h3>Connection configuration</h3>
        <form className="admin-stack" onSubmit={submit}>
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
              choices={protocols}
              set={(value) => set("protocol", value)}
              placeholder="Select protocol"
              required
            />
          </div>
          <div className="admin-form-row">
            <Choice
              label="Environment"
              value={input.environmentId}
              choices={scopes.environments(catalog.environments)}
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
          <Choice
            label="Service"
            value={input.serviceId}
            choices={scopes.services(catalog.services)}
            set={(value) => set("serviceId", value)}
            placeholder="Select service"
            required
          />
          <div>
            <Button type="submit" disabled={working}>
              {working ? "Evaluating…" : "Evaluate policy"}
            </Button>
          </div>
          <small className="admin-secondary">
            No network connection or DNS lookup will be made.
          </small>
        </form>
      </section>
      <section className="admin-stack" aria-live="polite">
        <h3>Evaluation result</h3>
        {matching?.error && (
          <Alert tone="danger" title="Evaluation unavailable">
            {matching.error}
          </Alert>
        )}
        {result ? (
          <>
            <State value={result.decision} />
            <p>{result.message}</p>
            <h3>Effective policy</h3>
            <DetailsList
              items={[
                ["Reason", result.reasonCode],
                ["Policy origin", result.policyOrigin],
                ["Matching rule", result.matchedRuleName || "None"],
                ["Policy version", result.policyVersion],
                ["Execution source", result.executionSource],
                ["Network connectivity", "Not tested"],
              ]}
            />
            {onReview && (
              <div>
                <Button onClick={onReview}>Review policies</Button>
              </div>
            )}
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
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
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
    setRule((current) => ({ ...current, [key]: value }));
    setDirty(true);
    setError("");
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    event.stopPropagation();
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
  const sources = [...core,...(["tcp","tls"].includes(rule.protocol)?options("Agent"):[]),all(rule.action==="Allow"?"All legacy sources (Core)":"All sources")];
  const ruleProtocols = [...protocols, all("All connection protocols")];
  const justification = (
    <FormField label="Justification">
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
        className={deleting ? undefined : "admin-policy-modal"}
        dismissDirty={dirty}
        dismissLocked={saving}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            {deleting ? rule.name : "Configure an outbound connection rule."}
          </DialogDescription>
        </DialogHeader>
        <form className="admin-editor-form" onSubmit={submit}>
          {deleting ? (
            <DialogBody>
              <div className="admin-stack">
                <p>Remove this rule from the effective policy?</p>
                {justification}
              </div>
            </DialogBody>
          ) : (
            <SplitEditor
              configuration={
                <>
                  <h3>General</h3>
                  <Field
                    label="Rule name"
                    value={rule.name}
                    set={(v) => set("name", v)}
                    maxLength={120}
                    required
                  />
                  <fieldset className="admin-actions">
                    <legend>Action</legend>
                    {["Allow", "Deny"].map((v) => (
                      <label className="alauda-choice" key={v}>
                        <input
                          type="radio"
                          className="alauda-radio"
                          name="action"
                          checked={rule.action === v}
                          onChange={() => set("action", v)}
                        />{" "}
                        {v}
                      </label>
                    ))}
                  </fieldset>
                  <h3>Destination</h3>
                  <Choice
                    label="Destination type"
                    value={rule.destinationType}
                    choices={options("IP", "CIDR", "Hostname")}
                    set={(v) => set("destinationType", v)}
                    required
                  />
                  <Field
                    label="Address"
                    value={rule.destination}
                    set={(v) => set("destination", v)}
                    required
                    maxLength={253}
                  />
                  <div className="admin-form-row">
                    <Field
                      label="Ports"
                      value={rule.ports}
                      set={(v) => set("ports", v)}
                      required
                      placeholder="5432, 8000-8010"
                    />
                    <Choice
                      label="Protocol"
                      value={rule.protocol}
                      choices={ruleProtocols}
                      set={(v) => set("protocol", v)}
                      required
                      placeholder="Select protocol"
                    />
                  </div>
                  <h3>Scope</h3>
                  <div className="admin-form-row">
                    <Choice
                      label="Environment"
                      value={rule.environmentId}
                      choices={environments}
                      set={(v) => set("environmentId", v)}
                      required
                      placeholder="Select environment"
                    />
                    <Choice
                      label="Execution source"
                      value={rule.executionSource}
                      choices={sources}
                      set={(v) => set("executionSource", v)}
                      required
                      placeholder="Select executor"
                    />
                    <Choice
                      label="Service"
                      value={rule.serviceId}
                      choices={services}
                      set={(v) => set("serviceId", v)}
                      required
                      placeholder="Select service"
                    />
                    <Field
                      label="Expiration"
                      value={expiry}
                      set={(v) => {
                        setExpiry(v);
                        setDirty(true);
                      }}
                      type="datetime-local"
                    />
                  </div>
                  {justification}
                  <label className="alauda-choice">
                    <input
                      type="checkbox"
                      className="alauda-checkbox"
                      checked={rule.enabled}
                      onChange={(e) => set("enabled", e.target.checked)}
                    />{" "}
                    Enabled
                  </label>
                </>
              }
              preview={
                <>
                  <h3>Policy preview</h3>
                  <State value={rule.action} />
                  <DetailsList
                    items={[
                      ["Destination", <code>{rule.destination || "—"}</code>],
                      ["Ports", <code>{rule.ports || "—"}</code>],
                      ["Protocol", valueLabel(rule.protocol, ruleProtocols)],
                      [
                        "Environment",
                        valueLabel(rule.environmentId, environments),
                      ],
                      ["Service", valueLabel(rule.serviceId, services)],
                      ["Executor", valueLabel(rule.executionSource, sources)],
                      ["Expiration", expiry ? date(expiry) : "No expiration"],
                    ]}
                  />
                  <h3>Connection scope</h3>
                  <div className="admin-connection">
                    <span>{rule.executionSource==="Agent"?"Alauda Agent":"Alauda Core"}</span>
                    <ArrowDown size={16} />
                    <State value={rule.action} />
                    <ArrowDown size={16} />
                    <code>{rule.destination || "Destination"}</code>
                  </div>
                  <h3>Effective policy notice</h3>
                  <p className="admin-secondary">
                    Proposed rule. The evaluator checks effective authorization
                    using the full policy.
                  </p>
                  {report.key === proposed &&
                    (report.error || report.warnings.length > 0) && (
                      <Alert tone="warning" title="Policy preview">
                        {report.error || (
                          <ul>
                            {report.warnings.map((warning, i) => (
                              <li key={i}>{warning}</li>
                            ))}
                          </ul>
                        )}
                      </Alert>
                    )}
                </>
              }
            />
          )}
          {error && (
            <div role="alert" className="admin-inline-error">
              {error}
            </div>
          )}
          <DialogFooter>
            <span className="admin-state">
              <Shield size={16} /> Changes are audited
            </span>
            <div className="admin-actions">
              <DialogCancel type="button" onClick={onClose}>
                Cancel
              </DialogCancel>
              <Button type="submit" disabled={saving} aria-busy={saving}>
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

const defaultPolicy = resolveStatus("policy", "default");

function NetworkPolicies({
  catalog,
  review,
  evaluate,
  search,
  setSearch,
}: {
  catalog: PolicyContext;
  review: () => void;
  evaluate: (c: Connection) => void;
  search: string;
  setSearch: (v: string) => void;
}) {
  const [env, setEnv] = useState("");
  const [source, setSource] = useState("");
  const [action, setAction] = useState("");
  const [status, setStatus] = useState("");
  const [origin, setOrigin] = useState("");
  const [revision, setRevision] = useState(0);
  const [editor, setEditor] = useState<{
    mode: "create" | "edit" | "duplicate" | "delete";
    rule?: Rule;
  }>();
  const [detail, setDetail] = useState("");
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
    revision,
  );
  const summary = page.data as NetworkPage | undefined;
  const recent = useAdminData<Page<Blocked>>(blockedURL + "?pageSize=5");
  const selected = useAdminData<Rule>(
    detail ? networkURL + "/" + encodeURIComponent(detail) : "",
  );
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
  return (
    <div className="admin-stack">
      <Metrics
        items={[
          {
            label: "Default policy",
            value: defaultPolicy.label,
            icon: defaultPolicy.icon,
            note: "Explicit only",
          },
          {
            label: "Allow rules",
            icon: ShieldCheck,
            role: "success",
            value: summary?.allowRules ?? "—",
            note: "Active rules",
          },
          {
            label: "Deny rules",
            icon: ShieldX,
            role: "danger",
            value: summary?.denyRules ?? "—",
            note: "Active rules",
          },
          {
            label: "Blocked",
            icon: ShieldAlert,
            role: summary?.blockedAttempts ? "warning" : "neutral",
            value: summary?.blockedAttempts ?? "—",
            note: "Attempts in last 24h",
          },
        ]}
      />
      <ContextualAction label="Create rule" icon={Plus} onClick={() => setEditor({ mode: "create" })} />
      <div className="admin-filters">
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
          choices={[
            all("All environments scope"),
            ...scopes.environments(catalog.environments),
          ]}
          placeholder="Any environment"
        />
        <Choice
          label="Source"
          value={source}
          set={setSource}
          choices={[...core,...options("Agent"), all("All sources scope")]}
          placeholder="Any source"
        />
        <Choice
          label="Action"
          value={action}
          set={setAction}
          choices={options("Allow", "Deny")}
          placeholder="Any action"
        />
        <Choice
          label="Status"
          value={status}
          set={setStatus}
          choices={options("Active", "Disabled", "Expired")}
          placeholder="Any status"
        />
        <Choice
          label="Origin"
          value={origin}
          set={setOrigin}
          choices={options("System", "Deployment", "Migrated", "Custom")}
          placeholder="Any origin"
        />
      </div>
      {loadError && (
        <Alert tone="danger" title="Rule unavailable">
          {loadError}
        </Alert>
      )}
      <AdminTable
        label="Outbound network policies"
        empty={search || env || source || action || status || origin ?
          <>No policies match these filters. <Button variant="link" onClick={() => {
            setSearch(""); setEnv(""); setSource(""); setAction(""); setStatus(""); setOrigin("");
          }}>Clear filters</Button></> : "No outbound network policies."}
        loading={page.loading}
        error={page.error}
        columns={[
          "Name",
          "Destination",
          "Ports",
          "Environment",
          "Source",
          "Action",
          "Status",
          "Actions",
        ]}
        rows={(page.data?.items ?? []).map((rule) => [
          <>
            {rule.name}
            <small className="admin-secondary">{rule.origin}</small>
          </>,
          <code>{rule.destination}</code>,
          <code>{rule.ports === "*" ? "All" : rule.ports}</code>,
          valueLabel(rule.environmentId, [
            all("All"),
            ...scopes.environments(catalog.environments),
          ]),
          rule.executionSource === "*" ? "All" : rule.executionSource,
          <StatusIndicator
            domain="policy"
            status={rule.enabled ? rule.action : "disabled"}
            label={rule.action}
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
          <ActionMenu
            label={`Actions for ${rule.name}`}
            items={[
              { label: "View details", onSelect: () => setDetail(rule.id!) },
              ...(rule.isSystemManaged
                ? []
                : [
                    { label: "Edit", onSelect: () => void open(rule, "edit") },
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
      {page.pagination}
      <div className="admin-heading">
        <h2>Recently blocked destinations</h2>
        <Button onClick={review}>View all ↗</Button>
      </div>
      <AdminTable
        label="Recently blocked destinations"
        columns={["Destination", "Service", "Reason", "Attempts", ""]}
        loading={recent.loading}
        error={recent.error}
        rows={(recent.data?.items ?? []).map((row) => [
          <code>{target(row.host, row.port)}</code>,
          row.service,
          <StatusIndicator
            domain="policy"
            status="blocked"
            label={row.reason}
          />,
          row.attempts,
          <Button size="sm" onClick={() => evaluate(row)}>
            Review
          </Button>,
        ])}
      />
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
      {detail && (
        <DetailDrawer
          title="Network policy details"
          close={() => setDetail("")}
          error={selected.error}
        >
          {selected.data && (
            <DetailsList
              items={[
                ["Name", selected.data.name],
                ["Description", selected.data.description],
                ["Action", <State value={selected.data.action} />],
                ["Origin", selected.data.origin],
                ["Destination", <code>{selected.data.destination}</code>],
                ["Ports", selected.data.ports],
                ["Protocol", selected.data.protocol],
                [
                  "Environment",
                  valueLabel(selected.data.environmentId, [
                    all("All"),
                    ...scopes.environments(catalog.environments),
                  ]),
                ],
                [
                  "Service",
                  valueLabel(selected.data.serviceId, [
                    all("All"),
                    ...scopes.services(catalog.services),
                  ]),
                ],
                ["Execution source", selected.data.executionSource],
                ["Justification", selected.data.justification || undefined],
                [
                  "Expiration",
                  selected.data.expiresAtUtc
                    ? date(selected.data.expiresAtUtc)
                    : "No expiration",
                ],
                ["Version", selected.data.version || undefined],
              ]}
            />
          )}
        </DetailDrawer>
      )}
    </div>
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
}: {
  catalog: PolicyContext;
  evaluate: (c: Connection) => void;
}) {
  const [hours, setHours] = useState("24");
  const [search, setSearch] = useState("");
  const [env, setEnv] = useState("");
  const [source, setSource] = useState("");
  const [reason, setReason] = useState("");
  const [selection, setSelection] = useState<Blocked>();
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
          choices={core}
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
            "PortNotAllowed",
            "AddressRangeDenied",
            "PolicyUnavailable",
            "PolicyConfigurationError",
          )}
          set={setReason}
        />
      </div>
      <AdminTable
        label="Blocked destinations"
        empty={search || env || source || reason || hours !== "24" ?
          <>No blocked destinations match these filters. <Button variant="link" onClick={() => {
            setSearch(""); setEnv(""); setSource(""); setReason(""); setHours("24");
          }}>Clear filters</Button></> : "No blocked destinations in the last 24 hours."}
        columns={[
          "Destination",
          "Service",
          "Environment",
          "Reason",
          "Attempts",
          "Last seen",
        ]}
        error={page.error}
        loading={page.loading}
        rows={(page.data?.items ?? []).map((row) => [
          <Button variant="ghost" onClick={() => setSelection(row)}>
            <code>{target(row.host, row.port)}</code>
          </Button>,
          row.service,
          row.environment,
          <StatusIndicator
            domain="policy"
            status="blocked"
            label={row.reason}
          />,
          row.attempts,
          date(row.lastSeenUtc),
        ])}
      />
      {page.pagination}
      {selection && (
        <DetailDrawer
          title={target(selection.host, selection.port)}
          close={() => setSelection(undefined)}
        >
          <DetailsList
            items={[
              ["First occurrence", date(selection.firstSeenUtc)],
              ["Last occurrence", date(selection.lastSeenUtc)],
              ["Attempts", selection.attempts],
              ["Reason", selection.reason],
              ["Effective policy", selection.policyOrigin],
              ["Version", selection.policyVersion],
              ["Matching rule", selection.matchedRuleId],
              ["Related Health Check", selection.healthCheckId],
              ["Execution source", selection.executionSource],
            ]}
          />
          <Button onClick={() => evaluate(selection)}>Evaluate policy</Button>
          <a
            href={`/health/results?checkId=${encodeURIComponent(selection.healthCheckId)}`}
          >
            View health results
          </a>
        </DetailDrawer>
      )}
    </div>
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
        empty={Object.values(filter).some(Boolean) ?
          <>No audit events match these filters. <Button variant="link" onClick={() => setFilter(emptyFilter)}>Clear filters</Button></> :
          "No audit events yet."}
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

export function SecurityAdministration({ catalog }: { catalog: PolicyContext }) {
  const location = useAdministrationLocation();
  const leaf = administrationRoute("security", location).id;
  const destination = new URLSearchParams(location.split("?")[1]).get("destination") ?? "";
  const [search, setSearch] = useState(destination);
  useEffect(() => setSearch(destination), [destination]);
  const enforcement = useAdminData<{ policyVersion?: string }>(networkURL + "?pageSize=1");
  const evaluate = (initial: Connection) => navigateAdministration("security", "policy-evaluator", "", { initial });
  const review = (destination: string) => navigateAdministration("security", destination);
  const state = window.history.state as { initial?: Connection } | null;
  const access = leaf === "users" ? "users" : leaf === "api-tokens" ? "tokens" :
    leaf === "application-keys" ? "keys" : leaf === "sessions" ? "sessions" : undefined;
  return (
    <AdministrationLayout area="security" status={
      enforcement.data?.policyVersion
        ? <StatusIndicator domain="policy" status="enforced" />
        : <span className="admin-secondary">{enforcement.loading ? "Checking policy" : "Policy status unavailable"}</span>
    }>
      {access && <SecurityWorkspace key={access} tab={access} environments={catalog.environments} />}
      {leaf === "network-policies" && <NetworkPolicies catalog={catalog} search={search} setSearch={setSearch}
        review={() => review("blocked-destinations")} evaluate={evaluate} />}
      {leaf === "policy-evaluator" && <PolicyEvaluator key={location} catalog={catalog}
        initial={state?.initial} onReview={() => review("network-policies")} />}
      {leaf === "blocked-destinations" && <BlockedDestinations catalog={catalog} evaluate={evaluate} />}
      {leaf === "audit-log" && <AuditLog />}
    </AdministrationLayout>
  );
}
