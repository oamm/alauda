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
} from "./ui";
import { restRequest } from "../api";

import {
  InfisicalMark,
  ProviderSetupGuide,
  type DeploymentProfile,
} from "./SecretProviderSetup";
import {
  ConnectionDetails,
  connectionState,
  newProvider,
  ProviderEditor,
  providers,
  providerHosting,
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
function providerStatus(
  p: Provider,
  now: number,
  profiles: DeploymentProfile[],
) {
  if (!p.enabled) return "Disabled";
  const profile = profiles.find((row) => row.id === p.profileId);
  if (!profile) return "Invalid configuration";
  if (!profile.usable) return profile.status;
  if (!p.lastVerifiedAt || now - Date.parse(p.lastVerifiedAt) > 300000)
    return "Not verified";
  return connectionState(p.verification ?? "");
}

function ReferenceEditor({
  initial,
  connections,
  onClose,
  onSaved,
}: {
  initial: Reference;
  connections: Provider[];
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
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!provider || busy) return;
    setBusy(true);
    setError("");
    try {
      await send(
        references + (item.id ? "/" + item.id : ""),
        item.id ? "PUT" : "POST",
        item,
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
      <DialogContent dismissDirty={item !== initial} dismissLocked={busy}>
        <DialogHeader>
          <DialogTitle>{item.id ? "Edit" : "Add"} secret reference</DialogTitle>
          <DialogDescription>
            Only secret references are stored by Alauda. Secret values are
            retrieved at execution time.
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
                    providerEnvironment: p.providerEnvironment ?? "",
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
                  label="Infisical environment"
                  disabled={!!provider?.providerEnvironment}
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
                choices={Object.entries(operations).map(([value, label]) => ({
                  value,
                  label,
                }))}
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
                <Alert title="Configuration error" tone="danger">
                  {error}
                </Alert>
              )}
              {!provider && (
                <p>
                  Select an enabled connection with a usable deployment profile.
                </p>
              )}
            </div>
          </DialogBody>
          <DialogFooter>
            <DialogCancel disabled={busy} onClick={onClose}>
              Cancel
            </DialogCancel>
            <Button
              variant="primary"
              type="submit"
              disabled={busy || !provider}
            >
              Save reference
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
        [
          "Infisical environment",
          item.providerEnvironment || "Selected per reference",
        ],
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
    [message, setMessage] = useState(""),
    [now, setNow] = useState(Date.now),
    [guide, setGuide] = useState(query.get("guide") === "deployment"),
    [connectionTest, setConnectionTest] = useState<ConnectionTest>(),
    [confirmation, confirm] = useState<{
      title: string;
      detail: string;
      run: () => Promise<void>;
    }>(),
    [busy, setBusy] = useState(false);
  const [detail, setDetail] = useState<Provider | Reference>();
  const [typeFilter, setTypeFilter] = useState("");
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
    setTypeFilter("");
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
      capabilities: string[];
    }>(providers + "/profiles", revision),
    caps = profileList.data?.capabilities ?? [],
    inventory = profileList.data?.profiles ?? profileList.data?.items ?? [],
    managed = profileList.data?.items ?? [],
    direct = profileList.data?.directProfiles ?? [],
    usable = [...managed, ...direct];
  const p = useAdminPage<Provider>(
      refs ? "" : providers,
      { search, environment, status, type: typeFilter },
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
    (p) => p.enabled && usable.some((profile) => profile.id === p.profileId),
  );
  const url = refs ? references : providers,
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
          { label: "View details", onSelect: () => setDetail(item) },
          { label: "Edit", disabled: !manage, onSelect: () => setEditor(item) },
          {
            label: ref ? "Test access" : "Test connection",
            disabled:
              !manage ||
              !item.enabled ||
              busy ||
              (ref
                ? !caps.includes("secrets.use")
                : !usable.some((p) => p.id === item.profileId)),
            onSelect: () =>
              void act(async () => {
                const res = await send<ConnectionTest>(path + "/test", "POST", {
                  revision: item.revision,
                });
                if (ref) setMessage(item.name + " · " + res.result);
                else setConnectionTest(res);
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
              (!ref &&
                !item.enabled &&
                !usable.some((p) => p.id === item.profileId)),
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
      {refs && (
        <p className="admin-secondary">
          Secret values are retrieved at execution time.
        </p>
      )}
      <div className="admin-filters secret-filter-bar">
        <Field label="Search" value={search} set={setSearch} />
        {!refs && (
          <Choice
            label="Provider type"
            placeholder="All types"
            value={typeFilter}
            set={setTypeFilter}
            choices={options("Infisical")}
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
          className="secret-add-provider"
          variant="primary"
          disabled={!manage || busy || (refs && eligible.length === 0)}
          onClick={() => setEditor(refs ? newReference : newProvider)}
        >
          <Plus size={16} aria-hidden="true" />{" "}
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
          {eligible.length ? (
            <Button
              variant="primary"
              disabled={!manage}
              onClick={() => setEditor(newReference)}
            >
              Add reference
            </Button>
          ) : (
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
              "Destination",
              "Used by",
              "Status",
              "Actions",
            ]}
            loading={r.loading}
            error={r.error}
            rows={(r.data?.items ?? []).map((i) => [
              <span className="secret-name">
                <strong>{i.name}</strong>
                <small
                  className="secret-clip"
                  title={i.secretPath + " / " + i.secretName}
                >
                  {i.secretPath} / {i.secretName}
                </small>
              </span>,
              <span className="secret-name">
                <strong>
                  {connectionOptions.find((p) => p.id === i.providerId)?.name ||
                    "Infisical"}
                </strong>
                <small>{i.providerEnvironment}</small>
              </span>,
              <span
                className="secret-clip"
                title={i.destination.host + ":" + i.destination.port}
              >
                {i.destination.host}:{i.destination.port}
              </span>,
              i.usedBy ?? 0,
              <State
                value={
                  !i.enabled
                    ? "Disabled"
                    : connectionOptions.some(
                          (p) =>
                            p.id === i.providerId &&
                            (!p.enabled ||
                              !usable.some(
                                (profile) => profile.id === p.profileId,
                              )),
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
        !status &&
        !typeFilter ? (
        <div className="secret-empty">
          <InfisicalMark />
          <h3>No secret providers configured</h3>
          <p>
            Connect an external secret manager to enable authenticated health
            checks.
          </p>
          {!profileList.loading && !profileList.error && !usable.length && (
            <p>
              No usable deployment authentication profiles.{" "}
              <Button variant="link" onClick={() => setGuide(true)}>
                Configuration guide
              </Button>
            </p>
          )}
          <div className="secret-actions">
            <Button
              variant="primary"
              disabled={!manage}
              onClick={() => setEditor(newProvider)}
            >
              Add provider
            </Button>
          </div>
        </div>
      ) : (
        <>
          <AdminTable
            label="Secret providers"
            empty="No providers match these filters."
            columns={[
              "Provider",
              "Authentication",
              "Environment",
              "Scope",
              "References",
              "Status",
              "Last verified",
              "Actions",
            ]}
            loading={p.loading}
            error={p.error}
            rows={(p.data?.items ?? []).map((i) => [
              <span className="secret-provider-cell">
                <InfisicalMark />
                <span className="secret-name">
                  <strong>{i.name}</strong>
                  <small className="secret-clip" title={i.description}>
                    {i.description ||
                      "Infisical " + providerHosting(i.endpoint)}
                  </small>
                </span>
              </span>,
              <span className="secret-name">
                <strong>
                  {i.authenticationMethod === "TokenAuth"
                    ? "Token Auth"
                    : "Universal Auth"}
                </strong>
                <small>
                  {i.credentialSource === "Direct"
                    ? "Configured credentials"
                    : "Deployment credentials"}
                </small>
              </span>,
              env(i.environmentId),
              "Alauda Core",
              i.referenceCount ?? 0,
              <State
                value={
                  i.enabled && profileList.loading
                    ? "Not verified"
                    : i.enabled && profileList.error
                      ? "Unavailable"
                      : providerStatus(i, now, inventory)
                }
              />,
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
      {!(refs ? r.loading || r.error : p.loading || p.error) &&
        (refs ? r.data : p.data)?.items.length === 0 &&
        (search || environment || status || typeFilter || providerFilter) && (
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
      {connectionTest && (
        <DetailDrawer
          title="Connection details"
          close={() => setConnectionTest(undefined)}
        >
          <ConnectionDetails result={connectionTest} />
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
