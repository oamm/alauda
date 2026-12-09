import {
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type DragEvent,
} from "react";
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
  StatusRangeSelect,
  statusRangeValue,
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
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FieldDescription,
  FieldError,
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
  internal?: boolean;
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
  range?: string;
  defaultToMonitored?: boolean;
  publicUrl?: string;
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
  revision: number;
  checkRevision: string;
};
type Editing = {
  component: StatusComponent;
  groupId: string;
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
  onPreview,
}: {
  initial: StatusSettings;
  onPreview?: () => void;
}) {
  const formId = useId();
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
    [catalogQuery, setCatalogQuery] = useState(""),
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
    url = value.publicUrl || new URL("/status", window.location.origin).href;
  useEffect(() => {
    if (!dirty) return;
    const protectEdits = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", protectEdits);
    return () => window.removeEventListener("beforeunload", protectEdits);
  }, [dirty]);
  const patch = (p: Partial<StatusSettings>) => {
    setValue((v) => ({
      ...v,
      ...p,
      ...(p.groups ? { defaultToMonitored: false } : {}),
    }));
    setError("");
    setMessage("");
  };
  const allComponents = value.groups.flatMap((g) => g.components),
    identity = (c: { id: string; serviceId: string; environmentId: string; checkIds?: string[] }) =>
      JSON.stringify([c.serviceId, c.environmentId, c.serviceId ? "" : c.checkIds?.[0] ?? c.id]);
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
  const placed = new Set(allComponents.map(identity));
  const unplaced = services.filter(
    (service) =>
      !placed.has(identity(service)) &&
      (service.serviceName + " " + service.environmentName)
        .toLowerCase()
        .includes(catalogQuery.toLowerCase()),
  );
  const approvedEnvironments = new Set(
    value.publishedEnvironments.map((env) => env.id),
  );
  const stagedChecks = new Set(
    value.checkApprovals?.map((approval) => approval.id),
  );
  const approvedChecks = new Set(
    catalog.filter((check) => check.publicApproved).map((check) => check.id),
  );
  const effectivePublic = (component: StatusComponent) =>
    value.enabled &&
    component.visibility === "public" &&
    approvedEnvironments.has(component.environmentId) &&
    component.checkIds.length > 0 &&
    component.checkIds.every(
      (id) => approvedChecks.has(id) || stagedChecks.has(id),
    );
  function updateComponent(
    component: StatusComponent,
    changes: Partial<StatusComponent>,
  ) {
    patch({
      groups: value.groups.map((group) => ({
        ...group,
        components: group.components.map((entry) =>
          entry.id === component.id ? { ...entry, ...changes } : entry,
        ),
      })),
    });
  }
  function approveEnvironment(id: string, approved: boolean) {
    patch(
      approved
        ? {
            publishedEnvironments: [
              ...value.publishedEnvironments,
              { id, label: "" },
            ],
          }
        : {
            publishedEnvironments: value.publishedEnvironments.filter(
              (env) => env.id !== id,
            ),
            ...(allComponents.some(
              (component) =>
                component.environmentId === id &&
                component.visibility === "public",
            )
              ? {
                  groups: value.groups.map((group) => ({
                    ...group,
                    components: group.components.map((component) =>
                      component.environmentId === id &&
                      component.visibility === "public"
                        ? { ...component, visibility: "internal" }
                        : component,
                    ),
                  })),
                }
              : {}),
          },
    );
  }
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
      component: {
        id: uid(),
        serviceId: c.serviceId,
        environmentId: c.environmentId,
        displayName: c.serviceName,
        checkIds: c.serviceId ? [] : [c.id],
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
    const request = {
      ...value,
      checkApprovals: value.checkApprovals?.filter((a) => ids.has(a.id)),
    };
    delete request.publicUrl;
    return request;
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
  const selectedChecks = editing
    ? catalog.filter((c) => identity(c) === identity(editing.component))
    : [];
  const checked = selectedChecks.filter((check) =>
    editing?.component.checkIds.includes(check.id),
  );
  const hasUnavailableChecks =
    !!editing && checked.length !== editing.component.checkIds.length;
  const displayName = editing?.component.displayName.trim() ?? "";
  const nameError = !displayName
    ? "Enter a display name."
    : [...displayName].length > 100 || /\p{Cc}/u.test(displayName)
      ? "Use up to 100 characters without control characters."
      : "";
  const groupName =
    value.groups.find((group) => group.id === editing?.groupId)?.name.trim() ??
    "";
  const groupError = !groupName
    ? "Choose a named presentation group."
    : [...groupName].length > 80 || /\p{Cc}/u.test(groupName)
      ? "Choose a group with a valid name."
      : value.groups.some(
            (group) =>
              group.id !== editing?.groupId &&
              group.name.trim().toLowerCase() === groupName.toLowerCase(),
          )
        ? "Choose a group with a unique name."
        : "";
  const checksError = hasUnavailableChecks
    ? "Remove checks that no longer belong to this component."
    : !checked.length
      ? "Select at least one representative health check."
      : "";
  const environmentDisabled = access?.environments.some(
    (env) => env.id === editing?.component.environmentId && !env.enabled,
  );
  const publicUnavailable = environmentDisabled
    ? "Public is unavailable because this environment is disabled."
    : !editing || !approvedEnvironments.has(editing.component.environmentId)
      ? "Approve this environment under Published environments to make Public available."
      : "";
  const editInvalid =
    nameError ||
    groupError ||
    checksError ||
    (editing?.component.visibility === "public" && publicUnavailable);

  function applyComponent() {
    if (!editing || editInvalid) return;
    const { groupId } = editing;
    const component = { ...editing.component, displayName };
    const previous = allComponents.find((item) => item.id === component.id);
    const affected = new Set([
      ...(previous?.checkIds ?? []),
      ...component.checkIds,
    ]);
    const approvals =
      component.visibility === "public"
        ? checked
            .filter((check) => !check.publicApproved)
            .map((check) => ({
              id: check.id,
              revision: check.revision,
              checkRevision: check.checkRevision,
              displayName,
            }))
        : [];
    patch({
      checkApprovals: [
        ...(value.checkApprovals ?? []).filter(
          (approval) => !affected.has(approval.id),
        ),
        ...approvals,
      ],
      groups: value.groups.map((group) => ({
        ...group,
        components:
          group.id !== groupId
            ? group.components.filter((item) => item.id !== component.id)
            : group.components.some((item) => item.id === component.id)
              ? group.components.map((item) =>
                  item.id === component.id ? component : item,
                )
              : [...group.components, component],
      })),
    });
    setEditing(undefined);
  }
  return (
    <div
      className="status-composition-settings"
      onDragEnd={() => {
        drag.current = undefined;
        setDropTarget("");
      }}
    >
      <div className="status-settings-heading">
        <h2>Status page configuration</h2>
        {onPreview && (
          <Button variant="secondary" onClick={onPreview}>
            Preview saved page
          </Button>
        )}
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
          <p>
            {value.enabled ? "Public access enabled" : "Public access disabled"}
            {dirty ? " in this draft" : ""}
          </p>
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
          <Button asChild variant="secondary">
            <a href={url} target="_blank" rel="noopener noreferrer">
              <ExternalLink size={15} /> Open public page
            </a>
          </Button>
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
          <StatusRangeSelect
            label="Default history"
            value={statusRangeValue(value.range, value.days)}
            set={(range) => patch({ range, days: 0 })}
          />
          <FormField label="Public page description">
            <Textarea
              rows={2}
              maxLength={240}
              value={value.description}
              onChange={(e) => patch({ description: e.target.value })}
            />
          </FormField>
        </Card>
      </fieldset>
      <Card className="composition-card">
        <h2>Published environments</h2>
        <p>
          Approve environments explicitly. Public labels are required when more
          than one environment is published.
        </p>
        <div className="status-config-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Environment</th>
                <th scope="col">Public visibility</th>
                <th scope="col">Public label</th>
              </tr>
            </thead>
            <tbody>
              {access?.environments.map((e) => {
                const chosen = value.publishedEnvironments.find(
                  (v) => v.id === e.id,
                );
                return (
                  <tr key={e.id}>
                    <th scope="row">{e.name}</th>
                    <td>
                      <Checkbox
                        aria-label={"Approve " + e.name}
                        checked={!!chosen}
                        disabled={busy || (!chosen && !e.enabled)}
                        onCheckedChange={(v) =>
                          approveEnvironment(e.id, v === true)
                        }
                      />
                    </td>
                    <td>
                      {chosen && (
                        <Input
                          aria-label={"Public label for " + e.name}
                          placeholder="Approved public label (optional for one environment)"
                          maxLength={100}
                          value={chosen.label}
                          onChange={(event) =>
                            patch({
                              publishedEnvironments:
                                value.publishedEnvironments.map((v) =>
                                  v.id === e.id
                                    ? { ...v, label: event.target.value }
                                    : v,
                                ),
                            })
                          }
                        />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </Card>
      <section className="composition-card status-visibility">
        <h2>Component visibility</h2>
        {value.defaultToMonitored && (
          <p>Overview shows monitored services until you configure a layout.</p>
        )}
        <div className="status-component-filters">
          <Input
            type="search"
            aria-label="Search services"
            placeholder="Search services"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
          <Select
            aria-label="Catalog environment"
            value={environment}
            onChange={(event) => setEnvironment(event.target.value)}
          >
            <option value="">All environments</option>
            {access?.environments.map((env) => (
              <option key={env.id} value={env.id}>
                {env.name}
              </option>
            ))}
          </Select>
          <Select
            aria-label="Catalog category"
            value={category}
            onChange={(event) => setCategory(event.target.value)}
          >
            <option value="">All categories</option>
            {categories.map(([id, name]) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </Select>
        </div>
        {catalogState.error && (
          <Alert tone="danger" title="Catalog unavailable">
            {catalogState.error}
          </Alert>
        )}
        <div className="status-config-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Component</th>
                <th scope="col">Environment</th>
                <th scope="col">Internal</th>
                <th scope="col">Public</th>
              </tr>
            </thead>
            <tbody>
              {available.map((service) => {
                const group = value.groups.find((group) =>
                  group.components.some(
                    (entry) => identity(entry) === identity(service),
                  ),
                );
                const component = group?.components.find(
                  (entry) => identity(entry) === identity(service),
                );
                const name =
                  service.serviceName + " in " + service.environmentName;
                const environmentApproved = approvedEnvironments.has(
                  service.environmentId,
                );
                return (
                  <tr key={identity(service)}>
                    <th scope="row">{service.serviceName}</th>
                    <td>{service.environmentName}</td>
                    <td>
                      <Checkbox
                        aria-label={"Include " + name + " internally"}
                        checked={!!component && component.internal !== false}
                        disabled={busy}
                        onCheckedChange={(checked) =>
                          component
                            ? updateComponent(component, {
                                internal: checked === true,
                              })
                            : add(service)
                        }
                      />
                    </td>
                    <td>
                      <Checkbox
                        aria-label={"Publish " + name}
                        checked={component?.visibility === "public"}
                        disabled={busy || !component || !environmentApproved}
                        onCheckedChange={(checked) => {
                          if (!component || !group) return;
                          if (checked)
                            setEditing({
                              component: { ...component, visibility: "public" },
                              groupId: group.id,
                            });
                          else
                            updateComponent(component, {
                              visibility: "internal",
                            });
                        }}
                      />
                      {!environmentApproved && (
                        <small>Approve environment first</small>
                      )}
                      {environmentApproved && !component && (
                        <small>Add to layout first</small>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
        {!available.length && (
          <p>
            {catalogState.loading
              ? "Loading monitored services…"
              : "No monitored services match these filters."}
          </p>
        )}
      </section>
      <section>
        {value.migrationNotice && (
          <Alert tone="warning" title="Migration review required">
            {value.migrationNotice}
          </Alert>
        )}
        <h2>Page composition</h2>
        <p className="composition-support">
          Select services and arrange how their availability is displayed.
          Changes affect presentation only.
        </p>
        <div className="composition-designer">
          <Card className="composition-card composition-catalog">
            <h3>Available components</h3>
            <Input
              type="search"
              aria-label="Search available components"
              placeholder="Search available components"
              value={catalogQuery}
              onChange={(event) => setCatalogQuery(event.target.value)}
            />
            {unplaced.map((c) => {
              return (
                <div
                  className="catalog-component"
                  key={identity(c)}
                  draggable={!busy}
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
                    disabled={busy}
                    aria-label={
                      "Add " + c.serviceName + " " + c.environmentName
                    }
                    onClick={() => add(c)}
                  >
                    <Plus size={16} />
                  </Button>
                </div>
              );
            })}
            {!unplaced.length && (
              <p>
                {catalogState.loading
                  ? "Loading monitored services…"
                  : "No available components match the search."}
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
                          : c.internal === false
                            ? "Hidden"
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
              <p>Create a display group to arrange components.</p>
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
      <section className="composition-card status-publication-summary">
        <h2>Publication summary</h2>
        <dl>
          <div>
            <dt>Public environments</dt>
            <dd>{value.enabled ? approvedEnvironments.size : 0}</dd>
          </div>
          <div>
            <dt>Public components</dt>
            <dd>{allComponents.filter(effectivePublic).length}</dd>
          </div>
          <div>
            <dt>Internal-only components</dt>
            <dd>
              {
                allComponents.filter(
                  (component) =>
                    component.internal !== false && !effectivePublic(component),
                ).length
              }
            </dd>
          </div>
        </dl>
        <p>
          <LockKeyhole size={14} aria-hidden="true" /> Private endpoints and
          technical details stay private.
        </p>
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
            Cancel
          </Button>
          {dirty && (
            <Button disabled={busy} onClick={() => void showPreview(true)}>
              Preview draft
            </Button>
          )}
          <Button
            variant="primary"
            loading={busy}
            disabled={busy || !dirty || !value.title.trim()}
            onClick={() => void save()}
          >
            Save configuration
          </Button>
        </div>
      </footer>
      {editing && (
        <Dialog open onOpenChange={(o) => !o && setEditing(undefined)}>
          <DialogContent className="status-component-dialog">
            <DialogHeader>
              <DialogTitle>Configure status component</DialogTitle>
              <DialogDescription>
                {[
                  selectedChecks[0]?.serviceName ?? displayName,
                  selectedChecks[0]?.environmentName ??
                    access?.environments.find(
                      (env) => env.id === editing.component.environmentId,
                    )?.name,
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </DialogDescription>
            </DialogHeader>
            <DialogBody>
              <div className="component-form">
                <FormField label="Display name" error={nameError}>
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
                <FormField label="Presentation group" error={groupError}>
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
                <fieldset
                  className="component-fieldset"
                  aria-describedby={`${formId}-checks-hint${checksError ? ` ${formId}-checks-error` : ""}`}
                >
                  <legend>Representative health checks</legend>
                  <div className="component-choices">
                    {selectedChecks.map((c) => (
                      <label className="composition-check" key={c.id}>
                        <Checkbox
                          checked={editing.component.checkIds.includes(c.id)}
                          onCheckedChange={(v) =>
                            setEditing({
                              ...editing,
                              component: {
                                ...editing.component,
                                checkIds:
                                  v === true
                                    ? [...editing.component.checkIds, c.id]
                                    : editing.component.checkIds.filter(
                                        (id) => id !== c.id,
                                      ),
                              },
                            })
                          }
                        />
                        <span>{c.name}</span>
                      </label>
                    ))}
                    <FieldDescription id={`${formId}-checks-hint`}>
                      Only selected checks contribute to the displayed status.
                    </FieldDescription>
                    {checksError && (
                      <FieldError id={`${formId}-checks-error`}>
                        {checksError}
                      </FieldError>
                    )}
                    {hasUnavailableChecks && (
                      <Button
                        onClick={() =>
                          setEditing({
                            ...editing,
                            component: {
                              ...editing.component,
                              checkIds: checked.map((check) => check.id),
                            },
                          })
                        }
                      >
                        Remove unavailable checks
                      </Button>
                    )}
                  </div>
                </fieldset>
                <fieldset className="component-fieldset">
                  <legend>Visibility</legend>
                  <div className="component-choices">
                    {(
                      [
                        [
                          "internal",
                          "Internal only",
                          "Visible to authenticated users.",
                        ],
                        [
                          "public",
                          "Public",
                          "Include this component on the public status page.",
                        ],
                      ] as const
                    ).map(([visibility, label, description]) => (
                      <label
                        className="alauda-choice component-visibility-choice"
                        key={visibility}
                      >
                        <input
                          className="alauda-radio"
                          type="radio"
                          name={`${formId}-visibility`}
                          aria-labelledby={`${formId}-${visibility}-label`}
                          aria-describedby={`${formId}-${visibility}-hint${visibility === "public" && publicUnavailable ? ` ${formId}-public-unavailable` : ""}`}
                          checked={editing.component.visibility === visibility}
                          disabled={
                            visibility === "public" && !!publicUnavailable
                          }
                          onChange={() =>
                            setEditing({
                              ...editing,
                              component: {
                                ...editing.component,
                                visibility,
                                ...(visibility === "internal"
                                  ? { internal: true }
                                  : {}),
                              },
                            })
                          }
                        />
                        <span>
                          <span id={`${formId}-${visibility}-label`}>
                            {label}
                          </span>
                          <small id={`${formId}-${visibility}-hint`}>
                            {description}
                          </small>
                        </span>
                      </label>
                    ))}
                    {publicUnavailable && (
                      <FieldDescription id={`${formId}-public-unavailable`}>
                        {publicUnavailable}
                      </FieldDescription>
                    )}
                  </div>
                </fieldset>
              </div>
            </DialogBody>
            <DialogFooter>
              <DialogCancel onClick={() => setEditing(undefined)}>
                Cancel
              </DialogCancel>
              <Button
                variant="primary"
                disabled={!!editInvalid || busy}
                onClick={applyComponent}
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
    </div>
  );
}
