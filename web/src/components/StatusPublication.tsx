import {
  StatusCompositionFields,
  type StatusSettings as Settings,
} from "./StatusComposition";
import { createContext, useContext, useRef, useState } from "react";
import { serviceStatusSettingsURL } from "./ServiceStatus";
import { errorText, send, useAdminData } from "./AdministrationUI";
import {
  DialogFeedback,
  Alert,
  Button,
  FormField,
  Input,
  LoadingState,
  Select,
  Switch,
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
        <DialogFeedback
          title="Could not save status visibility"
          message={error}
        />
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
    state.data && <StatusCompositionFields initial={state.data} />
  );
}
