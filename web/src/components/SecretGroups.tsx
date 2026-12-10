import { useContext, useState, type FormEvent } from "react";
import { FolderLock, Plus, Trash2 } from "lucide-react";
import { PolicyAccess } from "./NetworkSecurity";
import {
  AdminTable, Choice, Field, Metrics, errorText, options, send, settingsURL, useAdminPage,
} from "./AdministrationUI";
import { readSecretScope, scopeIncludes, scopeLabel, SecretEnvironmentScope, secretScopeInput, type SecretScope } from "./SecretEnvironmentScope";
import { SecretPicker } from "./SecretPicker";
import { SecretEditor, SecretSource, secretsPath, type RegisteredSecret } from "./Secrets";
import {
  ActionMenu, Button, ContextualAction, Dialog, DialogBody, DialogCancel, DialogContent, DialogDescription,
  DialogFeedback, DialogFooter, DialogHeader, DialogTitle, FormField, IconButton, Input,
  StatusIndicator, Switch, Textarea,
} from "./ui";

const path = settingsURL + "/secret-groups";
type Member = { mappingId?: string; id: string; alias: string; secret?: RegisteredSecret };
type SecretGroup = {
  id: string;
  name: string;
  description?: string;

  enabled: boolean;
  revision: number;
  references: (RegisteredSecret & { alias: string; mappingId?: string })[];
  usages?: string[];
  usedBy: number;
} & SecretScope;
type GroupVerification = {
  resolved: number;
  total: number;
  items: { id: string; alias: string; status: string; message?: string }[];
};

function MappingStatus({ item }: { item?: GroupVerification["items"][number] }) {
  return item ? <span role="status">{item.status === "Available" ? "Resolved" : item.message || item.status}</span> : null;
}

function MappingSummary({ result }: { result: GroupVerification }) {
  return <p className="admin-secondary" role="status">{result.resolved} of {result.total} mappings resolved successfully.</p>;
}

const sourceComposition = (group: SecretGroup) => {
  const sources = new Set(group.references.map(({ source }) => source));
  return sources.size > 1 ? "Mixed" : [...sources][0] || "—";
};

function GroupEditor({ initial, onClose, onSaved }: {
  initial?: SecretGroup;
  onClose: () => void;
  onSaved: () => void;
}) {
  const environments = useContext(PolicyAccess)?.environments ?? [];
  const [name, setName] = useState(initial?.name ?? "");
  const [description, setDescription] = useState(initial?.description ?? "");
  const [scope, setScope] = useState(() => readSecretScope(initial));
  const environmentId = scope.ids.length === 1 ? scope.ids[0] : "";
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const [members, setMembers] = useState<Member[]>(initial?.references.map((secret) => ({ id: secret.id, alias: secret.alias, mappingId: secret.mappingId, secret })) ?? []);
  const [adding, add] = useState<number>();
  const [revision, reload] = useState(0);
  const [search, setSearch] = useState("");
  const [testEnvironment, setTestEnvironment] = useState("");
  const [verification, setVerification] = useState<GroupVerification>();
  const [testing, setTesting] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const catalogue = useAdminPage<RegisteredSecret>(secretsPath, { search, environment: environmentId, status: "Enabled" }, revision);
  const eligibleMappings = members.length > 0 && members.every(({ id, alias }) => id && /^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$/.test(alias.trim())) &&
    new Set(members.map(({ alias }) => alias.trim().toLowerCase())).size === members.length;
  const testEnvironments = environments.filter(({ id, enabled }) => enabled && (scope.mode === "all" || scope.ids.includes(id)));
  const selectedEnvironment = environmentId || (testEnvironments.some(({ id }) => id === testEnvironment) ? testEnvironment : "");
  const scopeInvalid = scope.mode === "selected" && !scope.ids.length;
  const scopeAllowsSecret = (secret: RegisteredSecret) => scopeIncludes(secret, scope) &&
    (scope.mode === "all" || !secret.providerEnvironmentIds || scope.ids.every((id) => secret.providerEnvironmentIds!.includes(id)));
  const mappingScopeInvalid = members.some(({ secret }) => secret && !scopeAllowsSecret(secret));
  const scopeChanged = initial && [...readSecretScope(initial).ids].sort().join() !== [...scope.ids].sort().join();
  const hasExternal = members.some(({ secret }) => secret?.source === "External");
  const locked = busy || testing;
  const update = (index: number, patch: Partial<Member>) => {
    setVerification(undefined);
    setMembers((current) => current.map((member, at) => at === index ? { ...member, ...patch } : member));
  };
  async function verify() {
    setTesting(true);
    setError("");
    setVerification(undefined);
    try {
      setVerification(await send<GroupVerification>(path + "/test", "POST", {
        ...secretScopeInput(scope), testEnvironmentId: selectedEnvironment, references: members.map(({ id, alias, mappingId }) => ({ id, alias, mappingId })),
      }));
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setTesting(false);
    }
  }
  if (adding !== undefined) return <SecretEditor initialScope={secretScopeInput(scope)} onClose={() => add(undefined)} onSaved={(secret) => {
    update(adding, { id: secret.id, mappingId: undefined, secret });
    reload((old) => old + 1);
    add(undefined);
  }} />;

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (locked || scopeInvalid || mappingScopeInvalid) return;
    if (!eligibleMappings) {
      setError("Select a secret and enter a unique alias for each mapping.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await send(initial?.id ? path + "/" + initial.id : path, initial ? "PUT" : "POST",
        { name, description, ...secretScopeInput(scope), enabled, revision: initial?.revision ?? 0, references: members.map(({ id, alias, mappingId }) => ({ id, alias, mappingId })) });
      onSaved();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }

  return <Dialog open onOpenChange={(open) => !open && !locked && onClose()}>
    <DialogContent size="lg" dismissLocked={locked}>
      <form className="contents" onSubmit={save}>
        <DialogHeader>
          <DialogTitle>{initial ? "Edit group" : "Create group"}</DialogTitle>
          <DialogDescription>{initial?.name ?? "Map aliases to reusable secrets."}</DialogDescription>
        </DialogHeader>
        <DialogBody><fieldset disabled={locked} className="grid gap-4">
          {error && <DialogFeedback title="Group operation failed" message={error} />}
          <div className="admin-filters secret-scope-row items-start">
            <FormField label="Name"><Input value={name} required maxLength={100} onChange={(event) => setName(event.target.value)} /></FormField>
            <SecretEnvironmentScope scope={scope} environments={environments} disabled={locked}
              change={(next) => { setScope(next); setVerification(undefined); }} />
          </div>
          {scopeChanged && !!initial?.usedBy && <DialogFeedback title="Group scope has dependencies"
            message={`Detach the referencing checks before changing scope. ${initial.usages?.join(", ") ?? ""}`} />}
          {mappingScopeInvalid && <DialogFeedback title="Incompatible mappings"
            message="Each mapped secret must cover all the group's selected environments." />}
          <FormField label="Description"><Textarea rows={2} maxLength={500} value={description} onChange={(event) => setDescription(event.target.value)} /></FormField>
          <FormField label="Enabled"><Switch checked={enabled} onCheckedChange={setEnabled} /></FormField>
          <section className="secret-mappings grid gap-2" aria-label="Secret mappings">
            <div className="admin-heading">
              <h3>Secret mappings</h3>
              <Button size="sm" onClick={() => { setMembers((old) => [...old, { id: "", alias: "" }]); setVerification(undefined); }}><Plus size={16} aria-hidden="true" />Add mapping</Button>
            </div>
            <AdminTable label="Secret mappings" columns={["Alias", "Secret", ...(verification ? ["Result"] : []), "Actions"]} empty="No secrets mapped."
              rows={members.map((member, index) => {
                const eligible = (catalogue.data?.items ?? []).filter((secret) => secret.reusable && scopeAllowsSecret(secret));
                const entries = eligible.map((secret) => ({
                  id: secret.id, name: secret.name, source: secret.source, provider: secret.providerName,
                  detail: secret.source === "External" ? [secret.secretPath, secret.secretName].filter(Boolean).join(" / ") : undefined,
                  scope: scopeLabel(secret, environments, secret.source === "Local" ? "All environments" : "Provider-mapped environments"),
                }));
                if (member.secret && !entries.some(({ id }) => id === member.id)) entries.unshift({
                  id: member.id, name: member.secret.name, source: member.secret.source,
                  provider: member.secret.providerName, detail: undefined, scope: "Review scope or availability",
                });
                return [
                  <Input className="secret-mapping-alias" aria-label={`Alias ${index + 1}`} required maxLength={128} value={member.alias} onChange={(event) => update(index, { alias: event.target.value })} />,
                  <div className="secret-mapping-picker grid min-w-36 gap-1">
                    <SecretPicker aria-label={`Secret ${index + 1}`} placeholder="Select a secret" value={member.id} disabled={locked}
                      items={entries} onSearchChange={setSearch} emptyMessage={catalogue.loading ? "Searching secrets" : catalogue.error || "No matching secrets"} onChange={(id) => update(index, { id, mappingId: member.id === id ? member.mappingId : undefined, secret: eligible.find((secret) => secret.id === id) ?? member.secret })} />
                    {member.secret && <small className="admin-secondary"><SecretSource source={member.secret.source} /> {member.secret.providerName}</small>}
                    {!member.id && <Button size="sm" variant="link" onClick={() => add(index)}>Create secret</Button>}
                  </div>,
                  ...(verification ? [<MappingStatus item={verification.items[index]} />] : []),
                  <IconButton label={`Remove mapping ${index + 1}`} variant="ghost" onClick={() => { setMembers((old) => old.filter((_member, at) => at !== index)); setVerification(undefined); }}>
                    <Trash2 size={16} aria-hidden="true" />
                  </IconButton>,
                ];
              })} />
            {members.length > 0 && (catalogue.offset > 0 || catalogue.data?.nextPageToken) && catalogue.pagination}
          </section>
          {hasExternal && !environmentId && <Choice label="Test environment" value={selectedEnvironment} placeholder="Select an environment"
            choices={testEnvironments.map(({ id, name }) => ({ value: id, label: name }))}
            set={(id) => { setTestEnvironment(id); setVerification(undefined); }} />}
          {verification && <MappingSummary result={verification} />}
        </fieldset></DialogBody>
        <DialogFooter>
          <DialogCancel disabled={locked}>Cancel</DialogCancel>
          <Button loading={testing} disabled={locked || scopeInvalid || !eligibleMappings || (hasExternal && !selectedEnvironment)} onClick={() => void verify()}>Test group</Button>
          <Button type="submit" variant="primary" disabled={locked || scopeInvalid || mappingScopeInvalid || !!(scopeChanged && initial?.usedBy)} loading={busy}>{initial ? "Save changes" : "Create group"}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

function TestGroup({ group, close }: { group: SecretGroup; close: () => void }) {
  const environments = useContext(PolicyAccess)?.environments ?? [];
  const scope = readSecretScope(group);
  const [environment, setEnvironment] = useState(scope.ids.length === 1 ? scope.ids[0] : "");
  const [result, setResult] = useState<GroupVerification>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const needsEnvironment = group.references.some(({ source }) => source === "External");
  async function verify() {
    setBusy(true);
    setResult(undefined);
    setError("");
    try {
      setResult(await send<GroupVerification>(path + "/" + group.id + "/test", "POST", { environmentId: environment }));
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  return <Dialog open onOpenChange={(open) => !open && !busy && close()}>
    <DialogContent size="md" dismissLocked={busy}>
      <DialogHeader><DialogTitle>Test group</DialogTitle><DialogDescription>{group.name}</DialogDescription></DialogHeader>
      <DialogBody className="grid gap-3">
        {needsEnvironment && scope.ids.length !== 1 && <Choice label="Test environment" value={environment} placeholder="Select an environment"
          disabled={busy} set={(id) => { setEnvironment(id); setResult(undefined); }}
          choices={environments.filter(({ id, enabled }) => enabled && (scope.mode === "all" || scope.ids.includes(id))).map(({ id, name }) => ({ value: id, label: name }))} />}
        {error && <DialogFeedback title="Group verification failed" message={error} />}
        <AdminTable label="Secret mappings" columns={["Alias", "Secret", "Result"]} empty="No secrets mapped."
          rows={group.references.map(({ id, alias, name }) => [alias, name, <MappingStatus item={result?.items.find((item) => item.id === id && item.alias === alias)} />])} />
        {result && <MappingSummary result={result} />}
      </DialogBody>
      <DialogFooter><DialogCancel disabled={busy}>Close</DialogCancel>
        <Button loading={busy} disabled={busy || needsEnvironment && !environment} onClick={() => void verify()}>Test group</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

export function SecretGroups() {
  const [filters, setFilters] = useState({ search: "", status: "", environment: "" });
  const [revision, refresh] = useState(0);
  const [test, setTest] = useState<SecretGroup>();
  const [editor, edit] = useState<SecretGroup | "new">();
  const [action, choose] = useState<{ group: SecretGroup; kind: "delete" | "toggle" | "uses" }>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const environments = useContext(PolicyAccess)?.environments ?? [];
  const page = useAdminPage<SecretGroup, { summary: { total: number; enabled: number; mixed: number } }>(path, filters, revision);
  const summary = page.data?.summary;
  const set = (patch: Partial<typeof filters>) => setFilters((old) => ({ ...old, ...patch }));
  function saved() {
    edit(undefined);
    choose(undefined);
    refresh((old) => old + 1);
  }
  async function apply() {
    if (!action) return;
    setBusy(true);
    setError("");
    const { group, kind } = action;
    try {
      await send(path + "/" + group.id, kind === "delete" ? "DELETE" : "PUT", kind === "delete" ?
        { revision: group.revision } : { name: group.name, description: group.description, ...secretScopeInput(readSecretScope(group)), enabled: !group.enabled,
          revision: group.revision, references: group.references.map(({ id, alias, mappingId }) => ({ id, alias, mappingId })) });
      saved();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  const label = action?.kind === "uses" ? "Group dependencies" : action?.kind === "delete" ? "Delete group" : action?.group.enabled ? "Disable group" : "Enable group";
  return <div className="admin-stack secret-inventory">
    <ContextualAction label="Create group" icon={Plus} onClick={() => edit("new")} />
    <Metrics items={[
      { label: "Total groups", value: summary?.total ?? "—", icon: FolderLock },
      { label: "Enabled groups", value: summary?.enabled ?? "—" },
      { label: "Mixed-source groups", value: summary?.mixed ?? "—" },
    ]} />
    <div className="admin-filters">
      <Field label="Search" value={filters.search} set={(search) => set({ search })} />
      <Choice label="Environment" placeholder="All environments" value={filters.environment} set={(environment) => set({ environment })}
        choices={environments.map(({ id, name }) => ({ value: id, label: name }))} />
      <Choice label="Status" placeholder="All statuses" value={filters.status} set={(status) => set({ status })} choices={options("Enabled", "Disabled")} />
    </div>
    <AdminTable label="Secret groups" columns={["Name", "Secrets", "Source composition", "Used by", "Status", "Actions"]}
      empty="No groups match this scope." loading={page.loading} error={page.error}
      rows={(page.data?.items ?? []).map((group) => [
        <div className="grid gap-0.5"><strong>{group.name}</strong>{group.description && <small className="admin-secondary">{group.description}</small>}</div>,
        group.references.length,
        sourceComposition(group),
        group.usedBy,
        <StatusIndicator domain="configuration" status={group.enabled ? "enabled" : "disabled"} />,
        <ActionMenu label={`Actions for ${group.name}`} items={[
          { label: "Edit group", onSelect: () => edit(group) },
          { label: "Test group", onSelect: () => setTest(group) },
          { label: "View dependencies", onSelect: () => { setError(""); choose({ group, kind: "uses" }); } },
          { label: group.enabled ? "Disable" : "Enable", onSelect: () => { setError(""); choose({ group, kind: "toggle" }); } },
          { label: "Delete", destructive: true, onSelect: () => { setError(""); choose({ group, kind: "delete" }); } },
        ]} />,
      ])} />
    {(page.offset > 0 || page.data?.nextPageToken) && page.pagination}
    {editor && <GroupEditor initial={editor === "new" ? undefined : editor} onClose={() => edit(undefined)} onSaved={saved} />}
    {test && <TestGroup group={test} close={() => setTest(undefined)} />}
    {action && <Dialog open onOpenChange={(open) => !open && !busy && choose(undefined)}>
      <DialogContent size="sm" dismissLocked={busy}>
        <DialogHeader><DialogTitle>{label}</DialogTitle><DialogDescription>{action.group.name}</DialogDescription></DialogHeader>
        <DialogBody className="grid gap-3">
          {error && <DialogFeedback title="Group operation failed" message={error} />}
          {action.group.usedBy ? <ul aria-label="Referencing health checks">{action.group.usages?.map((name, index) => <li key={index}>{name}</li>)}</ul> : <p>No health checks use this group.</p>}
          {action.kind === "delete" && <p>{action.group.usedBy ? "Detach the health checks before deleting the group." : "The registered secrets remain available."}</p>}
          {action.kind === "toggle" && action.group.enabled && action.group.usedBy > 0 && <p>These health checks will be unable to resolve their group members while the group is disabled.</p>}
        </DialogBody>
        <DialogFooter>
          <DialogCancel disabled={busy}>{action.kind === "uses" ? "Close" : "Cancel"}</DialogCancel>
          {action.kind !== "uses" && <Button variant={action.kind === "delete" ? "danger" : "primary"} loading={busy}
            disabled={action.kind === "delete" && action.group.usedBy > 0} onClick={() => void apply()}>{label}</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>}
  </div>;
}
