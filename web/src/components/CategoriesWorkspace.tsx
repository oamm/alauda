import { useRef, useState, type FormEvent } from "react";
import { Lock, Plus } from "lucide-react";
import {
  deleteServiceCategory,
  saveServiceCategory,
  type CategoryDraft,
  type ServiceCategory,
  type ServiceCategoryCatalog,
} from "../api";
import { notify } from "./ui/sonner";
import { ServiceCategoryIcon } from "./ServiceCategoryIcon";
import { ServiceCategoryPicker } from "./ServiceCategoryPicker";
import {
  DialogFeedback,
  ActionMenu,
  Alert,
  Button,
  ContextualAction,
  Dialog,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogForm,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  Input,
  SearchInput,
  Select,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Textarea,
  Tooltip,
} from "./ui";

export type CategoryPermissions = {
  read: boolean;
  create: boolean;
  update: boolean;
  delete: boolean;
  assign: boolean;
  bulk: boolean;
};

type Props = {
  catalogue?: ServiceCategoryCatalog;
  error: string;
  permissions: CategoryPermissions;
  canOpenServices: boolean;
  onRetry: () => void;
  onChanged: () => Promise<void>;
  onServices: (categoryId: string) => void;
};

function colorName(value: string) {
  return value.charAt(0).toUpperCase() + value.slice(1);
}

export function CategoriesWorkspace(props: Props) {
  const [search, setSearch] = useState("");
  const [type, setType] = useState("all");
  const [editor, setEditor] = useState<ServiceCategory | "new">();
  const [deleting, setDeleting] = useState<ServiceCategory>();
  const [destination, setDestination] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const catalogue = props.catalogue;
  const categories = catalogue?.categories ?? [];
  const filtered = categories.filter(
    (item) =>
      (type === "all" || (type === "system") === item.isSystem) &&
      [item.name, item.description, item.key]
        .join(" ")
        .toLowerCase()
        .includes(search.trim().toLowerCase()),
  );
  const liveDeletion =
    categories.find((item) => item.id === deleting?.id) ?? deleting;
  async function remove(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!deleting || pending) return;
    setError("");
    setPending(true);
    try {
      const result = await deleteServiceCategory(deleting, destination);
      setDeleting(undefined);
      notify.success(
        "Category deleted",
        result.reassigned
          ? result.reassigned + " services reassigned."
          : undefined,
      );
      await props.onChanged();
    } catch (failure) {
      setError(
        failure instanceof Error
          ? failure.message
          : "Unable to delete the category.",
      );
      props.onRetry();
    } finally {
      setPending(false);
    }
  }
  return (
    <div className="service-category-admin">
      {props.permissions.create && catalogue && (
        <ContextualAction
          label="Create category"
          icon={Plus}
          onClick={() => setEditor("new")}
        />
      )}
      <div className="service-category-tools">
        <SearchInput
          aria-label="Search categories"
          placeholder="Search categories…"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
        <Select
          aria-label="Category type"
          value={type}
          onChange={(event) => setType(event.target.value)}
        >
          <option value="all">All</option>
          <option value="system">System</option>
          <option value="custom">Custom</option>
        </Select>
      </div>
      {props.error && (
        <Alert tone="danger" title="Categories unavailable">
          {props.error}
          <Button variant="link" onClick={props.onRetry}>
            Retry
          </Button>
        </Alert>
      )}
      {!catalogue ? (
        !props.error && <Skeleton className="h-48" />
      ) : !filtered.length ? (
        <EmptyState
          title={
            search || type !== "all"
              ? "No matching categories"
              : "No categories"
          }
          description="Try a different category type or search term."
        />
      ) : (
        <Table aria-label="Service categories">
          <TableHeader>
            <TableRow>
              <TableHead>Category</TableHead>
              <TableHead>Description</TableHead>
              <TableHead>Type</TableHead>
              <TableHead numeric>Services</TableHead>
              <TableHead>Actions</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {filtered.map((category) => (
              <TableRow key={category.id}>
                <TableCell>
                  <span className="service-category-label">
                    <ServiceCategoryIcon category={category} />
                    <strong>{category.name}</strong>
                  </span>
                </TableCell>
                <TableCell>{category.description || "—"}</TableCell>
                <TableCell>
                  {category.isSystem ? (
                    <Tooltip label="System categories are protected">
                      <span tabIndex={0} className="service-category-label">
                        <Lock size={14} aria-hidden="true" />
                        System
                      </span>
                    </Tooltip>
                  ) : (
                    "Custom"
                  )}
                </TableCell>
                <TableCell numeric>
                  {props.canOpenServices ? (
                    <Button
                      variant="link"
                      aria-label={"View services in " + category.name}
                      onClick={() => props.onServices(category.id)}
                    >
                      {category.serviceCount.toLocaleString()}
                    </Button>
                  ) : (
                    category.serviceCount.toLocaleString()
                  )}
                </TableCell>
                <TableCell>
                  {!category.isSystem &&
                    (props.permissions.update || props.permissions.delete) && (
                      <ActionMenu
                        label={"Actions for " + category.name}
                        items={[
                          ...(props.permissions.update
                            ? [
                                {
                                  label: "Edit",
                                  onSelect: () => setEditor(category),
                                },
                              ]
                            : []),
                          ...(props.permissions.delete
                            ? [
                                {
                                  label: "Delete",
                                  onSelect: () => {
                                    setDeleting(category);
                                    setDestination("");
                                    setError("");
                                  },
                                },
                              ]
                            : []),
                        ]}
                      />
                    )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {editor && catalogue && (
        <CategoryEditor
          initial={editor === "new" ? undefined : editor}
          catalogue={catalogue}
          onClose={() => setEditor(undefined)}
          onSaved={async () => {
            setEditor(undefined);
            await props.onChanged();
          }}
        />
      )}
      <Dialog
        open={!!deleting}
        onOpenChange={(open) => {
          if (!open && !pending) setDeleting(undefined);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete {deleting?.name}?</DialogTitle>
            <DialogDescription>
              {liveDeletion?.serviceCount
                ? liveDeletion.serviceCount.toLocaleString() +
                  " services will be moved to the destination category."
                : "Remove this custom category from the catalogue."}
            </DialogDescription>
          </DialogHeader>
          <DialogForm
            inDialog
            onSubmit={remove}
            actions={
              <>
                <Button
                  variant="ghost"
                  disabled={pending}
                  onClick={() => setDeleting(undefined)}
                >
                  Cancel
                </Button>
                <Button
                  type="submit"
                  variant="danger"
                  disabled={
                    pending || (!!liveDeletion?.serviceCount && !destination)
                  }
                  loading={pending}
                >
                  Delete category
                </Button>
              </>
            }
          >
            {error && <DialogFeedback title="Unable to delete category" message={error} />}
            {!!liveDeletion?.serviceCount && (
              <ServiceCategoryPicker
                label="Destination category"
                disabled={pending}
                value={destination}
                categories={categories.filter(({ id }) => id !== deleting?.id)}
                onChange={setDestination}
              />
            )}
          </DialogForm>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function CategoryEditor({
  initial,
  catalogue,
  onClose,
  onSaved,
}: {
  initial?: ServiceCategory;
  catalogue: ServiceCategoryCatalog;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const [draft, setDraft] = useState<CategoryDraft>(
    () =>
      initial ?? {
        name: "",
        description: "",
        iconKey: catalogue.iconKeys[0] ?? "",
        colorKey: catalogue.colorKeys[0] ?? "",
      },
  );
  const initialDraft = useRef(JSON.stringify(draft));
  const [search, setSearch] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  function change(patch: Partial<CategoryDraft>) {
    setDraft((value) => ({ ...value, ...patch }));
    setError("");
  }
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving) return;
    setSaving(true);
    setError("");
    try {
      // The API controls the key and system flag.
      const { name, description, iconKey, colorKey } = draft;
      const saved = await saveServiceCategory(
        { name, description, iconKey, colorKey },
        initial,
      );
      notify.success(
        initial ? "Category updated" : "Category created",
        saved.name,
      );
      await onSaved();
    } catch (failure) {
      setError(
        failure instanceof Error
          ? failure.message
          : "Unable to save the category.",
      );
    } finally {
      setSaving(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !saving) onClose();
      }}
    >
      <DialogContent dismissDirty={initialDraft.current !== JSON.stringify(draft)} dismissLocked={saving}>
        <DialogHeader>
          <DialogTitle>
            {initial ? "Edit category" : "Create category"}
          </DialogTitle>
          <DialogDescription>
            Choose how this category identifies its services.
          </DialogDescription>
        </DialogHeader>
        <DialogForm
          inDialog
          onSubmit={save}
          actions={
            <>
              <DialogCancel disabled={saving} variant="ghost" onClick={onClose}>
                Cancel
              </DialogCancel>
              <Button
                type="submit"
                variant="primary"
                loading={saving}
                disabled={saving || !draft.name.trim()}
              >
                Save
              </Button>
            </>
          }
        >
          {error && <DialogFeedback title="Unable to save category" message={error} />}
          <FormField label="Name">
            <Input
              required
              maxLength={80}
              value={draft.name}
              onChange={(event) => change({ name: event.target.value })}
              disabled={saving}
            />
          </FormField>
          <FormField label="Description">
            <Textarea
              maxLength={500}
              value={draft.description}
              onChange={(event) => change({ description: event.target.value })}
              disabled={saving}
            />
          </FormField>
          <fieldset disabled={saving} className="service-category-picker">
            <legend>Icon</legend>
            <SearchInput
              aria-label="Search icons"
              placeholder="Search icons…"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
            <div className="service-category-icon-picker">
              {catalogue.iconKeys
                .filter((key) => key.includes(search.trim().toLowerCase()))
                .map((key) => (
                  <Tooltip key={key} label={key}>
                    <Button
                      aria-label={key}
                      aria-pressed={draft.iconKey === key}
                      data-selected={draft.iconKey === key || undefined}
                      className="service-category-choice"
                      onClick={() => change({ iconKey: key })}
                    >
                      <ServiceCategoryIcon
                        category={{ iconKey: key, colorKey: draft.colorKey }}
                      />
                    </Button>
                  </Tooltip>
                ))}
            </div>
            {!catalogue.iconKeys.some((key) =>
              key.includes(search.trim().toLowerCase()),
            ) && (
              <p className="service-category-muted" role="status">
                No matching icons.
              </p>
            )}
          </fieldset>
          <fieldset disabled={saving} className="service-category-picker">
            <legend>Color</legend>
            <div className="service-category-swatches">
              {catalogue.colorKeys.map((key) => (
                <Tooltip key={key} label={colorName(key)}>
                  <Button
                    aria-label={colorName(key)}
                    aria-pressed={draft.colorKey === key}
                    data-selected={draft.colorKey === key || undefined}
                    className="service-category-choice"
                    onClick={() => change({ colorKey: key })}
                  >
                    <span
                      aria-hidden="true"
                      className="service-category-swatch"
                      data-category-color={key}
                    />
                  </Button>
                </Tooltip>
              ))}
            </div>
          </fieldset>
          <div
            className="service-category-preview"
            aria-label="Category preview"
          >
            <ServiceCategoryIcon category={draft} size={20} />
            <div>
              <strong>Service name</strong>
              <div className="service-category-muted">
                {draft.name.trim() || "Category name"}
              </div>
            </div>
          </div>
        </DialogForm>
      </DialogContent>
    </Dialog>
  );
}
