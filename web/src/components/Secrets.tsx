import { useContext, useEffect, useRef, useState, type FormEvent } from "react";
import { Cloud, KeyRound, LockKeyhole, Plus } from "lucide-react";
import {
  AdminTable, Choice, Field, Metrics, options, send, settingsURL, useAdminData, useAdminPage, errorText,
} from "./AdministrationUI";
import { PolicyAccess } from "./NetworkSecurity";
import { providers, providerMappings, type Provider } from "./SecretProviderEditor";
import { readSecretScope, scopeLabel, SecretEnvironmentScope, secretScopeInput, type SecretScope, type ScopeSelection } from "./SecretEnvironmentScope";
import { useAdministrationLocation } from "./AdministrationLayout";
import { SecretCacheDetails, SecretCaching, secretCachePath, type SecretCachePolicy } from "./SecretCaching";
import { formatDuration } from "../utils/format";
import {
  ActionMenu, Alert, Button, ContextualAction, Dialog, DialogBody, DialogCancel, DialogContent,
  DialogDescription, DialogFeedback, DialogFooter, DialogHeader, DialogTitle, FormField,
  Input, PasswordInput, Switch, Textarea,
  StatusIndicator,
} from "./ui";

export const secretsPath = settingsURL + "/secret-references";

export type RegisteredSecret = {
  id: string;
  name: string;
  description?: string;
  source: "Local" | "External";
  providerId?: string;
  providerName?: string;
  providerEnvironmentIds?: string[];

  secretPath?: string;
  secretName?: string;
  enabled: boolean;
  reusable?: boolean;
  revision: number;
  cacheTTLSeconds?: number;
  usedBy?: number;
} & SecretScope;

type SecretVerification = {
  result: string;
  message?: string;
  source?: string;
  resolution?: string;
  durationMs?: number;
  maskedValue?: string;
};

function VerificationResult({ result }: { result: SecretVerification }) {
  const passed = result.result === "Available" || result.result === "Passed";
  const container = useRef<HTMLDivElement>(null);
  useEffect(() => container.current?.scrollIntoView?.({ block: "nearest" }), [result]);
  return <div ref={container}><Alert tone={passed ? "success" : "danger"} title={passed ? result.resolution === "Supplied value" ? "Value validated" : "Resolved successfully" : result.message || result.result}>
    <div className="flex flex-wrap gap-x-3 gap-y-1">
      {result.maskedValue && <span>Value {result.maskedValue}</span>}
      {result.source && <span>{result.source}</span>}
      {passed && result.resolution && <span>{result.resolution}</span>}
      {result.durationMs !== undefined && <span>{result.durationMs} ms</span>}
    </div>
  </Alert></div>;
}

function externalScopeLabel(secret: RegisteredSecret) {
  return secret.source === "External" ? "Provider-mapped environments" : "All environments";
}

function secretDefinitionInput(secret: RegisteredSecret, scope = readSecretScope(secret)) {
  return {
    name: secret.name, description: secret.description, source: secret.source,
    ...secretScopeInput(scope), enabled: secret.enabled, revision: secret.revision,
    ...(secret.source === "External" ? {
      providerId: secret.providerId, secretPath: secret.secretPath, secretName: secret.secretName, cacheTTLSeconds: secret.cacheTTLSeconds,
    } : {}),
  };
}

export function SecretSource({ source }: { source: RegisteredSecret["source"] }) {
  const Icon = source === "Local" ? LockKeyhole : Cloud;
  return <span className="inline-flex items-center gap-2 whitespace-nowrap"><Icon className="shrink-0" size={14} aria-hidden="true" />{source}</span>;
}

export function SecretEditor({ initial, initialScope, onClose, onSaved }: {
  initial?: RegisteredSecret;
  initialScope?: SecretScope;
  onClose: () => void;
  onSaved: (secret: RegisteredSecret) => void;
}) {
  const access = useContext(PolicyAccess);
  const [draft, update] = useState<RegisteredSecret>(initial ?? {
    id: "", name: "", source: "Local", revision: 0,
    enabled: true, secretPath: "/", reusable: true,
  });
  const [scope, setScope] = useState(() => readSecretScope(initial ?? initialScope));
  const [value, setValue] = useState("");
  const [replace, setReplace] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testEnvironment, setTestEnvironment] = useState("");
  const [verification, setVerification] = useState<SecretVerification>();
  const [testError, setTestError] = useState("");
  const busy = saving || testing;
  const [error, setError] = useState("");
  const external = draft.source === "External";
  const cachePolicy = useAdminData<SecretCachePolicy>(external ? secretCachePath : "").data;
  const cacheMode = draft.cacheTTLSeconds === undefined ? "inherit" : draft.cacheTTLSeconds === 0 ? "disabled" : "custom";
  const inheritedTTL = cachePolicy?.enabled ? cachePolicy.defaultTTLSeconds : 0;
  const providerPage = useAdminPage<Provider>(external ? providers : "", {});
  const provider = providerPage.data?.items.find((item) => item.id === draft.providerId);
  const mappedEnvironments = provider ? providerMappings(provider).map(({ environmentId }) => environmentId) :
    draft.providerId === initial?.providerId ? initial?.providerEnvironmentIds : undefined;
  const environments = (access?.environments ?? []).filter((item) =>
    !external || !mappedEnvironments || mappedEnvironments.includes(item.id) || scope.ids.includes(item.id),
  );
  const testEnvironments = environments.filter(({ id, enabled }) => enabled &&
    (scope.mode === "all" || scope.ids.includes(id)) &&
    (!external || !mappedEnvironments || mappedEnvironments.includes(id)));
  const editedScope = initial && [...scope.ids].sort().join() !== [...readSecretScope(initial).ids].sort().join();
  const valueNeeded = !external && (!initial || replace || editedScope);
  const dependency = useAdminData<{ groups?: string[]; checks?: { id: string; name: string }[] }>(
    initial?.usedBy && editedScope ? secretsPath + "/" + initial.id + "/usages" : "",
  ).data;
  const scopeInvalid = scope.mode === "selected" && (!scope.ids.length || scope.ids.some((id) =>
    !environments.some((item) => item.id === id && item.enabled) || external && mappedEnvironments && !mappedEnvironments.includes(id),
  ));
  function clearTest() {
    setVerification(undefined);
    setTestError("");
  }
  const patch = (change: Partial<RegisteredSecret>) => {
    clearTest();
    update((current) => ({ ...current, ...change }));
  };
  const body = {
    ...secretDefinitionInput(draft, scope),
    ...(valueNeeded ? { value } : {}),
  };
  const verificationEnvironment = scope.ids.length === 1 ? scope.ids[0] :
    testEnvironments.some(({ id }) => id === testEnvironment) ? testEnvironment :
    testEnvironments.length === 1 ? testEnvironments[0].id : "";
  async function verify() {
    setTesting(true);
    clearTest();
    try {
      const persisted = initial && !replace && !editedScope &&
        draft.enabled === initial.enabled && draft.providerId === initial.providerId &&
        draft.secretPath === initial.secretPath && draft.secretName === initial.secretName;
      setVerification(await (persisted
        ? send<SecretVerification>(secretsPath + "/" + initial.id + "/test", "POST", {
            revision: initial.revision, environmentId: verificationEnvironment,
          })
        : send<SecretVerification>(secretsPath + "/test", "POST", { ...body, id: draft.id, testEnvironmentId: verificationEnvironment })));
    } catch (failure) {
      setTestError(errorText(failure));
    } finally {
      setTesting(false);
    }
  }
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || scopeInvalid || (valueNeeded && !value)) return;
    if (external && !draft.providerId) {
      setError("Select a secret provider.");
      return;
    }
    setSaving(true);
    setError("");
    try {
      const saved = await send<RegisteredSecret>(
        draft.id ? secretsPath + "/" + draft.id : secretsPath,
        draft.id ? "PUT" : "POST",
        body,
      );
      setValue("");
      onSaved(saved);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setSaving(false);
    }
  }
  return <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
    <DialogContent size="md" dismissLocked={busy}>
      <form className="contents" onSubmit={save}>
        <DialogHeader>
          <DialogTitle>{initial ? "Edit secret" : "Create secret"}</DialogTitle>
          <DialogDescription>{initial ? initial.name : "Register a reusable secret."}</DialogDescription>
        </DialogHeader>
        <DialogBody><fieldset disabled={busy} className="grid gap-3">
          {error && <DialogFeedback title="Unable to save secret" message={error} />}
          <div className="admin-filters items-start">
            <FormField label="Name"><Input maxLength={100} required value={draft.name} onChange={(event) => patch({ name: event.target.value })} /></FormField>
            <Choice label="Secret source" value={draft.source} disabled={!!initial} choices={options("Local", "External")} set={(source) => {
            setValue("");
              patch({ source: source as RegisteredSecret["source"] });
            }} />
          </div>
          <FormField label="Description"><Textarea rows={2} maxLength={500} value={draft.description ?? ""} onChange={(event) => patch({ description: event.target.value })} /></FormField>
          {external && <>
            <Choice label="Secret provider" placeholder="Select a provider" value={draft.providerId ?? ""}
              choices={[
                ...(draft.providerId && !provider ? [{ value: draft.providerId, label: draft.providerName || draft.providerId }] : []),
                ...providerPage.data?.items.map(({ id, name }) => ({ value: id, label: name })) ?? [],
              ]} set={(providerId) => patch({ providerId })} />
            {(providerPage.offset > 0 || providerPage.data?.nextPageToken) && providerPage.pagination}
            {providerPage.error && <Alert tone="danger" title="Providers unavailable">{providerPage.error}</Alert>}
          </>}
          <SecretEnvironmentScope scope={scope} environments={environments} disabled={busy}
            change={(next: ScopeSelection) => {
              if (initial && !external) setReplace(true);
              clearTest();
              setScope(next);
            }} />
          {editedScope && !!initial?.usedBy && <Alert tone="warning" title="This secret has dependencies">
            Detach the dependencies before changing its environment scope.
            {dependency && <ul>{[...(dependency.groups ?? []), ...(dependency.checks ?? []).map(({ name }) => name)]
              .map((name, index) => <li key={index}>{name}</li>)}</ul>}
          </Alert>}
          {external ? <>
            {provider && <p className="admin-secondary">Provider environments are set by {provider.name} mappings.</p>}
            <FormField label="Secret path"><Input value={draft.secretPath ?? "/"} required maxLength={300} onChange={(event) => patch({ secretPath: event.target.value })} /></FormField>
            <FormField label="Secret key"><Input value={draft.secretName ?? ""} required maxLength={128} onChange={(event) => patch({ secretName: event.target.value })} /></FormField>
            <Choice label="Cache policy" value={cacheMode} choices={[
              { value: "inherit", label: `Inherit global policy${cachePolicy ? ` (${inheritedTTL ? formatDuration(inheritedTTL) : "disabled"})` : ""}` },
              { value: "custom", label: "Custom expiration" },
              { value: "disabled", label: "Do not cache" },
            ]} set={(mode) => patch({ cacheTTLSeconds: mode === "inherit" ? undefined : mode === "disabled" ? 0 : inheritedTTL || 300 })} />
            {cacheMode === "custom" && <FormField label="Cache TTL (seconds)">
              <Input type="number" min={1} max={86400} required value={Number.isNaN(draft.cacheTTLSeconds) ? "" : draft.cacheTTLSeconds}
                onChange={(event) => patch({ cacheTTLSeconds: event.target.valueAsNumber })} />
            </FormField>}
          </> : <>
            {initial && <FormField label="Replace stored value">
              <Switch checked={replace || !!editedScope} disabled={!!editedScope} onCheckedChange={(checked) => { setReplace(checked); setValue(""); clearTest(); }} />
            </FormField>}
            {valueNeeded && <FormField label="Secret value" hint="The value is encrypted and can be replaced after saving.">
              <PasswordInput autoComplete="new-password" value={value} required maxLength={8192} onChange={(event) => { setValue(event.target.value); clearTest(); }} />
            </FormField>}
          </>}
          <FormField label="Enabled"><Switch checked={draft.enabled} onCheckedChange={(enabled) => patch({ enabled })} /></FormField>
          {external && testEnvironments.length > 1 && <Choice label="Test environment"
            value={verificationEnvironment} placeholder="Select an environment"
            set={(id) => { setTestEnvironment(id); clearTest(); }}
            choices={testEnvironments.map(({ id, name }) => ({ value: id, label: name }))} />}
          {verification && <VerificationResult result={verification} />}
          {testError && <DialogFeedback title="Secret verification failed" message={testError} />}
        </fieldset></DialogBody>
        <DialogFooter>
          <DialogCancel disabled={busy}>Cancel</DialogCancel>
          <Button loading={testing} disabled={busy || scopeInvalid || (external ? !draft.providerId || !draft.secretName || !verificationEnvironment : valueNeeded && !value)}
            onClick={() => void verify()}>Test secret</Button>
          <Button type="submit" variant="primary" disabled={busy || scopeInvalid || !!(editedScope && initial?.usedBy)} loading={saving}>{initial ? "Save changes" : "Create secret"}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

function SecretAction({ secret, operation, onClose, onSaved }: {
  secret: RegisteredSecret;
  operation: "test" | "uses" | "toggle" | "delete";
  onClose: () => void;
  onSaved: () => void;
}) {
  const access = useContext(PolicyAccess);
  const provider = useAdminData<{ items: Provider[] }>(operation === "test" && secret.source === "External" ? providers + "?pageSize=100" : "");
  const connection = provider.data?.items.find(({ id }) => id === secret.providerId);
  const mappings = connection ? providerMappings(connection) : [];
  const scope = readSecretScope(secret);
  const [environment, setEnvironment] = useState(scope.ids.length === 1 ? scope.ids[0] : "");
  const [result, setResult] = useState<SecretVerification>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [cacheRevision, refreshCache] = useState(0);
  const base = secretsPath + "/" + secret.id;
  const usage = useAdminData<{
    items: string[];
    groups?: string[];
    checks?: { id: string; name: string; service: string; environment: string }[];
  }>(operation === "test" ? "" : base + "/usages");
  const groups = usage.data?.groups ?? [];
  const usedBy = (usage.data?.items.length ?? 0) + groups.length;
  const removing = operation === "delete";
  const testing = operation === "test";
  const external = secret.source === "External";
  const changing = operation === "toggle" || removing;
  const label = testing ? "Test secret" : operation === "uses" ? "Secret dependencies" :
    removing ? "Delete secret" : secret.enabled ? "Disable secret" : "Enable secret";
  async function run() {
    setBusy(true);
    setError("");
    try {
      if (testing) {
        setResult(await send<SecretVerification>(base + "/test", "POST", { revision: secret.revision, environmentId: environment }));
      } else {
        await send(base, removing ? "DELETE" : "PUT", removing ? { revision: secret.revision } :
          secretDefinitionInput({ ...secret, enabled: !secret.enabled }));
        onSaved();
      }
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  async function invalidate() {
    setBusy(true);
    setError("");
    try {
      await send(base + "/cache", "DELETE", {});
      refreshCache((current) => current + 1);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  return <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
    <DialogContent size="sm" dismissLocked={busy}>
      <DialogHeader><DialogTitle>{label}</DialogTitle><DialogDescription>{secret.name}</DialogDescription></DialogHeader>
      <DialogBody className="grid gap-3">
        {error && <DialogFeedback title="Secret operation failed" message={error} />}
        {testing ? <>
          <SecretCacheDetails path={base + "/cache"} revision={cacheRevision} disabled={busy} onInvalidate={() => void invalidate()} />
          {external && <Choice label="Environment" placeholder="Select an environment" value={environment}
            set={(id) => { setEnvironment(id); setResult(undefined); }}
            disabled={scope.ids.length === 1}
            choices={(access?.environments ?? []).filter(({ id }) => scope.ids.length ? scope.ids.includes(id) : (secret.providerEnvironmentIds?.includes(id) || mappings.some((mapping) => mapping.environmentId === id)))
              .map(({ id, name }) => ({ value: id, label: name }))} />}
          {result && <VerificationResult result={result} />}
        </> : <>
          {usage.loading && <p role="status">Loading dependencies</p>}
          {usage.error && <Alert tone="danger" title="Dependencies unavailable">{usage.error}</Alert>}
          {usage.data && (usedBy ? <>
            {groups.length > 0 && <p>Groups · {groups.join(", ")}</p>}
            {usage.data.items.length > 0 && <ul aria-label="Referencing health checks">
              {usage.data.items.map((id) => {
                const check = usage.data?.checks?.find((item) => item.id === id);
                return <li key={id}>{check ? [check.service, check.name, check.environment].filter(Boolean).join(" · ") : id}</li>;
              })}
            </ul>}
            {removing && <p>Detach these references before deleting the secret.</p>}
            {operation === "toggle" && secret.enabled && <p>Consumers will be unable to resolve this secret while it is disabled.</p>}
          </> : <p>No dependencies.</p>)}
        </>}
      </DialogBody>
      <DialogFooter>
        <DialogCancel disabled={busy}>{changing ? "Cancel" : "Close"}</DialogCancel>
        {(testing || changing) && <Button variant={removing ? "danger" : "primary"} loading={busy}
          disabled={testing ? external && !environment : !usage.data || removing && usedBy > 0}
          onClick={() => void run()}>{label}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

export function Secrets() {
  const access = useContext(PolicyAccess);
  const location = useAdministrationLocation();
  const [filters, setFilters] = useState(() => ({
    search: "", source: "", provider: new URLSearchParams(location.split("?")[1]).get("provider") ?? "",
    environment: "", status: "",
  }));
  const [revision, refresh] = useState(0);
  const [editor, edit] = useState<RegisteredSecret | "new">();
  const [action, setAction] = useState<{ secret: RegisteredSecret; operation: "test" | "uses" | "toggle" | "delete" }>();
  const page = useAdminPage<RegisteredSecret, { summary: { total: number; local: number; external: number } }>(secretsPath, filters, revision);
  const connections = useAdminData<{ items: Provider[] }>(filters.source === "Local" ? "" : providers + "?pageSize=100");
  const environments = access?.environments ?? [];
  const update = (patch: Partial<typeof filters>) => setFilters((old) => ({ ...old, ...patch }));
  function saved() {
    edit(undefined);
    setAction(undefined);
    refresh((previous) => previous + 1);
  }
  const summary = page.data?.summary;
  return <div className="admin-stack secret-inventory">
    <ContextualAction label="Create secret" icon={Plus} onClick={() => edit("new")} />
    <SecretCaching />
    <Metrics items={[
      { label: "Total secrets", value: summary?.total ?? "—", icon: KeyRound },
      { label: "Local secrets", value: summary?.local ?? "—", icon: LockKeyhole },
      { label: "External references", value: summary?.external ?? "—", icon: Cloud },
    ]} />
    <div className="admin-filters">
      <Field label="Search" value={filters.search} set={(search) => update({ search })} />
      <Choice label="Source" placeholder="All sources" value={filters.source} choices={options("Local", "External")}
        set={(source) => update({ source, provider: source === "Local" ? "" : filters.provider })} />
      {filters.source !== "Local" && <Choice label="Provider" placeholder="All providers" value={filters.provider}
        choices={connections.data?.items.map(({ id, name }) => ({ value: id, label: name })) ?? []} set={(provider) => update({ provider })} />}
      <Choice label="Environment" placeholder="All environments" value={filters.environment}
        choices={environments.map(({ id, name }) => ({ value: id, label: name }))} set={(environment) => update({ environment })} />
      <Choice label="Status" placeholder="All statuses" value={filters.status} choices={options("Enabled", "Disabled")}
        set={(status) => update({ status })} />
    </div>
    <AdminTable label="Secrets" loading={page.loading} error={page.error} empty="No secrets match this scope."
      columns={["Name", "Source", "Provider", "Environment scope", "Used by", "Status", "Actions"]}
      rows={(page.data?.items ?? []).map((secret) => [
        <div className="grid gap-0.5"><strong>{secret.name}</strong>{secret.description && <small className="admin-secondary">{secret.description}</small>}</div>,
        <SecretSource source={secret.source} />,
        secret.providerName || "—",
        scopeLabel(secret, environments, externalScopeLabel(secret)),
        secret.usedBy || 0,
        <StatusIndicator domain="configuration" status={secret.enabled ? "enabled" : "disabled"} />,
        <ActionMenu label={`Actions for ${secret.name}`} items={[
          { label: "Edit secret", disabled: !secret.reusable, onSelect: () => edit(secret) },
          { label: "Test secret", onSelect: () => setAction({ secret, operation: "test" }) },
          { label: "View dependencies", onSelect: () => setAction({ secret, operation: "uses" }) },
          { label: secret.enabled ? "Disable" : "Enable", disabled: !secret.reusable, onSelect: () => setAction({ secret, operation: "toggle" }) },
          { label: "Delete", destructive: true, onSelect: () => setAction({ secret, operation: "delete" }) },
        ]} />,
      ])} />
    {(page.offset > 0 || page.data?.nextPageToken) && page.pagination}
    {editor && <SecretEditor initial={editor === "new" ? undefined : editor} onClose={() => edit(undefined)} onSaved={saved} />}
    {action && <SecretAction {...action} onClose={() => setAction(undefined)} onSaved={saved} />}
  </div>;
}
