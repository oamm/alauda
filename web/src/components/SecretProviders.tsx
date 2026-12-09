import { Plus } from "lucide-react";
import {
  administrationRoute,
  navigateAdministration,
  replaceAdministrationSearch,
  useAdministrationLocation,
} from "./AdministrationLayout";
import { useContext, useEffect, useState } from "react";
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
import { secretsPath as references, type RegisteredSecret } from "./Secrets";
function providerStatus(p: Provider, now: number) {
  return p.lastVerifiedAt && now - Date.parse(p.lastVerifiedAt) <= 300000
    ? verificationState(p.verification)
    : "Not verified";
}

function SecretDetails({
  item,
  audit,
  close,
}: {
  item: Provider;
  audit: boolean;
  close: () => void;
}) {
  const usage = useAdminData<{ items: string[] }>(
    providers + "/" + item.id + "/usages",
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
  const values = [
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
export function SecretProviders() {
  const location = useAdministrationLocation();
  const query = new URLSearchParams(
    administrationRoute("settings", location).path.split("?")[1],
  );
  const [revision, refresh] = useState(0),
    [search, setSearch] = useState(""),
    [status, setStatus] = useState(""),
    [environment, setEnv] = useState(""),
    [editor, setEditor] = useState<Provider>(),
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
  const [detail, setDetail] = useState<Provider>();
  function confirm(next: typeof confirmation) {
    setMessage("");
    setConfirmation(next);
  }
  const actionsTarget = useContext(ContextualActionsContext);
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
  const providerUsable = (p: Provider) =>
    p.profileId === runtimeProfileId
      ? runtimeDirect && p.credentialStatus === "Configured"
      : usable.some((profile) => profile.id === p.profileId);
  const removalUsages = useAdminData<{ items: string[] }>(
    removal ? providers + "/" + removal.id + "/usages" : "",
  );
  const removalReferences = useAdminData<Page<RegisteredSecret>>(
    removal
      ? references +
          "?" +
          new URLSearchParams({ provider: removal.id, pageSize: "8" })
      : "",
  );
  const p = useAdminPage<Provider>(providers, { search, environment, status }, revision);
  const manage = caps.includes("secrets.providers.manage");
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
  function menu(item: Provider) {
    const path = providers + "/" + item.id;
      return (
      <ActionMenu
        label={"Actions for " + item.name}
        items={[
          { label: "View details", onSelect: () => setDetail(item) },
          { label: "Edit", disabled: !manage, onSelect: () => setEditor(item) },
          {
            label: "Test connection",
            disabled:
              !manage ||
              !item.enabled ||
              busy || !providerUsable(item),
            onSelect: () =>
              void act(async () => {
                const res = await send<ConnectionTest>(path + "/test", "POST", {
                  revision: item.revision,
                });
                setConnectionTest({result: res, provider: item});
              }),
          },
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
                  label: "View secrets",
                  onSelect: () => {
                    navigateAdministration(
                      "settings",
                      "secrets",
                      new URLSearchParams({ provider: item.id }).toString(),
                    );
                  },
                },
          {
            label: item.enabled ? "Disable" : "Enable",
            disabled:
              !manage ||
              busy ||
              (!item.enabled && !providerUsable(item)),
            onSelect: () =>
              void act(async () => {
                await send(path, "PUT", {
                  ...providerInput(item),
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
          label="Add provider"
          disabled={!manage || busy}
          onClick={() => setEditor(newProvider)}
        />
      ) : (
        <Button
          className="secret-add-provider"
          variant="primary"
          disabled={!manage || busy}
          onClick={() => setEditor(newProvider)}
        >
          <Plus size={16} aria-hidden="true" />{" "}
          Add provider
        </Button>
      )}
      <div className="admin-filters secret-filter-bar">
        <Field label="Search" value={search} set={setSearch} />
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
      {message && <p role="status">{message}</p>}
      {custody &&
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
      {!p.loading &&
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
      {!p.loading && !p.error && p.data?.items.length === 0 &&
        (search || environment || status) && (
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
      {editor && (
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
        )}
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
                          "/settings/secrets?provider=" +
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
