import { restRequest } from "../api";
import { useContext, useRef, useState, type DragEvent } from "react";
import {
  GripVertical,
  Plus,
  Folder,
  LockKeyhole,
  ExternalLink,
} from "lucide-react";
import { PolicyAccess } from "./NetworkSecurity";
import { send, errorText, useAdminData } from "./AdministrationUI";
import {
  serviceStatusSettingsURL,
  StatusPresentation,
  type Snapshot,
  type StatusItem,
} from "./ServiceStatus";
import {
  Alert,
  Button,
  Card,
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
  Checkbox,
  ActionMenu,
} from "./ui";
import "./status-composition.css";
export type StatusComponent = {
  id: string;
  serviceId: string;
  environmentId: string;
  displayName: string;
  checkIds: string[];
  visibility: "internal" | "public";
};
export type PresentationGroup = {
  id: string;
  name: string;
  components: StatusComponent[];
};
type CheckApproval = {
  id: string;
  revision: number;
  checkRevision: string;
  displayName: string;
};
export type StatusSettings = {
  checkApprovals?: CheckApproval[];
  migrationNotice?: string;
  enabled: boolean;
  title: string;
  description: string;
  days: number;
  groupByCategory: boolean;
  revision: number;
  groups: PresentationGroup[];
  publishedEnvironments: { id: string; label: string }[];
};
type CatalogCheck = {
  id: string;
  name: string;
  serviceId: string;
  serviceName: string;
  environmentId: string;
  environmentName: string;
  categoryId: string;
  category: string;
  publicApproved: boolean;
};
type Editing = {
  component: StatusComponent;
  groupId: string;
  fresh: boolean;
  approvals?: CheckApproval[];
};
type DragItem = {
  kind: "group" | "component" | "catalog";
  id: string;
  groupId?: string;
};
const uid = () => crypto.randomUUID();
function move<T>(values: T[], from: number, to: number) {
  const next = [...values];
  const [value] = next.splice(from, 1);
  next.splice(Math.max(0, to), 0, value);
  return next;
}
export function StatusCompositionFields({
  initial,
}: {
  initial: StatusSettings;
}) {
  const access = useContext(PolicyAccess),
    [value, setValue] = useState<StatusSettings>({
      ...initial,
      groups: initial.groups ?? [],
      publishedEnvironments: initial.publishedEnvironments ?? [],
    }),
    [saved, setSaved] = useState(value),
    [revision, refresh] = useState(0);
  const catalogState = useAdminData<{ items: CatalogCheck[] }>(
      serviceStatusSettingsURL + "/catalog",
      revision,
    ),
    catalog = catalogState.data?.items ?? [];
  const [query, setQuery] = useState(""),
    [environment, setEnvironment] = useState(""),
    [category, setCategory] = useState(""),
    [newGroup, setNewGroup] = useState(""),
    [editing, setEditing] = useState<Editing>(),
    [remove, setRemove] = useState<PresentationGroup>(),
    [error, setError] = useState(""),
    [message, setMessage] = useState(""),
    [busy, setBusy] = useState(false),
    [preview, setPreview] = useState<{
      public: boolean;
      data?: Snapshot<StatusItem>;
    }>(),
    [dropTarget, setDropTarget] = useState("");
  const pending = useRef(false),
    drag = useRef<DragItem>();
  const dirty = JSON.stringify(value) !== JSON.stringify(saved),
    url = new URL("/status", window.location.origin).href;
  const patch = (p: Partial<StatusSettings>) => {
    setValue((v) => ({ ...v, ...p }));
    setError("");
    setMessage("");
  };
  const allComponents = value.groups.flatMap((g) => g.components),
    identity = (c: { serviceId: string; environmentId: string }) =>
      c.serviceId + "|" + c.environmentId;
  const services = [...new Map(catalog.map((c) => [identity(c), c])).values()];
  const categories = [
    ...new Map(
      catalog
        .filter((c) => c.categoryId)
        .map((c) => [c.categoryId, c.category]),
    ).entries(),
  ];
  const available = services.filter(
    (c) =>
      (!environment || c.environmentId === environment) &&
      (!category || c.categoryId === category) &&
      (c.serviceName + " " + c.category)
        .toLowerCase()
        .includes(query.toLowerCase()),
  );
  function groupPatch(id: string, p: Partial<PresentationGroup>) {
    patch({
      groups: value.groups.map((g) => (g.id === id ? { ...g, ...p } : g)),
    });
  }
  function addGroup() {
    if (!newGroup.trim()) return;
    if (
      value.groups.some(
        (g) => g.name.toLowerCase() === newGroup.trim().toLowerCase(),
      )
    ) {
      setError("Choose a unique group name.");
      return;
    }
    patch({
      groups: [
        ...value.groups,
        { id: uid(), name: newGroup.trim(), components: [] },
      ],
    });
    setNewGroup("");
  }
  function add(c: CatalogCheck, groupId = value.groups[0]?.id) {
    if (!groupId) {
      setError("Create a presentation group first.");
      return;
    }
    setEditing({
      groupId,
      fresh: true,
      component: {
        id: uid(),
        serviceId: c.serviceId,
        environmentId: c.environmentId,
        displayName: c.serviceName,
        checkIds: [],
        visibility: "internal",
      },
    });
  }
  function moveComponent(id: string, to: string, index?: number) {
    const c = allComponents.find((c) => c.id === id);
    if (!c) return;
    patch({
      groups: value.groups.map((g) => {
        const list = g.components.filter((c) => c.id !== id);
        if (g.id === to) list.splice(index ?? list.length, 0, c);
        return { ...g, components: list };
      }),
    });
  }
  function start(e: DragEvent, item: DragItem) {
    drag.current = item;
    e.dataTransfer.effectAllowed = item.kind === "catalog" ? "copy" : "move";
    e.dataTransfer.setData("application/x-alauda-status", JSON.stringify(item));
  }
  function drop(e: DragEvent, groupId: string, index?: number) {
    e.preventDefault();
    e.stopPropagation();
    const item = drag.current;
    drag.current = undefined;
    setDropTarget("");
    if (!item) return;
    if (item.kind === "group") {
      const from = value.groups.findIndex((g) => g.id === item.id),
        to = value.groups.findIndex((g) => g.id === groupId);
      if (from >= 0 && to >= 0) patch({ groups: move(value.groups, from, to) });
    } else if (item.kind === "component")
      moveComponent(item.id, groupId, index);
    else {
      const c = services.find((c) => identity(c) === item.id);
      if (c && !allComponents.some((v) => identity(v) === identity(c)))
        add(c, groupId);
    }
  }
  function publicationDraft() {
    const ids = new Set(
      value.groups.flatMap((g) =>
        g.components
          .filter((c) => c.visibility === "public")
          .flatMap((c) => c.checkIds),
      ),
    );
    return {
      ...value,
      checkApprovals: value.checkApprovals?.filter((a) => ids.has(a.id)),
    };
  }
  async function save() {
    if (pending.current || !dirty) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      const s = await send<StatusSettings>(serviceStatusSettingsURL, "PUT", {
        ...publicationDraft(),
        title: value.title.trim(),
        description: value.description.replace(/\r\n?|\n/g, " ").trim(),
      });
      setValue(s);
      setSaved(s);
      refresh((r) => r + 1);
      setMessage("Status page configuration saved.");
    } catch (e) {
      setError(errorText(e));
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  async function showPreview(publicView: boolean) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const data = await send<Snapshot<StatusItem>>(
        serviceStatusSettingsURL + "/preview",
        "POST",
        { settings: publicationDraft(), public: publicView },
      );
      setPreview({ public: publicView, data });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  async function approve() {
    if (!editing || busy) return;
    setBusy(true);
    setError("");
    try {
      const approvals: CheckApproval[] = [];
      for (const id of editing.component.checkIds) {
        if (catalog.some((c) => c.id === id && c.publicApproved)) continue;
        const before = await restRequest<{
          revision: number;
          checkRevision: string;
        }>(serviceStatusSettingsURL + "/checks/" + encodeURIComponent(id));
        approvals.push({
          id,
          revision: before.revision,
          checkRevision: before.checkRevision,
          displayName: editing.component.displayName,
        });
      }
      setEditing({ ...editing, approvals });
      setMessage("Publication approvals are staged. Save changes to publish.");
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  const selectedChecks = editing
    ? catalog.filter(
        (c) =>
          c.serviceId === editing.component.serviceId &&
          c.environmentId === editing.component.environmentId,
      )
    : [];
  const publicEligible =
    !!editing &&
    value.publishedEnvironments.some(
      (e) => e.id === editing.component.environmentId,
    ) &&
    editing.component.checkIds.length > 0 &&
    editing.component.checkIds.every((id) =>
      selectedChecks.some(
        (c) =>
          c.id === id &&
          (c.publicApproved ||
            [
              ...(value.checkApprovals ?? []),
              ...(editing.approvals ?? []),
            ].some((a) => a.id === id)),
      ),
    );
  const editInvalid = editing
    ? !editing.component.displayName.trim()
      ? "Enter a display name."
      : !editing.component.checkIds.length
        ? "Select at least one representative health check."
        : editing.component.visibility === "public" && !publicEligible
          ? "Approve the environment and every selected check before publication."
          : ""
    : "";
  return (
    <div
      className="status-composition-settings"
      onDragEnd={() => {
        drag.current = undefined;
        setDropTarget("");
      }}
    >
      <div className="status-settings-heading">
        <p>Configure appearance, access and monitored components.</p>
        <Button asChild variant="secondary">
          <a href={url} target="_blank" rel="noopener noreferrer">
            <ExternalLink size={15} /> Open public page
          </a>
        </Button>
      </div>
      <fieldset disabled={busy} className="status-settings-grid">
        <Card
          className="composition-card"
          role="region"
          aria-labelledby="public-status-access-heading"
        >
          <h2 id="public-status-access-heading">Public access</h2>
          <FormField label="Enable public status page">
            <Switch
              checked={value.enabled}
              onCheckedChange={(enabled) => patch({ enabled })}
            />
          </FormField>
          <FormField label="Public URL">
            <div className="status-url">
              <Input readOnly value={url} />
              <Button
                onClick={() =>
                  void navigator.clipboard.writeText(url).then(
                    () => setMessage("Public link copied."),
                    () => setError("Clipboard unavailable."),
                  )
                }
              >
                Copy
              </Button>
            </div>
          </FormField>
          <p>
            Anonymous visitors see only explicitly approved components. Verify
            the visitor-accessible URL before sharing.
          </p>
        </Card>
        <Card
          className="composition-card"
          role="region"
          aria-labelledby="public-status-appearance-heading"
        >
          <h2 id="public-status-appearance-heading">Page appearance</h2>
          <FormField label="Public page title">
            <Input
              maxLength={100}
              value={value.title}
              onChange={(e) => patch({ title: e.target.value })}
            />
          </FormField>
          <FormField label="Public page description">
            <Textarea
              rows={2}
              maxLength={240}
              value={value.description}
              onChange={(e) => patch({ description: e.target.value })}
            />
          </FormField>
          <FormField label="Historical range">
            <Select
              value={value.days}
              onChange={(e) => patch({ days: Number(e.target.value) })}
            >
              {[7, 30, 90].map((n) => (
                <option key={n} value={n}>
                  {n} days
                </option>
              ))}
            </Select>
          </FormField>
        </Card>
      </fieldset>
      <Card className="composition-card">
        <h2>Published environments</h2>
        <p>
          Approve environments explicitly. Public labels are required when more
          than one environment is published.
        </p>
        <div className="published-environments">
          {access?.environments.map((e) => {
            const chosen = value.publishedEnvironments.find(
              (v) => v.id === e.id,
            );
            return (
              <div key={e.id}>
                <label>
                  <Checkbox
                    checked={!!chosen}
                    onCheckedChange={(v) =>
                      patch({
                        publishedEnvironments: v
                          ? [
                              ...value.publishedEnvironments,
                              { id: e.id, label: "" },
                            ]
                          : value.publishedEnvironments.filter(
                              (v) => v.id !== e.id,
                            ),
                      })
                    }
                  />
                  {e.name}
                </label>
                {chosen && (
                  <Input
                    aria-label={"Public label for " + e.name}
                    placeholder="Approved public label (optional for one environment)"
                    maxLength={100}
                    value={chosen.label}
                    onChange={(event) =>
                      patch({
                        publishedEnvironments: value.publishedEnvironments.map(
                          (v) =>
                            v.id === e.id
                              ? { ...v, label: event.target.value }
                              : v,
                        ),
                      })
                    }
                  />
                )}
              </div>
            );
          })}
        </div>
      </Card>
      <section>
        {value.migrationNotice && (
          <Alert tone="warning" title="Migration review required">
            {value.migrationNotice}
          </Alert>
        )}
        <h2>Status page composition</h2>
        <p className="composition-support">
          Select services and arrange how their availability is displayed.
          Changes affect presentation only.
        </p>
        <div className="composition-designer">
          <Card className="composition-card composition-catalog">
            <h3>Available components</h3>
            <Input
              aria-label="Search services"
              placeholder="Search services…"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            <Select
              aria-label="Catalog environment"
              value={environment}
              onChange={(e) => setEnvironment(e.target.value)}
            >
              <option value="">All environments</option>
              {access?.environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
            <Select
              aria-label="Catalog category"
              value={category}
              onChange={(e) => setCategory(e.target.value)}
            >
              <option value="">All categories</option>
              {categories.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </Select>
            {catalogState.error && (
              <Alert tone="danger" title="Catalog unavailable">
                {catalogState.error}
              </Alert>
            )}
            {available.map((c) => {
              const included = allComponents.some(
                (v) => identity(v) === identity(c),
              );
              return (
                <div
                  className="catalog-component"
                  key={identity(c)}
                  draggable={!included}
                  onDragStart={(e) =>
                    start(e, { kind: "catalog", id: identity(c) })
                  }
                >
                  <Folder size={18} />
                  <div>
                    <strong>{c.serviceName}</strong>
                    <small>
                      {c.category || "Uncategorized"} ·{" "}
                      {
                        catalog.filter((v) => identity(v) === identity(c))
                          .length
                      }{" "}
                      health checks
                    </small>
                    <small>{c.environmentName}</small>
                  </div>
                  <Button
                    size="sm"
                    disabled={included || busy}
                    aria-label={
                      "Add " + c.serviceName + " " + c.environmentName
                    }
                    onClick={() => add(c)}
                  >
                    {included ? "Added" : <Plus size={16} />}
                  </Button>
                </div>
              );
            })}
            {!available.length && (
              <p>
                {catalogState.loading
                  ? "Loading monitored services…"
                  : "No monitored services match these filters."}
              </p>
            )}
          </Card>
          <Card className="composition-card composition-layout">
            <h3>Page layout</h3>
            {value.groups.map((g, gi) => (
              <section
                key={g.id}
                className="presentation-group"
                data-drop={dropTarget === g.id}
                onDragOver={(e) => {
                  e.preventDefault();
                  setDropTarget(g.id);
                }}
                onDragLeave={(e) => {
                  if (!e.currentTarget.contains(e.relatedTarget as Node))
                    setDropTarget("");
                }}
                onDrop={(e) => drop(e, g.id)}
              >
                <header>
                  <button
                    type="button"
                    className="composition-drag-handle"
                    aria-label={"Drag group " + g.name}
                    draggable
                    onDragStart={(e) => start(e, { kind: "group", id: g.id })}
                  >
                    <GripVertical size={16} />
                  </button>
                  <Input
                    aria-label={"Group name " + (gi + 1)}
                    value={g.name}
                    maxLength={80}
                    onChange={(e) => groupPatch(g.id, { name: e.target.value })}
                  />
                  <small>{g.components.length}</small>
                  <ActionMenu
                    label={"Actions for group " + g.name}
                    items={[
                      {
                        label: "Move up",
                        disabled: gi === 0,
                        onSelect: () =>
                          patch({ groups: move(value.groups, gi, gi - 1) }),
                      },
                      {
                        label: "Move down",
                        disabled: gi === value.groups.length - 1,
                        onSelect: () =>
                          patch({ groups: move(value.groups, gi, gi + 1) }),
                      },
                      {
                        label: "Remove group",
                        destructive: true,
                        onSelect: () => setRemove(g),
                      },
                    ]}
                  />
                </header>
                {g.components.map((c, ci) => (
                  <div
                    className="presentation-component"
                    key={c.id}
                    onDragOver={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      setDropTarget(c.id);
                    }}
                    data-drop={dropTarget === c.id}
                    onDrop={(e) => drop(e, g.id, ci)}
                  >
                    <button
                      type="button"
                      className="composition-drag-handle"
                      aria-label={"Drag component " + c.displayName}
                      draggable
                      onDragStart={(e) => {
                        e.stopPropagation();
                        start(e, {
                          kind: "component",
                          id: c.id,
                          groupId: g.id,
                        });
                      }}
                    >
                      <GripVertical size={16} />
                    </button>
                    <div className="component-identity">
                      <strong>{c.displayName}</strong>
                      <small>
                        {catalog.find((v) => identity(v) === identity(c))
                          ?.environmentName ?? "Unavailable environment"}{" "}
                        · {c.checkIds.length} checks ·{" "}
                        {c.visibility === "public"
                          ? "Internal and public"
                          : "Internal only"}
                      </small>
                    </div>
                    <ActionMenu
                      triggerClassName="component-actions"
                      label={"Actions for " + c.displayName}
                      items={[
                        {
                          label: "Configure component",
                          onSelect: () =>
                            setEditing({
                              component: { ...c, checkIds: [...c.checkIds] },
                              groupId: g.id,
                              fresh: false,
                            }),
                        },
                        {
                          label: "Move up",
                          disabled: ci === 0,
                          onSelect: () => moveComponent(c.id, g.id, ci - 1),
                        },
                        {
                          label: "Move down",
                          disabled: ci === g.components.length - 1,
                          onSelect: () => moveComponent(c.id, g.id, ci + 1),
                        },
                        {
                          label: "Remove from composition",
                          destructive: true,
                          onSelect: () =>
                            groupPatch(g.id, {
                              components: g.components.filter(
                                (v) => v.id !== c.id,
                              ),
                            }),
                        },
                      ]}
                    />
                    <Select
                      aria-label={"Move " + c.displayName + " to group"}
                      value={g.id}
                      onChange={(e) => moveComponent(c.id, e.target.value)}
                    >
                      {value.groups.map((v) => (
                        <option key={v.id} value={v.id}>
                          {v.name}
                        </option>
                      ))}
                    </Select>
                  </div>
                ))}
                {!g.components.length && (
                  <p className="composition-drop-hint">
                    Add a service from the catalog or drop it here.
                  </p>
                )}
              </section>
            ))}
            {!value.groups.length && (
              <p>
                Create a presentation group to begin. The internal All monitored
                services view remains available.
              </p>
            )}
            <div className="composition-add-group">
              <Input
                aria-label="New group name"
                placeholder="Group name"
                maxLength={80}
                value={newGroup}
                onChange={(e) => setNewGroup(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    addGroup();
                  }
                }}
              />
              <Button disabled={!newGroup.trim() || busy} onClick={addGroup}>
                <Plus size={15} /> Add group
              </Button>
            </div>
          </Card>
        </div>
      </section>
      {error && (
        <Alert
          tone="danger"
          title="Status page configuration could not be applied"
        >
          {error}
        </Alert>
      )}
      <footer className="composition-save-footer">
        <span role="status">
          {dirty ? "Unsaved changes" : message || "Configuration is saved"}
        </span>
        <div>
          <Button
            disabled={!dirty || busy}
            onClick={() => {
              setValue(saved);
              setError("");
            }}
          >
            Discard
          </Button>
          <Button disabled={busy} onClick={() => void showPreview(false)}>
            Internal preview
          </Button>
          <Button disabled={busy} onClick={() => void showPreview(true)}>
            Public preview
          </Button>
          <Button
            variant="primary"
            loading={busy}
            disabled={busy || !dirty || !value.title.trim()}
            onClick={() => void save()}
          >
            Save changes
          </Button>
        </div>
      </footer>
      {editing && (
        <Dialog open onOpenChange={(o) => !o && setEditing(undefined)}>
          <DialogContent className="status-component-dialog">
            <DialogHeader>
              <DialogTitle>Configure status component</DialogTitle>
              <DialogDescription>
                {selectedChecks[0]?.serviceName} ·{" "}
                {selectedChecks[0]?.environmentName}
              </DialogDescription>
            </DialogHeader>
            <DialogBody>
              <div className="component-form">
                <FormField label="Display name">
                  <Input
                    value={editing.component.displayName}
                    maxLength={100}
                    onChange={(e) =>
                      setEditing({
                        ...editing,
                        component: {
                          ...editing.component,
                          displayName: e.target.value,
                        },
                      })
                    }
                  />
                </FormField>
                <FormField label="Presentation group">
                  <Select
                    value={editing.groupId}
                    onChange={(e) =>
                      setEditing({ ...editing, groupId: e.target.value })
                    }
                  >
                    {value.groups.map((g) => (
                      <option key={g.id} value={g.id}>
                        {g.name}
                      </option>
                    ))}
                  </Select>
                </FormField>
                <h3>Representative health checks</h3>
                {selectedChecks.map((c) => (
                  <label className="composition-check" key={c.id}>
                    <Checkbox
                      checked={editing.component.checkIds.includes(c.id)}
                      onCheckedChange={(v) =>
                        setEditing({
                          ...editing,
                          component: {
                            ...editing.component,
                            checkIds: v
                              ? [...editing.component.checkIds, c.id]
                              : editing.component.checkIds.filter(
                                  (id) => id !== c.id,
                                ),
                          },
                        })
                      }
                    />
                    <span>{c.name}</span>
                    <small>
                      {c.publicApproved ? "Public approved" : "Internal"}
                    </small>
                  </label>
                ))}
                <p>
                  Only selected checks contribute to the displayed status.
                  Future checks are never included automatically.
                </p>
                <FormField label="Visibility">
                  <Select
                    value={editing.component.visibility}
                    onChange={(e) =>
                      setEditing({
                        ...editing,
                        component: {
                          ...editing.component,
                          visibility: e.target.value as "internal" | "public",
                        },
                      })
                    }
                  >
                    <option value="internal">Internal only</option>
                    <option value="public">Internal and public</option>
                  </Select>
                </FormField>
                {editing.component.visibility === "public" && (
                  <Alert tone="warning" title="Public exposure">
                    <p>
                      Public name: {editing.component.displayName}. Group:{" "}
                      {value.groups.find((g) => g.id === editing.groupId)?.name}
                      . Only sanitized availability for explicitly approved
                      checks and environments is published.
                    </p>
                    {!publicEligible && (
                      <Button
                        disabled={
                          busy ||
                          !editing.component.checkIds.length ||
                          !editing.component.displayName.trim()
                        }
                        onClick={() => void approve()}
                      >
                        Approve selected checks for public exposure
                      </Button>
                    )}
                  </Alert>
                )}
              </div>
            </DialogBody>
            {(error || editInvalid) && (
              <DialogFeedback
                title={
                  error ? "Operation failed" : "Review component configuration"
                }
                tone={error ? "danger" : "warning"}
                message={error || editInvalid}
              />
            )}
            <DialogFooter>
              <DialogCancel onClick={() => setEditing(undefined)}>
                Cancel
              </DialogCancel>
              <Button
                variant="primary"
                disabled={!!editInvalid || busy}
                onClick={() => {
                  const e = editing;
                  patch({
                    checkApprovals: [
                      ...(value.checkApprovals ?? []).filter(
                        (a) => !e.component.checkIds.includes(a.id),
                      ),
                      ...(e.approvals ?? value.checkApprovals ?? [])
                        .filter((a) => e.component.checkIds.includes(a.id))
                        .map((a) => ({
                          ...a,
                          displayName: e.component.displayName,
                        })),
                    ],
                    groups: value.groups.map((g) => ({
                      ...g,
                      components:
                        g.id === e.groupId
                          ? g.components.some((c) => c.id === e.component.id)
                            ? g.components.map((c) =>
                                c.id === e.component.id ? e.component : c,
                              )
                            : [...g.components, e.component]
                          : g.components.filter((c) => c.id !== e.component.id),
                    })),
                  });
                  setEditing(undefined);
                }}
              >
                Apply
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {remove && (
        <Dialog open onOpenChange={(o) => !o && setRemove(undefined)}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Remove presentation group</DialogTitle>
              <DialogDescription>{remove.name}</DialogDescription>
            </DialogHeader>
            <DialogBody>
              Remove this group and its {remove.components.length} presentation
              components? Services, checks and historical results are preserved.
              Components return to the catalog.
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setRemove(undefined)}>Cancel</Button>
              <Button
                variant="danger"
                onClick={() => {
                  patch({
                    groups: value.groups.filter((g) => g.id !== remove.id),
                  });
                  setRemove(undefined);
                }}
              >
                Remove group
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {preview && (
        <Dialog open onOpenChange={(o) => !o && setPreview(undefined)}>
          <DialogContent size="lg" className="status-draft-dialog">
            <DialogHeader>
              <DialogTitle>
                {preview.public ? "Public" : "Internal"} preview · Draft
              </DialogTitle>
              <DialogDescription>
                Unsaved configuration. This preview is authenticated and is
                never published.
              </DialogDescription>
            </DialogHeader>
            <DialogBody>
              {preview.data && <StatusPresentation snapshot={preview.data} />}
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setPreview(undefined)}>Close</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      <p className="composition-support">
        <LockKeyhole size={14} /> Public approval never exposes technical
        diagnostics, destinations or secret configuration.
      </p>
    </div>
  );
}
