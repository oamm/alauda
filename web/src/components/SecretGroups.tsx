import { useContext, useRef, useState } from "react";
import { FolderLock, Plus, Trash2, LockKeyhole } from "lucide-react";
import { PolicyAccess } from "./NetworkSecurity";
import {
  useAdminData,
  send,
  errorText,
  settingsURL,
  AdminTable,
  Metrics,
} from "./AdministrationUI";
import {
  providers,
  providerMappings,
  type Provider,
} from "./SecretProviderEditor";
import {
  Alert,
  Button,
  Dialog,
  DialogBody,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFeedback,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FormField,
  Input,
  Select,
  Switch,
  Textarea,
  ActionMenu,
} from "./ui";
import "./secret-groups.css";
const path = settingsURL + "/secret-groups";
export type GroupReference = {
  id: string;
  alias: string;
  secretPath: string;
  secretName: string;
  enabled: boolean;
  reusable?: boolean;
  usedBy?: number;
  destination?: { environmentId: string };
};
export type SecretGroup = {
  id: string;
  name: string;
  description: string;
  providerId: string;
  enabled: boolean;
  revision: number;
  references: GroupReference[];
  usages?: string[];
  usedBy: number;
};
type Verification = {
  id: string;
  alias: string;
  status: string;
  preview?: string;
};
const blankRef = (): GroupReference => ({
  id: "",
  alias: "",
  secretPath: "/",
  secretName: "",
  enabled: true,
});
const blank = (): SecretGroup => ({
  id: "",
  name: "",
  description: "",
  providerId: "",
  enabled: true,
  revision: 0,
  references: [blankRef()],
  usedBy: 0,
});

function TestGroup({
  group,
  provider,
  only,
  draft,
  onClose,
}: {
  group: SecretGroup;
  provider?: Provider;
  only?: string;
  draft?: boolean;
  onClose: () => void;
}) {
  const access = useContext(PolicyAccess),
    mappings = provider ? providerMappings(provider) : [];
  const [environment, setEnvironment] = useState(
      mappings[0]?.environmentId ?? "",
    ),
    [suffix, setSuffix] = useState(false),
    [items, setItems] = useState<Verification[]>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const effectiveEnvironment = environment ?? mappings[0]?.environmentId ?? "";
  async function run() {
    if (busy || !effectiveEnvironment) return;
    setBusy(true);
    setError("");
    setItems([]);
    try {
      const r = await send<{ items: Verification[] }>(
        draft
          ? path + "/test"
          : path + "/" + encodeURIComponent(group.id) + "/test",
        "POST",
        {
          environmentId: effectiveEnvironment,
          showSuffix: suffix,
          referenceIds: only ? [only] : [],
          ...(draft ? { group } : {}),
        },
      );
      setItems(r.items);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="secret-test-dialog" dismissLocked={busy}>
        <DialogHeader>
          <DialogTitle>Test secret group</DialogTitle>
          <DialogDescription>
            {group.name} · {provider?.name} / Infisical
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
          <div className="secret-test-toolbar">
            <FormField label="Environment">
              <Select
                disabled={busy}
                value={effectiveEnvironment}
                onChange={(e) => {
                  setEnvironment(e.target.value);
                  setItems([]);
                }}
              >
                {mappings.map((m) => (
                  <option key={m.environmentId} value={m.environmentId}>
                    {access?.environments.find((e) => e.id === m.environmentId)
                      ?.name ?? m.environmentId}{" "}
                    → {m.providerEnvironment}
                  </option>
                ))}
              </Select>
            </FormField>
            <Button
              variant="primary"
              disabled={busy || !effectiveEnvironment}
              loading={busy}
              onClick={() => void run()}
            >
              Test secrets
            </Button>
          </div>
          {items.length > 0 && (
            <p role="status">
              {items.filter((i) => i.status === "Retrieved").length} of{" "}
              {items.length} secrets retrieved
            </p>
          )}
          <div className="secret-table-wrap">
            <table className="secret-table">
              <thead>
                <tr>
                  <th>Alias</th>
                  <th>Secret location</th>
                  <th>Result</th>
                </tr>
              </thead>
              <tbody>
                {group.references
                  .filter((r) => !only || r.id === only)
                  .map((r) => {
                    const result = items.find((i) => i.id === r.id);
                    return (
                      <tr key={r.id}>
                        <td>{r.alias}</td>
                        <td>
                          <code>
                            {r.secretPath} · {r.secretName}
                          </code>
                        </td>
                        <td data-result={result?.status}>
                          {result?.status ?? "Not tested"}
                          {result?.preview && (
                            <code className="secret-mask">
                              {result.preview}
                            </code>
                          )}
                        </td>
                      </tr>
                    );
                  })}
              </tbody>
            </table>
          </div>
          <FormField label="Show masked suffixes">
            <Switch
              checked={suffix}
              disabled={busy}
              onCheckedChange={(v) => {
                setSuffix(v);
                setItems([]);
              }}
              aria-label="Show masked suffixes"
            />
          </FormField>
          <p className="secret-support">
            <LockKeyhole size={14} /> Secret values are never returned in full
            or stored. Retrieval does not verify a consumer credential.
          </p>
          {!mappings.length && (
            <Alert tone="warning" title="Environment mapping missing">
              Configure a mapped environment in the Secret provider.
            </Alert>
          )}
        </DialogBody>
        {error && (
          <DialogFeedback title="Secret verification failed" message={error} />
        )}
        <DialogFooter>
          <Button disabled={busy} onClick={onClose}>
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function GroupEditor({
  initial,
  connections,
  onClose,
  onSaved,
  onTest,
}: {
  initial: SecretGroup;
  connections: Provider[];
  onClose: () => void;
  onSaved: () => void;
  onTest: (g: SecretGroup, id?: string, draft?: boolean) => void;
}) {
  const access = useContext(PolicyAccess),
    [value, setValue] = useState(initial),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const dirty = JSON.stringify(value) !== JSON.stringify(initial);

  const provider = connections.find((p) => p.id === value.providerId);
  const patch = (p: Partial<SecretGroup>) => {
    setValue({ ...value, ...p });
    setError("");
  };
  const ref = (i: number, p: Partial<GroupReference>) =>
    patch({
      references: value.references.map((r, j) =>
        i === j ? { ...r, ...p } : r,
      ),
    });
  const aliases = value.references.map((r) => r.alias.trim().toLowerCase());
  const invalid = !value.name.trim()
    ? "Group name is required."
    : !value.providerId
      ? "Select a Secret provider."
      : !value.references.length
        ? "Add at least one secret reference."
        : value.references.some(
              (r) =>
                !r.alias.trim() ||
                !r.secretName.trim() ||
                !r.secretPath.startsWith("/"),
            )
          ? "Each reference requires an alias, an absolute secret path and a secret key."
          : new Set(aliases).size !== aliases.length
            ? "Aliases must be unique within this group."
            : "";
  const pending = useRef(false);
  async function save() {
    if (pending.current || busy || invalid) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      await send(
        path + (value.id ? "/" + encodeURIComponent(value.id) : ""),
        value.id ? "PUT" : "POST",
        value,
      );
      onSaved();
    } catch (e) {
      setError(errorText(e));
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        className="secret-group-dialog"
        dismissDirty={dirty}
        dismissLocked={busy}
      >
        <DialogHeader className="entity-dialog-header">
          <div className="entity-title">
            <span className="entity-icon">
              <FolderLock size={22} />
            </span>
            <div>
              <DialogTitle>
                {value.id ? "Edit secret group" : "Create secret group"}
              </DialogTitle>
              <DialogDescription>
                Configure a reusable collection of secret references.
              </DialogDescription>
            </div>
          </div>
          <div className="entity-status">
            <small>Group status</small>
            <label>
              <span data-enabled={value.enabled}>
                {value.enabled ? "Enabled" : "Disabled"}
              </span>
              <Switch
                aria-label="Group enabled"
                checked={value.enabled}
                disabled={busy}
                onCheckedChange={(enabled) => patch({ enabled })}
              />
            </label>
          </div>
        </DialogHeader>
        <DialogBody>
          <fieldset disabled={busy} className="secret-group-content">
            <section className="secret-general">
              <h3>General configuration</h3>
              <FormField
                label="Group name"
                error={
                  dirty && !value.name.trim()
                    ? "Enter a group name."
                    : undefined
                }
              >
                <Input
                  autoFocus
                  value={value.name}
                  maxLength={100}
                  aria-invalid={dirty && !value.name.trim()}
                  onChange={(e) => patch({ name: e.target.value })}
                />
              </FormField>
              <FormField label="Secret provider">
                <Select
                  value={value.providerId}
                  disabled={!!initial.id}
                  onChange={(e) => patch({ providerId: e.target.value })}
                >
                  <option value="">Select provider</option>
                  {connections.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} · Infisical{!p.enabled ? " (disabled)" : ""}
                    </option>
                  ))}
                </Select>
              </FormField>
              <FormField className="secret-wide" label="Description">
                <Textarea
                  rows={2}
                  maxLength={500}
                  value={value.description}
                  onChange={(e) => patch({ description: e.target.value })}
                />
              </FormField>
            </section>
            <section>
              <div className="secret-section-heading">
                <h3>Secret references</h3>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() =>
                    patch({ references: [...value.references, blankRef()] })
                  }
                >
                  <Plus size={14} /> Add secret
                </Button>
              </div>
              <div className="secret-reference-labels" aria-hidden="true">
                <span>Alias</span>
                <span>Secret path</span>
                <span>Secret key</span>
                <span>Actions</span>
              </div>
              {value.references.map((r, i) => (
                <div className="secret-reference-row" key={r.id || "new-" + i}>
                  <Input
                    aria-label={"Alias " + (i + 1)}
                    placeholder="username"
                    value={r.alias}
                    onChange={(e) => ref(i, { alias: e.target.value })}
                  />
                  <Input
                    aria-label={"Secret path " + (i + 1)}
                    value={r.secretPath}
                    onChange={(e) => ref(i, { secretPath: e.target.value })}
                  />
                  <Input
                    aria-label={"Secret key " + (i + 1)}
                    value={r.secretName}
                    onChange={(e) => ref(i, { secretName: e.target.value })}
                  />
                  <div className="secret-row-actions">
                    <Switch
                      aria-label={"Reference " + (i + 1) + " enabled"}
                      checked={r.enabled}
                      onCheckedChange={(enabled) => ref(i, { enabled })}
                    />
                    <Button
                      size="sm"
                      disabled={!!invalid}
                      onClick={() =>
                        onTest(
                          {
                            ...value,
                            references: value.references.map((v, j) => ({
                              ...v,
                              id: v.id || "draft:" + j,
                            })),
                          },
                          r.id || "draft:" + i,
                          true,
                        )
                      }
                    >
                      Test
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      aria-label={
                        "Remove " + (r.alias || "reference " + (i + 1))
                      }
                      disabled={(r.usedBy ?? 0) > 0}
                      title={
                        (r.usedBy ?? 0) > 0
                          ? "Remove the existing health check credential bindings first."
                          : undefined
                      }
                      onClick={() =>
                        patch({
                          references: value.references.filter(
                            (_, j) => j !== i,
                          ),
                        })
                      }
                    >
                      <Trash2 size={15} />
                    </Button>
                  </div>
                  {r.id && !r.reusable && (
                    <p className="secret-wide secret-support">
                      Migrated reference: its original consumer and environment
                      restrictions remain enforced. Location changes require
                      binding reauthorization.
                    </p>
                  )}
                </div>
              ))}
            </section>
            {initial.usedBy > 0 && (
              <p className="secret-support">
                Used by{" "}
                {(initial.usages ?? []).join(", ") ||
                  initial.usedBy + " health checks"}
                . Assigned references cannot be removed. Changing a secret
                location requires binding reauthorization; alias-only edits
                preserve identity.
              </p>
            )}
            <section>
              <h3>Environment availability</h3>
              {provider && providerMappings(provider).length ? (
                <div className="secret-environment-list">
                  {providerMappings(provider).map((m) => (
                    <div key={m.environmentId}>
                      <span>
                        {access?.environments.find(
                          (e) => e.id === m.environmentId,
                        )?.name ?? m.environmentId}
                      </span>
                      <code>{m.providerEnvironment}</code>
                      <span className="secret-support">
                        No retained verification
                      </span>
                    </div>
                  ))}
                </div>
              ) : (
                <Alert tone="warning" title="No mapped environment">
                  Configure environment mappings on the selected provider.
                </Alert>
              )}
            </section>
          </fieldset>
        </DialogBody>
        {(error || invalid) && (
          <DialogFeedback
            tone={error ? "danger" : "warning"}
            title={
              error
                ? "Could not save secret group"
                : "Complete the group configuration"
            }
            message={error || invalid}
          />
        )}
        <DialogFooter>
          <span className="secret-support">
            <LockKeyhole size={15} /> References only · Changes are audited
          </span>
          <div className="secret-row-actions">
            <DialogCancel disabled={busy} onClick={onClose}>
              Cancel
            </DialogCancel>
            <Button
              disabled={busy || !!invalid}
              onClick={() =>
                onTest(
                  {
                    ...value,
                    references: value.references.map((r, i) => ({
                      ...r,
                      id: r.id || "draft:" + i,
                    })),
                  },
                  undefined,
                  true,
                )
              }
            >
              Test secrets
            </Button>
            <Button
              variant="primary"
              loading={busy}
              disabled={!!invalid || busy || (!!initial.id && !dirty)}
              onClick={() => void save()}
            >
              {initial.id ? "Save changes" : "Create group"}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
export function SecretGroups() {
  const [revision, refresh] = useState(0),
    state = useAdminData<{ items: SecretGroup[] }>(path, revision),
    connections = useAdminData<{ items: Provider[] }>(providers, revision),
    [editor, setEditor] = useState<SecretGroup>(),
    [test, setTest] = useState<{
      group: SecretGroup;
      only?: string;
      draft?: boolean;
    }>(),
    [query, setQuery] = useState(""),
    [page, setPage] = useState(0),
    [pageSize, setPageSize] = useState(25),
    [provider, setProvider] = useState(
      new URLSearchParams(window.location.search).get("provider") ?? "",
    ),
    [status, setStatus] = useState(""),
    [error, setError] = useState(""),
    [remove, setRemove] = useState<SecretGroup>(),
    [busy, setBusy] = useState(false);
  const groups = state.data?.items ?? [],
    items = groups.filter(
      (g) =>
        (!provider || g.providerId === provider) &&
        (!status || String(g.enabled) === status) &&
        (g.name + " " + g.description)
          .toLowerCase()
          .includes(query.toLowerCase()),
    );
  async function change(g: SecretGroup, del = false) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await send(
        path + "/" + encodeURIComponent(g.id),
        del ? "DELETE" : "PUT",
        g,
      );
      refresh((v) => v + 1);
      setRemove(undefined);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  const ps = connections.data?.items ?? [];
  return (
    <div className="secret-groups-page">
      <div className="secret-page-heading">
        <p>Manage reusable secret references for authenticated checks.</p>
        <Button variant="primary" onClick={() => setEditor(blank())}>
          <Plus size={16} /> Create group
        </Button>
      </div>
      <Metrics
        items={[
          { label: "Secret groups", value: groups.length },
          {
            label: "Secret references",
            value: groups.reduce((n, g) => n + g.references.length, 0),
          },
          {
            label: "Enabled groups",
            value: groups.filter((g) => g.enabled).length,
          },
        ]}
      />
      {(state.error || connections.error || error) && (
        <Alert tone="danger" title="Secret groups unavailable">
          {state.error || connections.error || error}
        </Alert>
      )}
      <section className="secret-panel">
        <div className="secret-filter-toolbar">
          <Input
            type="search"
            aria-label="Search groups"
            placeholder="Search groups…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <Select
            aria-label="Provider filter"
            value={provider}
            onChange={(e) => setProvider(e.target.value)}
          >
            <option value="">All providers</option>
            {ps.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </Select>
          <Select
            aria-label="Status filter"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
          >
            <option value="">All statuses</option>
            <option value="true">Enabled</option>
            <option value="false">Disabled</option>
          </Select>
        </div>
        <AdminTable
          label="Secret groups"
          columns={[
            "Name / Description",
            "Provider",
            "Secrets",
            "Used by",
            "Status",
            "",
          ]}
          rows={items
            .slice(
              Math.min(
                page,
                Math.max(0, Math.ceil(items.length / pageSize) - 1),
              ) * pageSize,
              (Math.min(
                page,
                Math.max(0, Math.ceil(items.length / pageSize) - 1),
              ) +
                1) *
                pageSize,
            )
            .map((g) => [
              <div className="secret-name" key={g.id}>
                <span className="entity-icon">
                  <FolderLock size={20} />
                </span>
                <div>
                  <strong>{g.name}</strong>
                  <p>{g.description}</p>
                </div>
              </div>,
              ps.find((p) => p.id === g.providerId)?.name ?? "Unavailable",
              g.references.length,
              g.usedBy + " checks",
              <span key="status" data-enabled={g.enabled}>
                {g.enabled ? "Enabled" : "Disabled"}
              </span>,
              <ActionMenu
                key="actions"
                label={"Actions for " + g.name}
                items={[
                  { label: "Edit", onSelect: () => setEditor(g) },
                  {
                    label: "Test secrets",
                    onSelect: () => setTest({ group: g }),
                  },
                  {
                    label: g.enabled ? "Disable" : "Enable",
                    onSelect: () => void change({ ...g, enabled: !g.enabled }),
                  },
                  {
                    label: "Delete",
                    onSelect: () => setRemove(g),
                    destructive: true,
                  },
                ]}
              />,
            ])}
          empty={
            state.loading
              ? "Loading secret groups…"
              : query || provider || status
                ? "No groups match the filters."
                : "No secret groups configured."
          }
        />
        <footer className="secret-table-footer">
          <span>{items.length} groups · Reference values are never stored</span>
          <div className="secret-row-actions">
            <Select
              aria-label="Groups per page"
              value={pageSize}
              onChange={(e) => {
                setPageSize(Number(e.target.value));
                setPage(0);
              }}
            >
              {[25, 50, 100].map((n) => (
                <option key={n} value={n}>
                  {n} per page
                </option>
              ))}
            </Select>
            <Button
              size="sm"
              disabled={page === 0}
              onClick={() => setPage((p) => Math.max(0, p - 1))}
            >
              Previous
            </Button>
            <Button
              size="sm"
              disabled={(page + 1) * pageSize >= items.length}
              onClick={() => setPage((p) => p + 1)}
            >
              Next
            </Button>
          </div>
        </footer>
      </section>
      {editor && (
        <GroupEditor
          key={editor.id || "new"}
          initial={editor}
          connections={ps}
          onClose={() => setEditor(undefined)}
          onSaved={() => {
            setEditor(undefined);
            refresh((v) => v + 1);
          }}
          onTest={(group, only, draft) => setTest({ group, only, draft })}
        />
      )}
      {test && (
        <TestGroup
          group={test.group}
          only={test.only}
          draft={test.draft}
          provider={ps.find((p) => p.id === test.group.providerId)}
          onClose={() => setTest(undefined)}
        />
      )}
      {remove && (
        <Dialog open onOpenChange={(o) => !o && setRemove(undefined)}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Delete secret group</DialogTitle>
              <DialogDescription>{remove.name}</DialogDescription>
            </DialogHeader>
            <DialogBody>
              {remove.usedBy
                ? "Used by " +
                  remove.usedBy +
                  " health checks (" +
                  (remove.usages ?? []).join(", ") +
                  "). Remove their credential bindings before deleting this group."
                : "Remove reference definitions? Provider credentials and health checks are preserved."}
            </DialogBody>
            {error && (
              <DialogFeedback title="Could not delete group" message={error} />
            )}
            <DialogFooter>
              <Button disabled={busy} onClick={() => setRemove(undefined)}>
                Cancel
              </Button>
              <Button
                variant="danger"
                disabled={busy || remove.usedBy > 0}
                onClick={() => void change(remove, true)}
              >
                Delete group
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
