import { useContext, useState, type FormEvent } from "react";
import { FolderLock, Plus, Trash2 } from "lucide-react";
import { PolicyAccess } from "./NetworkSecurity";
import {
  AdminTable, Choice, Field, Metrics, errorText, options, send, settingsURL, useAdminPage,
} from "./AdministrationUI";
import { SecretEditor, SecretSource, secretsPath, type RegisteredSecret } from "./Secrets";
import {
  ActionMenu, Button, ContextualAction, Dialog, DialogBody, DialogCancel, DialogContent, DialogDescription,
  DialogFeedback, DialogFooter, DialogHeader, DialogTitle, FormField, IconButton, Input,
  SelectList, StatusIndicator, Switch, Textarea,
} from "./ui";

const path = settingsURL + "/secret-groups";
type Member = { id: string; alias: string; secret?: RegisteredSecret };
type SecretGroup = {
  id: string;
  name: string;
  description?: string;
  environmentId?: string;
  enabled: boolean;
  revision: number;
  references: (RegisteredSecret & { alias: string })[];
  usages?: string[];
  usedBy: number;
};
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
  const [environmentId, setEnvironment] = useState(initial?.environmentId ?? "");
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const [members, setMembers] = useState<Member[]>(initial?.references.map((secret) => ({ id: secret.id, alias: secret.alias, secret })) ?? []);
  const [adding, add] = useState<number>();
  const [revision, reload] = useState(0);
  const [search, setSearch] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const catalogue = useAdminPage<RegisteredSecret>(secretsPath, { search, environment: environmentId, status: "Enabled" }, revision);
  const update = (index: number, patch: Partial<Member>) => setMembers((current) =>
    current.map((member, at) => at === index ? { ...member, ...patch } : member),
  );
  if (adding !== undefined) return <SecretEditor initialScope={environmentId} onClose={() => add(undefined)} onSaved={(secret) => {
    update(adding, { id: secret.id, secret });
    reload((old) => old + 1);
    add(undefined);
  }} />;

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const aliases = members.map(({ alias }) => alias.trim().toLowerCase());
    if (!members.length || members.some(({ id, alias }) => !id || !/^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$/.test(alias.trim())) ||
      new Set(aliases).size !== aliases.length) {
      setError("Select a secret and enter a unique alias for each mapping.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await send(initial?.id ? path + "/" + initial.id : path, initial ? "PUT" : "POST",
        { name, description, environmentId, enabled, revision: initial?.revision ?? 0, references: members.map(({ id, alias }) => ({ id, alias })) });
      onSaved();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }

  return <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
    <DialogContent size="lg" dismissLocked={busy}>
      <form className="contents" onSubmit={save}>
        <DialogHeader>
          <DialogTitle>{initial ? "Edit group" : "Create group"}</DialogTitle>
          <DialogDescription>{initial?.name ?? "Map aliases to reusable secrets."}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-4">
          {error && <DialogFeedback title="Unable to save group" message={error} />}
          <div className="admin-filters items-end">
            <FormField label="Name"><Input value={name} required maxLength={100} onChange={(event) => setName(event.target.value)} /></FormField>
            <Choice label="Environment scope" value={environmentId} placeholder="All environments" set={setEnvironment}
              choices={environments.filter((item) => item.enabled).map(({ id, name }) => ({ value: id, label: name }))} />
          </div>
          <FormField label="Description"><Textarea rows={2} maxLength={500} value={description} onChange={(event) => setDescription(event.target.value)} /></FormField>
          <FormField label="Enabled"><Switch checked={enabled} onCheckedChange={setEnabled} /></FormField>
          <section className="secret-mappings grid gap-2" aria-label="Secret mappings">
            <div className="admin-heading">
              <h3>Secret mappings</h3>
              <Button size="sm" onClick={() => setMembers((old) => [...old, { id: "", alias: "" }])}><Plus size={16} aria-hidden="true" />Add mapping</Button>
            </div>
            {members.length > 0 && <Field label="Search existing secrets" value={search} set={setSearch} />}
            <AdminTable label="Secret mappings" columns={["Alias", "Secret", "Source", "Actions"]} empty="No secrets mapped."
              rows={members.map((member, index) => {
                const eligible = (catalogue.data?.items ?? []).filter((secret) => secret.reusable && (!secret.environmentId || secret.environmentId === environmentId) &&
                  !members.some((other, position) => position !== index && other.id === secret.id));
                const entries = eligible.map((secret) => ({ value: secret.id, label: secret.name }));
                if (member.secret && !entries.some(({ value }) => value === member.id)) entries.unshift({ value: member.id, label: member.secret.name });
                return [
                  <Input className="secret-mapping-alias" aria-label={`Alias ${index + 1}`} required maxLength={128} value={member.alias} onChange={(event) => update(index, { alias: event.target.value })} />,
                  <div className="grid min-w-36 gap-1">
                    <SelectList aria-label={`Secret ${index + 1}`} placeholder="Select a secret" searchLabel="Filter available secrets" value={member.id}
                      options={entries} onChange={(id) => update(index, { id, secret: eligible.find((secret) => secret.id === id) ?? member.secret })} />
                    {!member.id && <Button size="sm" variant="link" onClick={() => add(index)}>Create secret</Button>}
                  </div>,
                  member.secret ? <SecretSource source={member.secret.source} /> : "—",
                  <IconButton label={`Remove mapping ${index + 1}`} variant="ghost" onClick={() => setMembers((old) => old.filter((_member, at) => at !== index))}>
                    <Trash2 size={16} aria-hidden="true" />
                  </IconButton>,
                ];
              })} />
            {members.length > 0 && (catalogue.offset > 0 || catalogue.data?.nextPageToken) && catalogue.pagination}
          </section>
        </DialogBody>
        <DialogFooter><DialogCancel disabled={busy}>Cancel</DialogCancel><Button type="submit" variant="primary" loading={busy}>{initial ? "Save changes" : "Create group"}</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

export function SecretGroups() {
  const [filters, setFilters] = useState({ search: "", status: "", environment: "" });
  const [revision, refresh] = useState(0);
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
        { revision: group.revision } : { name: group.name, description: group.description, environmentId: group.environmentId, enabled: !group.enabled,
          revision: group.revision, references: group.references.map(({ id, alias }) => ({ id, alias })) });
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
          { label: "View dependencies", onSelect: () => { setError(""); choose({ group, kind: "uses" }); } },
          { label: group.enabled ? "Disable" : "Enable", onSelect: () => { setError(""); choose({ group, kind: "toggle" }); } },
          { label: "Delete", destructive: true, onSelect: () => { setError(""); choose({ group, kind: "delete" }); } },
        ]} />,
      ])} />
    {(page.offset > 0 || page.data?.nextPageToken) && page.pagination}
    {editor && <GroupEditor initial={editor === "new" ? undefined : editor} onClose={() => edit(undefined)} onSaved={saved} />}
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
