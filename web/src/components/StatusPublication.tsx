import {
  createContext,
  useContext,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { ExternalLink, Eye, Link2 } from "lucide-react";
import {
  PublicServiceStatus,
  publicStatusPagePath,
  serviceStatusSettingsURL,
} from "./ServiceStatus";
import { errorText, send, useAdminData } from "./AdministrationUI";
import {
  Alert,
  Button,
  Card,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FormField,
  Input,
  LoadingState,
  Select,
  Switch,
  Textarea,
} from "./ui";

export const StatusAdministration = createContext(false);

type Visibility = {
  visibility: "hidden" | "internal" | "public";
  displayName: string;
  description: string;
  publicCategory: string;
  affectsOverallStatus: boolean;
  revision: number;
  checkRevision: string;
  needsReview?: boolean;
};
type Settings = {
  enabled: boolean;
  title: string;
  description: string;
  days: number;
  groupByCategory: boolean;
  revision: number;
};

function VisibilityFields({
  initial,
  path,
  name,
  locked,
}: {
  initial: Visibility;
  path: string;
  name: string;
  locked: boolean;
}) {
  const [value, setValue] = useState(initial);
  const [saved, setSaved] = useState(initial);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const pending = useRef(false);
  const publicCheck = value.visibility === "public";
  const visible = value.visibility !== "hidden";
  const canSave =
    !locked &&
    !saving &&
    (!publicCheck || !!value.displayName.trim()) &&
    (value !== saved || !!value.needsReview);
  async function save() {
    if (!canSave || pending.current) return;
    pending.current = true;
    setSaving(true);
    setMessage("");
    setError("");
    try {
      const result = await send<Visibility>(path, "PUT", value);
      setValue(result);
      setSaved(result);
      setMessage("Status visibility saved.");
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      pending.current = false;
      setSaving(false);
    }
  }
  return (
    <>
      <fieldset
        className="status-publication-fields"
        disabled={locked || saving}
      >
        <FormField label="Visibility">
          <Select
            value={value.visibility}
            onChange={(event) =>
              setValue({
                ...value,
                visibility: event.target.value as Visibility["visibility"],
              })
            }
          >
            <option value="hidden">Hidden</option>
            <option value="internal">Internal</option>
            <option value="public">Public</option>
          </Select>
        </FormField>
        {visible && (
          <>
            <FormField
              label={publicCheck ? "Public display name" : "Display name"}
              hint={
                publicCheck
                  ? "Required for publication."
                  : "Defaults to the check name."
              }
            >
              <Input
                maxLength={100}
                value={value.displayName}
                onChange={(event) =>
                  setValue({ ...value, displayName: event.target.value })
                }
              />
            </FormField>
            <FormField label="Status description">
              <Input
                maxLength={240}
                value={value.description}
                onChange={(event) =>
                  setValue({ ...value, description: event.target.value })
                }
              />
            </FormField>
            {publicCheck && (
              <FormField
                label="Public category"
                hint="Optional approved label for public grouping."
              >
                <Input
                  maxLength={80}
                  value={value.publicCategory}
                  onChange={(event) =>
                    setValue({ ...value, publicCategory: event.target.value })
                  }
                />
              </FormField>
            )}
            <FormField label="Affects overall status">
              <Switch
                checked={value.affectsOverallStatus}
                onCheckedChange={(affectsOverallStatus) =>
                  setValue({ ...value, affectsOverallStatus })
                }
              />
            </FormField>
          </>
        )}
      </fieldset>
      {locked && (
        <p>Save any health check changes before changing its publication.</p>
      )}
      {publicCheck && (
        <Alert tone="warning" title="Anonymous publication">
          The display name, description, category, and aggregated evidence may
          become publicly accessible.
        </Alert>
      )}
      {value.needsReview && (
        <Alert tone="warning" title="Publication review required">
          The check configuration changed. Review it and save status visibility
          to publish it again.
        </Alert>
      )}
      {visible && (
        <div
          className="status-publication-preview"
          aria-label="Status row preview"
        >
          <strong>
            {value.displayName ||
              (publicCheck ? "Public display name required" : name)}
          </strong>
          {value.description && <span>{value.description}</span>}
        </div>
      )}
      {error && (
        <Alert tone="danger" title="Could not save status visibility">
          {error}
        </Alert>
      )}
      {message && <p role="status">{message}</p>}
      <div>
        <Button
          type="button"
          onClick={() => void save()}
          disabled={!canSave}
          loading={saving}
        >
          Save status visibility
        </Button>
      </div>
    </>
  );
}

export function HealthStatusVisibility({
  checkId,
  name,
  locked,
}: {
  checkId?: string;
  name: string;
  locked: boolean;
}) {
  const admin = useContext(StatusAdministration);
  const path =
    admin && checkId
      ? serviceStatusSettingsURL + "/checks/" + encodeURIComponent(checkId)
      : "";
  const details = useAdminData<Visibility>(path);
  if (!admin) return null;
  return (
    <section
      className="health-form-wide status-publication-section"
      aria-label="Status visibility"
    >
      <h3>Status visibility</h3>
      {!checkId ? (
        <p>
          New checks are hidden. Edit a saved check to configure its visibility.
        </p>
      ) : details.loading ? (
        <LoadingState label="Loading status visibility" />
      ) : details.error ? (
        <Alert tone="danger" title="Status visibility unavailable">
          {details.error}
        </Alert>
      ) : (
        details.data && (
          <VisibilityFields
            key={checkId}
            initial={details.data}
            path={path}
            name={name}
            locked={locked}
          />
        )
      )}
    </section>
  );
}

function PublicStatusFields({ initial }: { initial: Settings }) {
  const [value, setValue] = useState(initial);
  const [saved, setSaved] = useState(initial);
  const [saving, setSaving] = useState(false);
  const [preview, setPreview] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const pending = useRef(false);
  const url = new URL(publicStatusPagePath, window.location.origin);
  const loopback =
    /^127\./.test(url.hostname) ||
    url.hostname === "[::1]" ||
    url.hostname === "localhost" ||
    url.hostname.endsWith(".localhost");
  const draft = {
    ...value,
    title: value.title.trim(),
    description: value.description.replace(/\r\n?|\n/g, " ").trim(),
  };
  const dirty =
    draft.enabled !== saved.enabled ||
    draft.title !== saved.title ||
    draft.description !== saved.description ||
    draft.days !== saved.days ||
    draft.groupByCategory !== saved.groupByCategory;
  const canSave = dirty && draft.title !== "" && !saving;

  async function save(event: FormEvent) {
    event.preventDefault();
    if (pending.current || !canSave) return;
    pending.current = true;
    setSaving(true);
    setError("");
    setMessage("");
    try {
      const result = await send<Settings>(
        serviceStatusSettingsURL,
        "PUT",
        draft,
      );
      setValue(result);
      setSaved(result);
      setMessage("Public status settings saved.");
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      pending.current = false;
      setSaving(false);
    }
  }

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(url.href);
      setMessage("Public status link copied.");
    } catch {
      setMessage("Clipboard unavailable. Select the public URL to copy it.");
    }
  }

  return (
    <>
      <form onSubmit={(event) => void save(event)} className="settings-content">
        <fieldset disabled={saving} className="public-status-settings-fields">
          <Card
            className="settings-card shadow-none"
            aria-labelledby="public-status-access-heading"
          >
            <h2 id="public-status-access-heading">Public access</h2>
            <p>
              Anyone who can reach the page can view explicitly approved public
              health information without signing in.
            </p>
            <div className="public-status-switch-row">
              <FormField label="Enable public status page">
                <Switch
                  checked={value.enabled}
                  onCheckedChange={(enabled) => setValue({ ...value, enabled })}
                />
              </FormField>
              <span className="public-status-saved-state">
                {saved.enabled ? "Saved: enabled" : "Saved: disabled"}
              </span>
            </div>
            <div className="public-status-url-row">
              <FormField label="Public status URL">
                <Input
                  value={url.href}
                  readOnly
                  onFocus={(event) => event.target.select()}
                />
              </FormField>
              <div className="service-status-actions">
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  onClick={() => void copyLink()}
                >
                  <Link2 size={16} aria-hidden="true" /> Copy link
                </Button>
                {saved.enabled ? (
                  <Button size="sm" variant="secondary" asChild>
                    <a
                      href={url.href}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      <ExternalLink size={16} aria-hidden="true" /> Open public
                      page
                    </a>
                  </Button>
                ) : (
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    onClick={() => setPreview(true)}
                  >
                    <Eye size={16} aria-hidden="true" /> Preview public page
                  </Button>
                )}
              </div>
            </div>
            <p className="settings-supporting">
              {loopback
                ? "This URL opens on this device. Use the address visitors can reach before sharing."
                : "This URL uses the address in your browser. Verify that visitors can reach it before sharing."}
            </p>
          </Card>
          <Card
            className="settings-card shadow-none"
            aria-labelledby="public-status-appearance-heading"
          >
            <h2 id="public-status-appearance-heading">Page appearance</h2>
            <FormField label="Public page title">
              <Input
                required
                maxLength={100}
                value={value.title}
                onChange={(event) =>
                  setValue({ ...value, title: event.target.value })
                }
              />
            </FormField>
            <FormField
              label="Public page description"
              hint="Line breaks are saved as spaces."
            >
              <Textarea
                rows={3}
                maxLength={240}
                value={value.description}
                onChange={(event) =>
                  setValue({ ...value, description: event.target.value })
                }
              />
            </FormField>
          </Card>
          <Card
            className="settings-card shadow-none"
            aria-labelledby="public-status-history-heading"
          >
            <h2 id="public-status-history-heading">
              History &amp; organization
            </h2>
            <FormField
              label="Public historical range"
              className="public-status-range"
            >
              <Select
                value={value.days}
                onChange={(event) =>
                  setValue({ ...value, days: Number(event.target.value) })
                }
              >
                {[7, 30, 90].map((days) => (
                  <option value={days} key={days}>
                    {days} days
                  </option>
                ))}
              </Select>
            </FormField>
            <div className="public-status-switch-row">
              <FormField label="Group by approved public category">
                <Switch
                  checked={value.groupByCategory}
                  onCheckedChange={(groupByCategory) =>
                    setValue({ ...value, groupByCategory })
                  }
                />
              </FormField>
            </div>
            <p className="settings-supporting">
              Grouping uses approved public category labels from published
              checks.
            </p>
          </Card>
        </fieldset>
        {error && (
          <Alert tone="danger" title="Could not save public status settings">
            {error}
          </Alert>
        )}
        <footer className="public-status-settings-footer">
          <span className="settings-supporting" role="status">
            {message}
          </span>
          <div>
            <div className="service-status-actions">
              <Button
                type="button"
                variant="secondary"
                disabled={saving}
                onClick={() => setPreview(true)}
              >
                <Eye size={16} aria-hidden="true" /> Preview saved page
              </Button>
              <Button
                type="submit"
                variant="primary"
                loading={saving}
                disabled={!canSave}
              >
                Save changes
              </Button>
            </div>
            {dirty && (
              <p className="settings-supporting">
                Preview uses the saved settings.
              </p>
            )}
          </div>
        </footer>
      </form>
      {preview && (
        <Dialog open onOpenChange={(open) => setPreview(open)}>
          <DialogContent size="lg">
            <DialogHeader>
              <DialogTitle>Public status preview</DialogTitle>
              <DialogDescription>
                Preview of the saved public presentation.
              </DialogDescription>
            </DialogHeader>
            <DialogBody>
              <PublicServiceStatus preview />
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setPreview(false)}>Close</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

export function PublicStatusSettings() {
  const admin = useContext(StatusAdministration);
  const state = useAdminData<Settings>(admin ? serviceStatusSettingsURL : "");
  if (!admin) return null;
  return state.loading ? (
    <LoadingState label="Loading public status settings" />
  ) : state.error ? (
    <Alert tone="danger" title="Public status settings unavailable">
      {state.error}
    </Alert>
  ) : (
    state.data && <PublicStatusFields initial={state.data} />
  );
}
