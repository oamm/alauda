import { useContext, useEffect, useState, type FormEvent } from "react";
import { PolicyAccess, DetailDrawer } from "./NetworkSecurity";
import {
  AdminTable,
  State,
  Choice,
  Field,
  errorText,
  date,
  send,
  settingsURL,
  useAdminData,
  useAdminPage,
  options,
  type Page,
} from "./AdministrationUI";
import {
  ActionMenu,
  Alert,
  Button,
  Dialog,
  DialogBody,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Tabs,
  TabsList,
  TabsTrigger,
} from "./ui";
import { restRequest } from "../api";

const providers = settingsURL + "/secret-providers",
  references = settingsURL + "/secret-references";
type Profile = {
  id: string;
  endpoint: string;
  type: string;
  authenticationMethod: string;
};
type Provider = {
  id: string;
  name: string;
  description: string;
  profileId: string;
  endpoint: string;
  executionSource: string;
  environmentId: string;
  projectId: string;
  pathScope: string;
  timeoutSeconds: number;
  maxRetries: number;
  enabled: boolean;
  revision: number;
  verification?: string;
  lastVerifiedAt?: string;
  lastSuccessfulAt?: string;
};
type Destination = {
  environmentId: string;
  serviceId: string;
  executionSource: string;
  host: string;
  port: number;
  protocol: string;
  operation: string;
  endpointPath: string;
  database: string;
};
type Reference = {
  id: string;
  name: string;
  providerId: string;
  projectId: string;
  providerEnvironment: string;
  secretPath: string;
  secretName: string;
  role: string;
  enabled: boolean;
  revision: number;
  approval?: string;
  destination: Destination;
  usedBy?: number;
};
const newProvider: Provider = {
  id: "",
  name: "",
  description: "",
  profileId: "",
  endpoint: "",
  executionSource: "Core",
  environmentId: "",
  projectId: "",
  pathScope: "/",
  timeoutSeconds: 5,
  maxRetries: 1,
  enabled: true,
  revision: 0,
};
const newReference: Reference = {
  id: "",
  name: "",
  providerId: "",
  projectId: "",
  providerEnvironment: "",
  secretPath: "/",
  secretName: "",
  role: "credential",
  enabled: true,
  revision: 0,
  destination: {
    environmentId: "",
    serviceId: "",
    executionSource: "Core",
    host: "",
    port: 6379,
    protocol: "redis",
    operation: "RedisPing",
    endpointPath: "",
    database: "",
  },
};
const operations: Record<string, string> = {
  RedisPing: "Redis · AUTH and PING",
  PostgresSelectOne: "PostgreSQL · SELECT 1",
  HttpsBearer: "HTTPS GET · Bearer",
  HttpsBasic: "HTTPS GET · Basic",
  HttpsApiKey: "HTTPS GET · X-API-Key",
};
function providerStatus(p: Provider, now: number) {
  if (!p.enabled) return "Disabled";
  if (!p.lastVerifiedAt || now - Date.parse(p.lastVerifiedAt) > 300000)
    return "Not verified";
  return p.verification === "Connected"
    ? "Connected"
    : p.verification === "SecretProviderAuthenticationFailed"
      ? "Authentication failed"
      : "Unavailable";
}
function Editor({
  initial,
  profiles,
  connections,
  onClose,
  onSaved,
}: {
  initial: Provider | Reference;
  profiles: Profile[];
  connections: Provider[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const access = useContext(PolicyAccess);
  const [item, setItem] = useState(initial),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [tested, setTested] = useState("");
  const isProvider = "profileId" in item;
  const field = (key: string, val: string | number | boolean) => {
    setItem({ ...item, [key]: val });
    setTested("");
  };
  const dest = (patch: Partial<Destination>) => {
    if (!isProvider)
      setItem({ ...item, destination: { ...item.destination, ...patch } });
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await send(
        (isProvider ? providers : references) + (item.id ? "/" + item.id : ""),
        item.id ? "PUT" : "POST",
        item,
      );
      onSaved();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  async function test() {
    setBusy(true);
    setError("");
    try {
      const r = await send<{ result: string }>(
        providers + "/test",
        "POST",
        item,
      );
      setTested(r.result);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent dismissDirty={item !== initial} dismissLocked={busy}>
        <DialogHeader>
          <DialogTitle>
            {item.id ? "Edit" : "Add"}{" "}
            {isProvider ? "provider" : "secret reference"}
          </DialogTitle>
          <DialogDescription>
            {isProvider
              ? "Register a deployment-authorized provider connection."
              : "Only secret references are stored by Alauda. Secret values are retrieved at execution time."}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit}>
          <DialogBody>
            <div className="admin-stack">
              <Field
                label="Display name"
                value={item.name}
                set={(v) => field("name", v)}
                required
                maxLength={100}
              />
              {isProvider ? (
                <>
                  <Field
                    label="Description"
                    value={item.description}
                    set={(v) => field("description", v)}
                    maxLength={500}
                  />
                  <div>
                    <h3>Authentication</h3>
                    <p>Infisical · Universal Auth</p>
                  </div>
                  <Choice
                    label="Deployment authentication profile"
                    required
                    placeholder="Select a profile"
                    value={item.profileId}
                    choices={profiles.map((p) => ({
                      value: p.id,
                      label: p.id,
                    }))}
                    set={(v) => {
                      setTested("");
                      setItem({
                        ...item,
                        profileId: v,
                        endpoint: profiles.find((p) => p.id === v)!.endpoint,
                      });
                    }}
                  />
                  {!profiles.length && (
                    <p>
                      Register a Core authentication profile under
                      secretProviders.authenticationProfiles in the deployment
                      configuration.
                    </p>
                  )}
                  <Field
                    label="Provider URL"
                    value={item.endpoint}
                    set={() => {}}
                    disabled
                  />
                  <div>
                    <h3>Execution scope</h3>
                    <p>Alauda Core</p>
                  </div>
                  <Choice
                    label="Alauda environment"
                    required
                    placeholder="Select environment"
                    value={item.environmentId}
                    choices={(access?.environments ?? []).map((e) => ({
                      value: e.id,
                      label: e.name,
                    }))}
                    set={(v) => field("environmentId", v)}
                  />
                  <div className="admin-form-row">
                    <Field
                      label="Allowed project ID"
                      required
                      value={item.projectId}
                      set={(v) => field("projectId", v)}
                    />
                    <Field
                      label="Allowed secret path"
                      required
                      value={item.pathScope}
                      set={(v) => field("pathScope", v)}
                    />
                  </div>
                  <details>
                    <summary>Advanced settings</summary>
                    <div className="admin-form-row">
                      <Field
                        label="Request timeout (seconds)"
                        type="number"
                        value={item.timeoutSeconds}
                        set={(v) => field("timeoutSeconds", Number(v))}
                      />
                      <Field
                        label="Maximum retries"
                        type="number"
                        value={item.maxRetries}
                        set={(v) => field("maxRetries", Number(v))}
                      />
                    </div>
                  </details>
                </>
              ) : (
                <>
                  <Choice
                    label="Provider"
                    required
                    placeholder="Select provider"
                    value={item.providerId}
                    choices={connections.map((p) => ({
                      value: p.id,
                      label: p.name,
                    }))}
                    set={(id) => {
                      const p = connections.find((c) => c.id === id)!;
                      setItem({
                        ...item,
                        providerId: id,
                        projectId: p.projectId,
                        secretPath: p.pathScope,
                        destination: {
                          ...item.destination,
                          environmentId: p.environmentId,
                        },
                      });
                    }}
                  />
                  <Field
                    label="Project ID"
                    disabled
                    value={item.projectId}
                    set={() => {}}
                  />
                  <div className="admin-form-row">
                    <Field
                      label="Provider environment"
                      required
                      value={item.providerEnvironment}
                      set={(v) => field("providerEnvironment", v)}
                    />
                    <Field
                      label="Secret path"
                      required
                      value={item.secretPath}
                      set={(v) => field("secretPath", v)}
                    />
                  </div>
                  <div className="admin-form-row">
                    <Field
                      label="Secret name"
                      required
                      value={item.secretName}
                      set={(v) => field("secretName", v)}
                    />
                    <Choice
                      label="Use as"
                      value={item.role}
                      choices={options("credential", "username")}
                      set={(v) => field("role", v)}
                    />
                  </div>
                  <h3>Authorized destination</h3>
                  <p>Health Check · Alauda Core · Verified TLS</p>
                  <Choice
                    label="Service"
                    required
                    placeholder="Select service"
                    choices={(access?.services ?? []).map((s) => ({
                      value: s.id,
                      label: s.name,
                    }))}
                    value={item.destination.serviceId}
                    set={(serviceId) => dest({ serviceId })}
                  />
                  <Choice
                    label="Authorized operation"
                    value={item.destination.operation}
                    choices={Object.entries(operations).map(
                      ([value, label]) => ({ value, label }),
                    )}
                    set={(op) =>
                      dest({
                        operation: op,
                        protocol:
                          op === "RedisPing"
                            ? "redis"
                            : op === "PostgresSelectOne"
                              ? "postgres"
                              : "https",
                        port:
                          op === "RedisPing"
                            ? 6379
                            : op === "PostgresSelectOne"
                              ? 5432
                              : 443,
                        endpointPath: op.startsWith("Https") ? "/healthz" : "",
                        database: op === "PostgresSelectOne" ? "postgres" : "",
                      })
                    }
                  />
                  <div className="admin-form-row">
                    <Field
                      label="Exact hostname or IP"
                      required
                      value={item.destination.host}
                      set={(host) => dest({ host })}
                    />
                    <Field
                      label="Port"
                      type="number"
                      required
                      value={item.destination.port}
                      set={(v) => dest({ port: Number(v) })}
                    />
                  </div>
                  {item.destination.protocol === "https" && (
                    <Field
                      label="Allowed endpoint path"
                      required
                      value={item.destination.endpointPath}
                      set={(endpointPath) => dest({ endpointPath })}
                    />
                  )}
                  {item.destination.protocol === "postgres" && (
                    <Field
                      label="Database name"
                      required
                      value={item.destination.database}
                      set={(database) => dest({ database })}
                    />
                  )}
                </>
              )}
              <label>
                <input
                  type="checkbox"
                  checked={item.enabled}
                  onChange={(e) => field("enabled", e.target.checked)}
                />{" "}
                Enabled
              </label>
              {error && (
                <Alert title="Configuration error" tone="danger">
                  {error}
                </Alert>
              )}
              {tested && <p role="status">Connection test · {tested}</p>}
            </div>
          </DialogBody>
          <DialogFooter>
            <DialogCancel disabled={busy} onClick={onClose}>
              Cancel
            </DialogCancel>
            {isProvider && (
              <Button
                type="button"
                disabled={busy || !item.profileId}
                onClick={() => void test()}
              >
                Test connection
              </Button>
            )}
            <Button type="submit" disabled={busy}>
              {isProvider ? "Save provider" : "Save reference"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
function SecretDetails({
  item,
  audit,
  close,
}: {
  item: Provider | Reference;
  audit: boolean;
  close: () => void;
}) {
  const ref = "destination" in item;
  const usage = useAdminData<{ items: string[] }>(
    (ref ? references : providers) + "/" + item.id + "/usages",
  );
  const history = useAdminData<
    Page<{
      id: string;
      action: string;
      actor: string;
      timestamp: string;
      status: string;
    }>
  >(
    audit
      ? "/api/v1/security/audit?resourceId=" + item.id + "&pageSize=25"
      : "",
  );
  const values = ref
    ? [
        ["Project", item.projectId],
        ["Provider environment", item.providerEnvironment],
        ["Secret path", item.secretPath],
        ["Secret name", item.secretName],
        ["Purpose", "Health Check"],
        ["Service", item.destination.serviceId],
        ["Alauda environment", item.destination.environmentId],
        ["Execution", item.destination.executionSource],
        [
          "Approved target",
          item.destination.host + ":" + item.destination.port,
        ],
        ["Operation", operations[item.destination.operation]],
        [
          "Endpoint or database",
          item.destination.endpointPath || item.destination.database || "—",
        ],
      ]
    : [
        ["Provider URL", item.endpoint],
        ["Authentication profile", item.profileId],
        ["Environment", item.environmentId],
        ["Project", item.projectId],
        ["Path scope", item.pathScope],
        ["Verification", item.verification || "Not verified"],
      ];
  return (
    <DetailDrawer title={item.name} close={close}>
      <dl>
        {values.map(([name, value]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <h3>Referencing Health Checks</h3>
      <p>
        {usage.error ||
          (usage.data
            ? usage.data.items.join(", ") || "No usages."
            : "Loading…")}
      </p>
      {audit && (
        <>
          <h3>Recent audit history</h3>
          <AdminTable
            label="Credential audit history"
            columns={["Time", "Actor", "Action", "Result"]}
            loading={history.loading}
            error={history.error}
            rows={(history.data?.items ?? []).map((i) => [
              date(i.timestamp),
              i.actor,
              i.action,
              i.status,
            ])}
          />
        </>
      )}
    </DetailDrawer>
  );
}
export function SecretProviders() {
  const [tab, setTab] = useState("providers"),
    [revision, refresh] = useState(0),
    [search, setSearch] = useState(""),
    [status, setStatus] = useState(""),
    [environment, setEnv] = useState(""),
    [providerFilter, filterProvider] = useState(""),
    [editor, setEditor] = useState<Provider | Reference>(),
    [message, setMessage] = useState(""),
    [now, setNow] = useState(Date.now),
    [confirmation, confirm] = useState<{
      title: string;
      detail: string;
      run: () => Promise<void>;
    }>(),
    [busy, setBusy] = useState(false);
  const [detail, setDetail] = useState<Provider | Reference>();
  const [typeFilter, setTypeFilter] = useState(""),
    [sourceFilter, setSourceFilter] = useState("");
  const access = useContext(PolicyAccess);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30000);
    return () => clearInterval(t);
  }, []);
  const profileList = useAdminData<{
      items: Profile[];
      capabilities: string[];
    }>(providers + "/profiles", revision),
    caps = profileList.data?.capabilities ?? [];
  const p = useAdminPage<Provider>(
      providers,
      { search, environment, status, type: typeFilter, source: sourceFilter },
      revision,
    ),
    r = useAdminPage<Reference>(
      references,
      { search, environment, status, provider: providerFilter },
      revision,
    );
  const [providerPages, setProviderPages] = useState<{
    revision: number;
    previous: Provider[];
    token: string;
  }>();
  const page = providerPages?.revision === revision ? providerPages : undefined;
  const connections = useAdminData<Page<Provider>>(
    tab === "references"
      ? providers +
          "?pageSize=100&pageToken=" +
          encodeURIComponent(page?.token ?? "")
      : "",
    revision,
  );
  const connectionOptions = [
    ...(page?.previous ?? []),
    ...(connections.data?.items ?? []),
  ];
  const refs = tab === "references",
    url = refs ? references : providers,
    manage = caps.includes(
      refs ? "secrets.references.manage" : "secrets.providers.manage",
    );
  const reload = () => refresh((n) => n + 1);
  async function act(work: () => Promise<void>) {
    setBusy(true);
    setMessage("");
    try {
      await work();
      reload();
      confirm(undefined);
    } catch (e) {
      setMessage(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  function menu(item: Provider | Reference) {
    const path = url + "/" + item.id;
    const ref = "destination" in item;
    return (
      <ActionMenu
        label={"Actions for " + item.name}
        items={[
          { label: "View details and usages", onSelect: () => setDetail(item) },
          { label: "Edit", disabled: !manage, onSelect: () => setEditor(item) },
          {
            label: ref ? "Test access" : "Test connection",
            disabled:
              !manage ||
              !item.enabled ||
              (ref && !caps.includes("secrets.use")),
            onSelect: () =>
              void act(async () => {
                const res = await send<{ result: string }>(
                  path + "/test",
                  "POST",
                  { revision: item.revision },
                );
                setMessage(item.name + " · " + res.result);
              }),
          },
          ...(ref
            ? [
                {
                  label: "Approve destination binding",
                  disabled:
                    !caps.includes("secrets.bindings.approve") || !item.enabled,
                  onSelect: () =>
                    confirm({
                      title: "Approve destination binding?",
                      detail: [
                        item.projectId,
                        item.providerEnvironment,
                        item.secretPath,
                        item.secretName,
                        "→",
                        item.destination.host + ":" + item.destination.port,
                        operations[item.destination.operation],
                        item.destination.endpointPath ||
                          item.destination.database,
                      ].join(" "),
                      run: async () => {
                        await send(path + "/approve", "POST", {
                          revision: item.revision,
                        });
                      },
                    }),
                },
                {
                  label: "View usages",
                  onSelect: () =>
                    void act(async () => {
                      const res = await restRequest<{ items: string[] }>(
                        path + "/usages",
                      );
                      setMessage(
                        res.items.length
                          ? "Referencing Health Checks · " +
                              res.items.join(", ")
                          : "No Health Checks use this reference.",
                      );
                    }),
                },
              ]
            : [
                {
                  label: "View references",
                  onSelect: () => {
                    filterProvider(item.id);
                    setTab("references");
                    setSearch("");
                    setStatus("");
                    setEnv("");
                  },
                },
              ]),
          {
            label: item.enabled ? "Disable" : "Enable",
            disabled: !manage,
            onSelect: () =>
              void act(async () => {
                await send(path, "PUT", { ...item, enabled: !item.enabled });
              }),
          },
          {
            label: "Delete",
            destructive: true,
            disabled: !manage,
            onSelect: () =>
              confirm({
                title: "Delete " + item.name + "?",
                detail: "Dependencies must be removed first.",
                run: async () => {
                  await send(path, "DELETE", { revision: item.revision });
                },
              }),
          },
        ]}
      />
    );
  }
  const env = (id: string) =>
    access?.environments.find((e) => e.id === id)?.name || id;
  return (
    <div className="admin-stack secret-providers">
      <p>
        Connect external secret providers to perform authenticated health checks
        without storing service credentials.
      </p>
      <Tabs
        value={tab}
        onValueChange={(v) => {
          setTab(v);
          setMessage("");
          filterProvider("");
        }}
      >
        <TabsList aria-label="Secret provider sections">
          <TabsTrigger value="providers">Providers</TabsTrigger>
          <TabsTrigger value="references">Secret references</TabsTrigger>
        </TabsList>
      </Tabs>
      {refs && (
        <p>
          Only secret references are stored by Alauda. Secret values are
          retrieved at execution time.
        </p>
      )}
      <div className="admin-filters">
        <Field label="Search" value={search} set={setSearch} />
        {!refs && (
          <Choice
            label="Type"
            placeholder="All types"
            value={typeFilter}
            set={setTypeFilter}
            choices={options("Infisical")}
          />
        )}
        {!refs && (
          <Choice
            label="Source"
            placeholder="All sources"
            value={sourceFilter}
            set={setSourceFilter}
            choices={options("Core")}
          />
        )}
        {refs && (
          <Choice
            label="Provider"
            placeholder="All providers"
            value={providerFilter}
            set={filterProvider}
            choices={connectionOptions.map((p) => ({
              value: p.id,
              label: p.name,
            }))}
          />
        )}

        <Choice
          label="Environment"
          value={environment}
          placeholder="All environments"
          choices={(access?.environments ?? []).map((e) => ({
            value: e.id,
            label: e.name,
          }))}
          set={setEnv}
        />
        <Choice
          label="Status"
          value={status}
          placeholder="All statuses"
          choices={options("Enabled", "Disabled")}
          set={setStatus}
        />
        <Button
          disabled={!manage || busy}
          onClick={() => setEditor(refs ? newReference : newProvider)}
        >
          {refs ? "Add reference" : "Add provider"}
        </Button>
      </div>
      {refs && connections.data?.nextPageToken && (
        <Button
          onClick={() =>
            setProviderPages({
              revision,
              previous: connectionOptions,
              token: connections.data!.nextPageToken,
            })
          }
        >
          Load more provider options
        </Button>
      )}
      {message && <p role="status">{message}</p>}
      {refs ? (
        <>
          <AdminTable
            label="Secret references"
            columns={[
              "Name",
              "Provider",
              "Project",
              "Provider environment",
              "Secret path",
              "Secret name",
              "Authorized destination",
              "Used by",
              "Status",
              "Actions",
            ]}
            loading={r.loading}
            error={r.error}
            rows={(r.data?.items ?? []).map((i) => [
              i.name,
              connectionOptions.find((p) => p.id === i.providerId)?.name ||
                i.providerId,
              i.projectId,
              i.providerEnvironment,
              i.secretPath,
              i.secretName,
              i.destination.host + ":" + i.destination.port,
              i.usedBy ?? 0,
              <State
                value={
                  !i.enabled
                    ? "Disabled"
                    : i.approval
                      ? "Approved"
                      : "Approval required"
                }
              />,
              menu(i),
            ])}
          />
          {r.pagination}
        </>
      ) : (
        <>
          <AdminTable
            label="Secret providers"
            columns={[
              "Provider",
              "Type",
              "Authentication method",
              "Execution source",
              "Environment scope",
              "Status",
              "Last verified",
              "Actions",
            ]}
            loading={p.loading}
            error={p.error}
            rows={(p.data?.items ?? []).map((i) => [
              i.name,
              "Infisical",
              "Universal Auth",
              i.executionSource,
              env(i.environmentId),
              <State value={providerStatus(i, now)} />,
              <span
                title={
                  "Last successful verification · " + date(i.lastSuccessfulAt)
                }
              >
                {i.lastVerifiedAt
                  ? date(i.lastVerifiedAt) +
                    " · " +
                    Math.max(
                      0,
                      Math.floor((now - Date.parse(i.lastVerifiedAt)) / 60000),
                    ) +
                    " min ago"
                  : "Not verified"}
              </span>,
              menu(i),
            ])}
          />
          {p.pagination}
        </>
      )}
      {detail && (
        <SecretDetails
          item={detail}
          audit={caps.includes("security.audit.read")}
          close={() => setDetail(undefined)}
        />
      )}
      {editor && (
        <Editor
          initial={editor}
          profiles={profileList.data?.items ?? []}
          connections={connectionOptions}
          onClose={() => setEditor(undefined)}
          onSaved={() => {
            setEditor(undefined);
            reload();
          }}
        />
      )}
      {confirmation && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) confirm(undefined);
          }}
        >
          <DialogContent dismissLocked={busy}>
            <DialogHeader>
              <DialogTitle>{confirmation.title}</DialogTitle>
              <DialogDescription>{confirmation.detail}</DialogDescription>
            </DialogHeader>
            {message && <p role="alert">{message}</p>}
            <DialogFooter>
              <DialogCancel disabled={busy} onClick={() => confirm(undefined)}>
                Cancel
              </DialogCancel>
              <Button
                disabled={busy}
                onClick={() => void act(confirmation.run)}
              >
                Confirm
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
