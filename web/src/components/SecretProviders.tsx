import { Plus } from "lucide-react";
import {
  administrationRoute,
  navigateAdministration,
  replaceAdministrationSearch,
  useAdministrationLocation,
} from "./AdministrationLayout";
import { useContext, useEffect, useState, type FormEvent } from "react";
import { PolicyAccess, DetailDrawer } from "./NetworkSecurity";
import {
  registrationExplanation,
  type CredentialManagementState,
} from "./CredentialManagement";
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
  DialogFeedback,
  ActionMenu,
  ContextualAction,
  ContextualActionsContext,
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
} from "./ui";
import { restRequest } from "../api";

import {
  InfisicalMark,
  ProviderSetupGuide,
  type DeploymentProfile,
} from "./SecretProviderSetup";
import {
  ConnectionDetails,
  verificationState,
  newProvider,
  ProviderEditor,
  ProviderPolicyFeedback,
  providers,
  providerInput,
  providerMappings,
  runtimeProfileId,
  type ConnectionTest,
  type Provider,
} from "./SecretProviderEditor";
import "./secret-providers.css";
const references = settingsURL + "/secret-references";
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
  return p.lastVerifiedAt && now - Date.parse(p.lastVerifiedAt) <= 300000
    ? verificationState(p.verification)
    : "Not verified";
}

function ReferenceEditor({
  initial,
  connections,
  canTest,
  onClose,
  onSaved,
}: {
  initial: Reference;
  connections: Provider[];
  canTest: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const access = useContext(PolicyAccess);
  const [item, setItem] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const field = (key: string, val: string | number | boolean) =>
    setItem({ ...item, [key]: val });
  const dest = (patch: Partial<Destination>) =>
    setItem({ ...item, destination: { ...item.destination, ...patch } });
  const provider = connections.find((p) => p.id === item.providerId);
  const environmentChoices = (
    provider ? providerMappings(provider) : []
  ).flatMap((m) => {
    const env = access?.environments.find((e) => e.id === m.environmentId);
    return env && m.providerEnvironment
      ? [{ value: env.id, label: env.name, remote: m.providerEnvironment }]
      : [];
  });
  const mapped = environmentChoices.find(
    (e) => e.value === item.destination.environmentId,
  );
  const [verification, setVerification] = useState("");
  async function verify() {
    if (busy) return;
    setBusy(true);
    setVerification("");
    setError("");
    try {
      const result = await send<{ result: string }>(
        references + "/" + item.id + "/test",
        "POST",
        { revision: item.revision },
      );
      setVerification(result.result);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!provider || !mapped || busy) return;
    setBusy(true);
    setError("");
    try {
      await send(
        references + (item.id ? "/" + item.id : ""),
        item.id ? "PUT" : "POST",
        {
          ...item,
          projectId: provider.projectId,
          providerEnvironment: mapped.remote,
        },
      );
      onSaved();
    } catch (failure) {
      setError(errorText(failure));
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
      <DialogContent
        className="secret-reference-dialog"
        dismissDirty={item !== initial}
        dismissLocked={busy}
      >
        <DialogHeader>
          <DialogTitle>{item.id ? "Edit" : "Add"} secret reference</DialogTitle>
          <DialogDescription>
            Only secret references are stored by Alauda. Secret values are
            retrieved at execution time.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit}>
          <DialogBody>
            <fieldset className="admin-stack secret-editor-fields" disabled={busy}>
              <section className="secret-section">
                <h3>Reference identity</h3>
                <div className="admin-form-row">
                  <Field
                    label="Display name"
                    value={item.name}
                    set={(v) => field("name", v)}
                    required
                    maxLength={100}
                  />
                  <Choice
                    label="Use as"
                    value={item.role}
                    choices={options("credential", "username")}
                    set={(v) => field("role", v)}
                  />
                </div>
              </section>
              <section className="secret-section">
                <h3>Provider and environment</h3>
                <div className="admin-form-row">
                  <Choice
                    label="Secret provider"
                    required
                    placeholder="Select provider"
                    value={item.providerId}
                    choices={connections.map((p) => ({
                      value: p.id,
                      label: p.name,
                    }))}
                    set={(id) =>
                      setItem({
                        ...item,
                        providerId: id,
                        projectId: "",
                        providerEnvironment: "",
                        destination: { ...item.destination, environmentId: "" },
                      })
                    }
                  />
                  <Choice
                    label="Alauda environment"
                    required
                    placeholder="Select mapped environment"
                    disabled={!provider}
                    value={item.destination.environmentId}
                    choices={environmentChoices}
                    set={(environmentId) => dest({ environmentId })}
                  />
                </div>
                {provider && (
                  <small className="admin-secondary">
                    {provider.name} · Project {provider.projectId}
                    {mapped && ` · ${mapped.label} → ${mapped.remote}`}
                  </small>
                )}
              </section>
              <section className="secret-section">
                <h3>Secret location</h3>
                {provider?.pathScope && provider.pathScope !== "/" && (
                  <small className="admin-secondary">
                    Allowed folder: {provider.pathScope}
                  </small>
                )}
                <div className="admin-form-row">
                  <Field
                    label="Secret path"
                    required
                    value={item.secretPath}
                    set={(v) => field("secretPath", v)}
                  />
                  <Field
                    label="Secret key"
                    required
                    value={item.secretName}
                    set={(v) => field("secretName", v)}
                  />
                </div>
              </section>
              <details className="secret-advanced" open={!item.id}>
                <summary>Authorized health check destination</summary>
                <div className="secret-section">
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
                      ([value, label]) => ({
                        value,
                        label,
                      }),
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
                </div>
              </details>
              <label className="alauda-choice">
                <input
                  type="checkbox"
                  className="alauda-checkbox"
                  checked={item.enabled}
                  onChange={(e) => field("enabled", e.target.checked)}
                />{" "}
                Enabled
              </label>
              {error && (
                <DialogFeedback title="Secret reference operation failed" message={error} />
              )}
              {!provider && (
                <p>
                  Select an enabled connection with a usable deployment profile.
                </p>
              )}
            </fieldset>
          </DialogBody>
          {item === initial && !error && verification && verification !== "Passed" && (
            <DialogFeedback title="Secret reference verification failed" message={verification} />
          )}
          <DialogFooter>
            {item === initial && !error && verification === "Passed" && (
              <span role="status">{verification}</span>
            )}
            <DialogCancel disabled={busy} onClick={onClose}>
              Cancel
            </DialogCancel>
            {item.id && canTest && (
              <Button
                variant="secondary"
                disabled={busy || item !== initial || !item.enabled}
                onClick={() => void verify()}
              >
                Test access
              </Button>
            )}
            <Button variant="primary" type="submit" disabled={busy || !mapped}>
              {item.id ? "Save changes" : "Add reference"}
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
        [
          "Environment mappings",
          providerMappings(item)
            .map((m) => m.environmentId + " → " + m.providerEnvironment)
            .join(", "),
        ],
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
export function SecretProviders({ refs = false }: { refs?: boolean } = {}) {
  const location = useAdministrationLocation();
  const query = new URLSearchParams(
    administrationRoute("settings", location).path.split("?")[1],
  );
  const [revision, refresh] = useState(0),
    [search, setSearch] = useState(""),
    [status, setStatus] = useState(""),
    [environment, setEnv] = useState(""),
    [providerFilter, filterProvider] = useState(query.get("provider") ?? ""),
    [editor, setEditor] = useState<Provider | Reference>(),
    [replacement, setReplacement] = useState<Provider>(),
    [removal, setRemoval] = useState<Provider>(),
    [message, setMessage] = useState(""),
    [now, setNow] = useState(Date.now),
    [guide, setGuide] = useState(query.get("guide") === "deployment"),
    [connectionTest, setConnectionTest] = useState<{result: ConnectionTest; provider: Provider}>(),
    [confirmation, setConfirmation] = useState<{
      title: string;
      detail: string;
      run: () => Promise<void>;
    }>(),
    [busy, setBusy] = useState(false);
  const [detail, setDetail] = useState<Provider | Reference>();
  function confirm(next: typeof confirmation) {
    setMessage("");
    setConfirmation(next);
  }
  const actionsTarget = useContext(ContextualActionsContext);
  const linkedProvider = query.get("provider") ?? "";
  useEffect(() => filterProvider(linkedProvider), [linkedProvider]);
  function closeGuide() {
    setGuide(false);
    if (query.has("guide")) {
      query.delete("guide");
      replaceAdministrationSearch(query);
    }
  }
  function clearFilters() {
    setSearch("");
    setStatus("");
    setEnv("");
    if (query.has("provider")) {
      query.delete("provider");
      replaceAdministrationSearch(query);
    }
    filterProvider("");
  }
  const access = useContext(PolicyAccess);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30000);
    return () => clearInterval(t);
  }, []);
  const profileList = useAdminData<{
      items: DeploymentProfile[];
      profiles: DeploymentProfile[];
      directProfiles?: DeploymentProfile[];
      status: string;
      resolutionEnabled?: boolean;
      capabilities: string[];
      credentialManagement?: CredentialManagementState;
    }>(providers + "/profiles", revision),
    caps = profileList.data?.capabilities ?? [],
    inventory = profileList.data?.profiles ?? profileList.data?.items ?? [],
    managed = profileList.data?.items ?? [],
    direct = profileList.data?.directProfiles ?? [],
    usable = [...managed, ...direct];
  const custody = profileList.data?.credentialManagement;
  const registration = custody?.registrationAvailable ?? direct.length > 0;
  const runtimeDirect = custody?.runtimeDirect === true;
  const resolutionEnabled = profileList.data?.resolutionEnabled;
  const providerUsable = (p: Provider) =>
    p.profileId === runtimeProfileId
      ? runtimeDirect && p.credentialStatus === "Configured"
      : usable.some((profile) => profile.id === p.profileId);
  const removalUsages = useAdminData<{ items: string[] }>(
    removal ? providers + "/" + removal.id + "/usages" : "",
  );
  const removalReferences = useAdminData<Page<Reference>>(
    removal
      ? references +
          "?" +
          new URLSearchParams({ provider: removal.id, pageSize: "8" })
      : "",
  );
  const p = useAdminPage<Provider>(
      refs ? "" : providers,
      { search, environment, status },
      revision,
    ),
    r = useAdminPage<Reference>(
      refs ? references : "",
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
    refs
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
  const eligible = connectionOptions.filter(
    (p) =>
      p.enabled &&
      !["Not configured", "Credentials unavailable"].includes(
        p.credentialStatus ?? "",
      ) &&
      providerUsable(p),
  );
  const url = refs ? references : providers,
    manage = caps.includes(
      refs ? "secrets.references.manage" : "secrets.providers.manage",
    );
  const reload = () => refresh((n) => n + 1);
  async function act(work: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setMessage("");
    try {
      await work();
      reload();
      setConfirmation(undefined);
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
          { label: "View details", onSelect: () => setDetail(item) },
          { label: "Edit", disabled: !manage, onSelect: () => setEditor(item) },
          {
            label: ref ? "Test access" : "Test connection",
            disabled:
              !manage ||
              !item.enabled ||
              busy ||
              (ref
                ? !caps.includes("secrets.use") || resolutionEnabled === false
                : !providerUsable(item)),
            onSelect: () =>
              void act(async () => {
                const res = await send<ConnectionTest>(path + "/test", "POST", {
                  revision: item.revision,
                });
                if (ref) setMessage(item.name + " · " + res.result);
                else setConnectionTest({result: res, provider: item});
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
                ...(item.credentialSource === "Direct"
                  ? [
                      {
                        label: "Replace credentials",
                        disabled:
                          !manage ||
                          busy ||
                          !registration ||
                          !(item.profileId === runtimeProfileId
                            ? runtimeDirect
                            : direct.some((p) => p.id === item.profileId)),
                        onSelect: () => setReplacement(item),
                      },
                      {
                        label: "Remove credentials",
                        destructive: true,
                        disabled:
                          !manage ||
                          busy ||
                          item.credentialStatus === "Not configured",
                        onSelect: () => {
                          setMessage("");
                          setRemoval(item);
                        },
                      },
                    ]
                  : []),
                {
                  label: "View references",
                  onSelect: () => {
                    navigateAdministration(
                      "settings",
                      "secret-references",
                      new URLSearchParams({ provider: item.id }).toString(),
                    );
                  },
                },
              ]),
          {
            label: item.enabled ? "Disable" : "Enable",
            disabled:
              !manage ||
              busy ||
              (!ref && !item.enabled && !providerUsable(item)),
            onSelect: () =>
              void act(async () => {
                await send(path, "PUT", {
                  ...(ref ? item : providerInput(item)),
                  enabled: !item.enabled,
                });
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
      {actionsTarget ? (
        <ContextualAction
          icon={Plus}
          label={refs ? "Add reference" : "Add provider"}
          disabled={!manage || busy || (refs && eligible.length === 0)}
          onClick={() => setEditor(refs ? newReference : newProvider)}
        />
      ) : (
        <Button
          className="secret-add-provider"
          variant="primary"
          disabled={!manage || busy || (refs && eligible.length === 0)}
          onClick={() => setEditor(refs ? newReference : newProvider)}
        >
          <Plus size={16} aria-hidden="true" />{" "}
          {refs ? "Add reference" : "Add provider"}
        </Button>
      )}
      <div className="admin-filters secret-filter-bar">
        <Field label="Search" value={search} set={setSearch} />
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
      {!refs &&
        custody &&
        (custody.keyStatus === "Recovery required" ||
          custody.reason === "CustodyUnavailable") && (
          <Alert tone="warning" title="Stored credentials are unavailable">
            Restore the encryption key or replace affected credentials through
            an authorized connection.{" "}
            <Button variant="link" asChild>
              <a href="/security/credential-management">
                View security settings
              </a>
            </Button>
          </Alert>
        )}
      {refs && connections.error && (
        <Alert tone="danger" title="Provider options unavailable">
          {connections.error}
        </Alert>
      )}
      {refs &&
      !r.loading &&
      !r.error &&
      !connections.loading &&
      !connections.error &&
      !profileList.loading &&
      !profileList.error &&
      r.data?.items.length === 0 &&
      !search &&
      !environment &&
      !status &&
      !providerFilter ? (
        <div className="secret-empty">
          <InfisicalMark />
          <h3>
            {eligible.length
              ? "No secret references yet"
              : "Connect a secret provider first"}
          </h3>
          {!eligible.length && (
            <Button
              variant="secondary"
              onClick={() =>
                navigateAdministration("settings", "secret-providers")
              }
            >
              Configure a secret provider
            </Button>
          )}
        </div>
      ) : refs ? (
        <>
          <AdminTable
            label="Secret references"
            columns={[
              "Reference",
              "Provider",
              "Environment",
              "Secret path",
              "Secret key",
              "Status",
              "Actions",
            ]}
            loading={r.loading}
            error={r.error}
            rows={(r.data?.items ?? []).map((i) => [
              i.name,
              connectionOptions.find((p) => p.id === i.providerId)?.name ??
                i.providerId,
              env(i.destination.environmentId),
              i.secretPath,
              i.secretName,
              <State
                value={
                  !i.enabled
                    ? "Disabled"
                    : connectionOptions.some(
                          (p) =>
                            p.id === i.providerId &&
                            (!p.enabled || !providerUsable(p)),
                        )
                      ? "Unavailable"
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
      ) : !p.loading &&
        !p.error &&
        p.data?.items.length === 0 &&
        !search &&
        !environment &&
        !status ? (
        <div className="secret-empty">
          <InfisicalMark />
          <h3>No secret providers configured</h3>
          <p>Add Infisical and configure its credentials in Alauda.</p>
        </div>
      ) : (
        <>
          <AdminTable
            label="Secret providers"
            empty="No providers match these filters."
            columns={[
              "Provider",
              "Project",
              "Environments",
              "Authentication",
              "Status",
              "Last verification",
              "Actions",
            ]}
            loading={p.loading}
            error={p.error}
            rows={(p.data?.items ?? []).map((i) => [
              <span className="secret-provider-cell">
                <InfisicalMark />
                <span className="secret-name">
                  <strong>{i.name}</strong>
                  <small className="secret-clip" title={i.endpoint}>
                    {i.endpoint}
                  </small>
                </span>
              </span>,
              i.projectId,
              <div className="secret-env-labels">
                {providerMappings(i)
                  .slice(0, 3)
                  .map((m) => (
                    <span key={m.environmentId}>{env(m.environmentId)}</span>
                  ))}
                {providerMappings(i).length > 3 && (
                  <span
                    title={providerMappings(i)
                      .slice(3)
                      .map((m) => env(m.environmentId))
                      .join(", ")}
                  >
                    +{providerMappings(i).length - 3}
                  </span>
                )}
              </div>,
              <span className="secret-name">
                <strong>
                  {i.authenticationMethod === "TokenAuth"
                    ? "Token Auth"
                    : "Universal Auth"}
                </strong>
                <small>
                  {i.credentialSource === "Direct"
                    ? "Application-managed"
                    : "Deployment-managed"}
                </small>
              </span>,
              <State value={i.enabled ? "Enabled" : "Disabled"} />,
              <div className="secret-name">
                <State value={providerStatus(i, now)} />
                <small
                  title={
                    "Last successful verification · " + date(i.lastSuccessfulAt)
                  }
                >
                  {i.lastVerifiedAt
                    ? date(i.lastVerifiedAt) +
                      " · " +
                      Math.max(
                        0,
                        Math.floor(
                          (now - Date.parse(i.lastVerifiedAt)) / 60000,
                        ),
                      ) +
                      " min ago"
                    : "—"}
                </small>
              </div>,
              menu(i),
            ])}
          />
          {p.pagination}
        </>
      )}
      {!(refs ? r.loading || r.error : p.loading || p.error) &&
        (refs ? r.data : p.data)?.items.length === 0 &&
        (search || environment || status || providerFilter) && (
          <Button variant="link" onClick={clearFilters}>
            Clear filters
          </Button>
        )}
      {detail && (
        <SecretDetails
          item={detail}
          audit={caps.includes("security.audit.read")}
          close={() => setDetail(undefined)}
        />
      )}
      {editor &&
        ("profileId" in editor ? (
          <ProviderEditor
            initial={editor}
            profiles={managed}
            directProfiles={direct}
            runtimeDirect={runtimeDirect}
            registrationAvailable={registration}
            registrationExplanation={registrationExplanation(custody?.reason)}
            suspended={guide}
            inventory={inventory}
            profileError={profileList.error}
            loading={profileList.loading}
            environments={access?.environments ?? []}
            onGuide={() => setGuide(true)}
            onClose={() => setEditor(undefined)}
            onSaved={() => {
              setEditor(undefined);
              reload();
            }}
          />
        ) : (
          <ReferenceEditor
            canTest={
              caps.includes("secrets.use") &&
              manage &&
              resolutionEnabled !== false
            }
            initial={editor}
            connections={eligible}
            onClose={() => setEditor(undefined)}
            onSaved={() => {
              setEditor(undefined);
              reload();
            }}
          />
        ))}
      {guide && <ProviderSetupGuide close={closeGuide} />}
      {replacement && (
        <ProviderEditor
          initial={replacement}
          profiles={managed}
          directProfiles={direct}
          runtimeDirect={runtimeDirect}
          inventory={inventory}
          registrationAvailable={registration}
          loading={profileList.loading}
          environments={access?.environments ?? []}
          replaceOnly
          onGuide={() => setGuide(true)}
          onClose={() => setReplacement(undefined)}
          onSaved={() => {
            setReplacement(undefined);
            setMessage("Provider credentials replaced.");
            reload();
          }}
        />
      )}
      {removal && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) setRemoval(undefined);
          }}
        >
          <DialogContent size="sm" dismissLocked={busy}>
            <DialogHeader>
              <DialogTitle>Remove stored credentials?</DialogTitle>
              <DialogDescription>
                The provider will no longer be able to authenticate using its
                stored credentials.
              </DialogDescription>
            </DialogHeader>
            <DialogBody>
              <p>
                {removal.referenceCount ?? 0} secret references will be
                preserved.
              </p>
              {removalReferences.data?.items.length ? (
                <p>
                  Affected references:{" "}
                  {removalReferences.data.items
                    .map((ref) => ref.name)
                    .join(", ")}
                  {removalReferences.data.nextPageToken && (
                    <>
                      {" "}
                      ·{" "}
                      <a
                        href={
                          "/settings/secret-references?provider=" +
                          encodeURIComponent(removal.id)
                        }
                        target="_blank"
                        rel="noopener"
                      >
                        View all references
                      </a>
                    </>
                  )}
                </p>
              ) : null}
              {(removalUsages.loading || removalReferences.loading) && (
                <p role="status">
                  Loading affected references and health checks…
                </p>
              )}
              {(removalUsages.error || removalReferences.error) && (
                <Alert title="Unable to load dependencies" tone="danger">
                  {removalUsages.error || removalReferences.error}
                </Alert>
              )}
              {removalUsages.data && (
                <p>
                  Dependent health checks:{" "}
                  {removalUsages.data.items.slice(0, 8).join(", ") || "None"}
                  {removalUsages.data.items.length > 8 &&
                    ` and ${removalUsages.data.items.length - 8} more`}
                </p>
              )}
              {removal.enabled && (
                <p>
                  Disable this provider before removing credentials, or switch
                  it to deployment credentials in Edit.
                </p>
              )}
              {message && <DialogFeedback title="Operation failed" message={message} />}
            </DialogBody>
            <DialogFooter>
              <DialogCancel
                disabled={busy}
                onClick={() => setRemoval(undefined)}
              >
                Cancel
              </DialogCancel>
              <Button
                variant="danger"
                disabled={
                  busy ||
                  removal.enabled ||
                  !removalUsages.data ||
                  !removalReferences.data
                }
                onClick={() =>
                  void act(async () => {
                    await send(
                      providers + "/" + removal.id + "/credentials",
                      "DELETE",
                      { revision: removal.revision, confirmed: true },
                    );
                    setRemoval(undefined);
                    setMessage("Stored credentials removed.");
                  })
                }
              >
                Remove credentials
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {connectionTest && (
        <DetailDrawer
          title="Connection details"
          close={() => setConnectionTest(undefined)}
        >
          <ConnectionDetails result={connectionTest.result} />
          {connectionTest.result.blockedEnvironmentIds?.length ? (
            <ProviderPolicyFeedback
              blocked={connectionTest.result.blockedEnvironmentIds}
              environments={access?.environments ?? []}
              endpoint={connectionTest.provider.endpoint}
              runtime={connectionTest.provider.profileId === runtimeProfileId}
              diagnostics={connectionTest.result.policyDiagnostics?.map(d => `${access?.environments.find(e => e.id === d.environmentId)?.name ?? d.environmentId}: ${d.reasonCode}. ${d.message} ${d.configurationProperty ?? ""} ${d.matchedRuleId ?? ""} ${d.resolvedAddress ? `Resolved: ${d.resolvedAddress}.` : ""} ${d.policyVersion ? `Policy revision ${d.policyVersion}.` : ""}`)}
            />
          ) : verificationState(connectionTest.result.result) === "Failed" ? (
            <DialogFeedback title="Connection test failed" message={connectionTest.result.recommendedAction} />
          ) : null}
        </DetailDrawer>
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
            {message && <DialogFeedback title="Operation failed" message={message} />}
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
