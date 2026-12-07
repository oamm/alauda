import { useEffect, useState, type FormEvent } from "react";
import { Lock, Shield } from "lucide-react";
import { AdministrationLayout, administrationRoute, useAdministrationLocation } from "./AdministrationLayout";
import { ApplicationInformation } from "./ApplicationBuild";
import { AgentIdentitySettings } from "./AgentIdentitySettings";
import { ServerTLSSettings } from "./ServerTLSSettings";
import {
  ActionMenu,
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
  FormField,
  Textarea,
} from "./ui";
import {
  AdminTable,
  Choice,
  date,
  DetailsList,
  errorText,
  Field,
  maintenanceURL,
  Metrics,
  micros,
  options,
  send,
  settingsURL,
  SplitEditor,
  State,
  useAdminData,
  useAdminPage,
  type Page,
} from "./AdministrationUI";
import { DetailDrawer } from "./NetworkSecurity";
import { SecretProviders } from "./SecretProviders";
import { PublicStatusSettings } from "./StatusPublication";
import "./settings-workspace.css";

type Policy = {
  datasetKey: string;
  name: string;
  retentionHours: number;
  cleanupStrategy: string;
  protection: string;
  version: number;
  cleanupEnabled: boolean;
  lastCleanupAtUtc?: string;
};
type Change = {
  retentionHours: number;
  cleanupEnabled: boolean;
  reason: string;
  version: number;
  confirmed: boolean;
};
type Impact = {
  previewReceipt?: string;
  current: Policy;
  cutoffUtc?: string;
  eligibleRecords: number;
  protectedRecords: number;
  pendingAggregation: number;
  atLeast: boolean;
  oldestRetainedUtc?: string;
  oldestAffectedUtc?: string;
  calculatedAtUtc: string;
};
type Schedule = {
  version: number;
  enabled: boolean;
  hour: number;
  minute: number;
  intervalDays: number;
  batchSize: number;
  maxSeconds: number;
  nextRunUs: number;
};
type Execution = {
  id: string;
  datasetKey: string;
  trigger: string;
  requestedBy: string;
  policyVersion: number;
  cutoffUs: number;
  createdUs: number;
  startedUs: number;
  finishedUs: number;
  batches: number;
  deleted: number;
  eligible?: number;
  protected?: number;
  status: string;
  detail?: string;
  correlationId: string;
};
type MaintenanceStatus = { status: string; lastExecution?: Execution };
type StorageMetric = {
  datasetKey: string;
  name: string;
  records?: number;
  bytes?: number;
  estimated: boolean;
  atLeast: boolean;
  oldestUtc?: string;
  newestUtc?: string;
};
type Storage = {
  databaseBytes?: number;
  measuredAtUtc: string;
  provider: string;
  datasets: StorageMetric[];
};
const retentionURL = settingsURL + "/retention";
const strategy: Record<string, string> = {
  AggregateAndPurge: "Aggregate & purge",
  RollupAndPurge: "Roll up & purge",
  ProtectedPurge: "Protected purge",
  Purge: "Purge",
  Preserve: "Preserve",
};
const retention = (hours: number) =>
  hours === 0
    ? "Indefinite"
    : hours % 24 === 0
      ? `${hours / 24} days`
      : `${hours} hours`;
const scheduleTime = (s: Schedule) =>
  `${String(s.hour).padStart(2, "0")}:${String(s.minute).padStart(2, "0")} UTC`;
const count = (value?: number, atLeast = false) =>
  value == null
    ? "Not available"
    : `${atLeast ? "≥ " : ""}${value.toLocaleString()}`;
function bytes(value?: number) {
  if (value == null) return "Not available";
  return new Intl.NumberFormat(undefined, {
    style: "unit",
    unit: value >= 2 ** 30 ? "gigabyte" : "megabyte",
    maximumFractionDigits: 2,
  }).format(value / (value >= 2 ** 30 ? 2 ** 30 : 2 ** 20));
}

const durationUnits: Record<string, string> = {
  h: "hour",
  m: "minute",
  s: "second",
  ms: "millisecond",
  "\u00b5s": "microsecond",
  ns: "nanosecond",
};

function deploymentValue(name: string, value: string | number | boolean) {
  if (typeof value === "boolean") return value ? "Enabled" : "Disabled";
  if (name !== "Health scheduling interval" || typeof value !== "string")
    return value;
  return value.replace(
    /(\d+(?:\.\d+)?)(ms|\u00b5s|ns|h|m|s)/g,
    (_, amount: string, unit: string, offset: number) =>
      (offset ? " " : "") +
      amount +
      " " +
      durationUnits[unit] +
      (Number(amount) === 1 ? "" : "s"),
  );
}

function GeneralSettings() {
  const result =
    useAdminData<
      Page<{
        name: string;
        value: string | number | boolean;
        origin: string;
        requiresRestart: boolean;
      }>
    >(settingsURL);

  return (
    <div className="settings-content">
      <ApplicationInformation />
      <Card
        className="settings-card shadow-none"
        aria-labelledby="deployment-configuration-title"
      >
        <h2 id="deployment-configuration-title">
          Effective deployment configuration
        </h2>
        <p className="settings-supporting">
          Your deployment manages these read-only values.
        </p>
        <AdminTable
          label="Deployment configuration"
          columns={["Setting", "Value", "Managed by", "Changes"]}
          error={result.error}
          loading={result.loading}
          rows={(result.data?.items ?? []).map((item) => [
            item.name,
            deploymentValue(item.name, item.value),
            item.origin,
            item.requiresRestart ? "Requires restart" : "Live",
          ])}
        />
      </Card>
    </div>
  );
}

function ImpactDetails({ impact, hours }: { impact?: Impact; hours: number }) {
  return (
    <DetailsList
      items={[
        ["Proposed retention", retention(hours)],
        [
          "Cutoff",
          impact?.cutoffUtc
            ? date(impact.cutoffUtc)
            : hours === 0
              ? "No cutoff"
              : "Not available",
        ],
        [
          "Eligible records",
          impact ? count(impact.eligibleRecords, impact.atLeast) : undefined,
        ],
        [
          "Protected records",
          impact ? count(impact.protectedRecords, impact.atLeast) : undefined,
        ],
        [
          "Pending aggregation",
          impact ? count(impact.pendingAggregation, impact.atLeast) : undefined,
        ],
        [
          "Oldest affected",
          impact?.oldestAffectedUtc && date(impact.oldestAffectedUtc),
        ],
        [
          "Oldest retained",
          impact?.oldestRetainedUtc && date(impact.oldestRetainedUtc),
        ],
      ]}
    />
  );
}

function RetentionEditor({
  policy,
  previewOnly,
  close,
  saved,
}: {
  policy: Policy;
  previewOnly: boolean;
  close: () => void;
  saved: () => void;
}) {
  const [mode, setMode] = useState(
    policy.retentionHours ? "Time based" : "Indefinite",
  );
  const [unit, setUnit] = useState(
    policy.retentionHours % 24 === 0 ? "Days" : "Hours",
  );
  const [period, setPeriod] = useState(
    String(
      policy.retentionHours
        ? policy.retentionHours / (unit === "Days" ? 24 : 1)
        : 30,
    ),
  );
  const [enabled, setEnabled] = useState(policy.cleanupEnabled);
  const [reason, setReason] = useState("");
  const [impact, setImpact] = useState<{ key: string; value: Impact }>();
  const [working, setWorking] = useState<"preview" | "save">();
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(false);
  const hours =
    mode === "Indefinite" ? 0 : Number(period) * (unit === "Days" ? 24 : 1);
  const change: Change = {
    retentionHours: hours,
    cleanupEnabled: enabled,
    reason,
    version: policy.version,
    confirmed: false,
  };
  const key = JSON.stringify([hours, enabled]);
  const currentImpact = impact?.key === key ? impact.value : undefined;
  const reducing =
    hours > 0 && (policy.retentionHours === 0 || hours < policy.retentionHours);
  const activating = enabled && !policy.cleanupEnabled;
  const needsConfirm = reducing || activating;
  const dirty =
    !previewOnly &&
    (hours !== policy.retentionHours ||
      enabled !== policy.cleanupEnabled ||
      reason !== "");
  async function preview() {
    setWorking("preview");
    setError("");
    setImpact(undefined);
    try {
      const value = await send<Impact>(retentionURL + "/preview", "POST", {
        datasetKey: policy.datasetKey,
        ...change,
      });
      setImpact({ key, value });
      return true;
    } catch (error) {
      setError(errorText(error));
      return false;
    } finally {
      setWorking(undefined);
    }
  }
  async function save(confirmed: boolean) {
    setWorking("save");
    setError("");
    try {
      await send(retentionURL + "/" + policy.datasetKey, "PUT", {
        ...change,
        confirmed,
      });
      saved();
    } catch (error) {
      setError(errorText(error));
    } finally {
      setWorking(undefined);
      setConfirm(false);
    }
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (previewOnly) {
      await preview();
      return;
    }
    if (needsConfirm) {
      if (!currentImpact && !(await preview())) return;
      setConfirm(true);
    } else await save(false);
  }
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) close();
        }}
      >
        <DialogContent
          className="admin-retention-modal"
          dismissDirty={dirty}
          dismissLocked={working === "save"}
        >
          <DialogHeader>
            <DialogTitle>
              {previewOnly
                ? "Preview retention impact"
                : "Edit retention policy"}
            </DialogTitle>
            <DialogDescription>{policy.name}</DialogDescription>
          </DialogHeader>
          <form className="admin-editor-form" onSubmit={submit}>
            <SplitEditor
              configuration={
                <>
                  <h3>Retention configuration</h3>
                  <fieldset className="admin-actions">
                    <legend>Retention mode</legend>
                    {["Time based", "Indefinite"].map((value) => (
                      <label className="alauda-choice" key={value}>
                        <input
                          type="radio"
                          className="alauda-radio"
                          name="retentionMode"
                          checked={mode === value}
                          onChange={() => {
                            setMode(value);
                            if (value === "Indefinite") setEnabled(false);
                          }}
                        />{" "}
                        {value}
                      </label>
                    ))}
                  </fieldset>
                  <div className="admin-form-row">
                    <Field
                      type="number"
                      label="Retention period"
                      value={period}
                      set={setPeriod}
                      disabled={mode === "Indefinite"}
                      required
                    />
                    <Choice
                      label="Unit"
                      value={unit}
                      choices={options("Days", "Hours")}
                      set={setUnit}
                      disabled={mode === "Indefinite"}
                    />
                  </div>
                  <DetailsList
                    items={[
                      ["Cleanup strategy", strategy[policy.cleanupStrategy]],
                    ]}
                  />
                  <label className="alauda-choice">
                    <input
                      type="checkbox"
                      className="alauda-checkbox"
                      checked={enabled}
                      disabled={mode === "Indefinite"}
                      onChange={(e) => setEnabled(e.target.checked)}
                    />{" "}
                    Automatic cleanup
                  </label>
                  {!previewOnly && (
                    <FormField label="Reason for change">
                      <Textarea
                        value={reason}
                        onChange={(e) => setReason(e.target.value)}
                        maxLength={1000}
                        required
                      />
                    </FormField>
                  )}
                </>
              }
              preview={
                <>
                  <h3>Estimated impact</h3>
                  <DetailsList
                    items={[
                      ["Current retention", retention(policy.retentionHours)],
                    ]}
                  />
                  <ImpactDetails impact={currentImpact} hours={hours} />
                  <h3>Data protection</h3>
                  <p className="admin-secondary">{policy.protection}</p>
                  <Button onClick={() => void preview()} disabled={!!working}>
                    {working === "preview" ? "Calculating…" : "Preview impact"}
                  </Button>
                </>
              }
            />
            {error && (
              <div role="alert" className="admin-inline-error">
                {error}
              </div>
            )}
            <DialogFooter>
              <span className="admin-state">
                <Shield size={16} />{" "}
                {previewOnly ? "Read-only estimate" : "Changes are audited"}
              </span>
              <div className="admin-actions">
                <DialogCancel type="button" onClick={close}>
                  {previewOnly ? "Close" : "Cancel"}
                </DialogCancel>
                {!previewOnly && (
                  <Button
                    type="submit"
                    variant="primary"
                    disabled={!!working}
                    aria-busy={working === "save"}
                  >
                    {working === "save" ? "Saving…" : "Save changes"}
                  </Button>
                )}
              </div>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {confirm && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !working) setConfirm(false);
          }}
        >
          <DialogContent dismissLocked={working === "save"} size="sm">
            <DialogHeader>
              <DialogTitle>
                {reducing ? "Reduce retention?" : "Enable automatic cleanup?"}
              </DialogTitle>
              <DialogDescription>{policy.name}</DialogDescription>
            </DialogHeader>
            <DialogBody>
              <div className="admin-stack">
                <DetailsList
                  items={[
                    ["Current retention", retention(policy.retentionHours)],
                  ]}
                />
                <ImpactDetails impact={currentImpact} hours={hours} />
                <p>
                  Eligible records may be permanently deleted during a later
                  cleanup. {policy.protection}
                </p>
              </div>
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setConfirm(false)} disabled={!!working}>
                Cancel
              </Button>
              <Button
                variant="danger"
                onClick={() => void save(true)}
                disabled={!!working}
              >
                Confirm retention change
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

function RetentionWorkspace({
  policies,
  schedule,
  last,
  onConfigure,
  onSaved,
}: {
  policies: ReturnType<typeof useAdminData<Page<Policy>>>;
  schedule?: Schedule;
  last?: Execution;
  onConfigure: () => void;
  onSaved: () => void;
}) {
  const [editor, setEditor] = useState<{ policy: Policy; preview: boolean }>();
  const [select, setSelect] = useState(false);
  const [dataset, setDataset] = useState("");
  const [protectedPolicy, setProtectedPolicy] = useState<Policy>();
  const items = policies.data?.items ?? [];
  const previewOptions = items.filter(
    (item) => item.cleanupStrategy !== "Preserve",
  );
  return (
    <div className="admin-stack">
      <Metrics
        items={[
          {
            label: "Managed datasets",
            value: policies.data ? items.length : "—",
            note: "Retention policies",
          },
          {
            label: "Automatic cleanup",
            value: <State value={schedule?.enabled ? "Active" : "Paused"} />,
            note: schedule?.enabled
              ? "Scheduler enabled"
              : "Pending activation",
          },
          {
            label: "Last cleanup",
            value: last ? micros(last.finishedUs) : "—",
            note: last?.status ?? "Not executed",
          },
        ]}
      />
      <div className="admin-heading">
        <h2>Retention policies</h2>
        <Button
          onClick={() => setSelect(true)}
          disabled={!previewOptions.length}
        >
          Preview impact
        </Button>
      </div>
      <AdminTable
        label="Retention policies"
        columns={[
          "Dataset",
          "Retention",
          "Cleanup strategy",
          "Status",
          "Actions",
        ]}
        loading={policies.loading}
        error={policies.error}
        rows={items.map((policy) => [
          policy.name,
          retention(policy.retentionHours),
          strategy[policy.cleanupStrategy],
          <State
            value={
              policy.cleanupStrategy === "Preserve"
                ? "Protected"
                : policy.cleanupEnabled && schedule?.enabled
                  ? "Active"
                  : "Paused"
            }
          />,
          policy.cleanupStrategy === "Preserve" ? (
            <Button
              variant="ghost"
              size="sm"
              aria-label={`View ${policy.name}`}
              onClick={() => setProtectedPolicy(policy)}
            >
              <Lock size={16} />
            </Button>
          ) : (
            <ActionMenu
              label={`Actions for ${policy.name}`}
              items={[
                {
                  label: "Edit policy",
                  onSelect: () => setEditor({ policy, preview: false }),
                },
                {
                  label: "Preview impact",
                  onSelect: () => setEditor({ policy, preview: true }),
                },
              ]}
            />
          ),
        ])}
      />
      <section className="admin-box admin-stack">
        <h3>Data protection</h3>
        <p>
          Historical data will be deleted only after cleanup is explicitly
          enabled. Operational state and administrative audit are protected.
        </p>
        <div className="admin-actions justify-end">
          <Button
            onClick={() => setSelect(true)}
            disabled={!previewOptions.length}
          >
            Review cleanup impact
          </Button>
          <Button onClick={onConfigure} disabled={!schedule}>
            Configure cleanup
          </Button>
        </div>
      </section>
      {select && (
        <Dialog open onOpenChange={setSelect}>
          <DialogContent size="sm">
            <DialogHeader>
              <DialogTitle>Preview cleanup impact</DialogTitle>
              <DialogDescription>
                Choose a dataset to estimate eligible records.
              </DialogDescription>
            </DialogHeader>
            <DialogBody>
              <Choice
                label="Dataset"
                value={dataset}
                choices={previewOptions.map((item) => ({
                  value: item.datasetKey,
                  label: item.name,
                }))}
                set={setDataset}
                placeholder="Select dataset"
                required
              />
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setSelect(false)}>Cancel</Button>
              <Button
                disabled={!dataset}
                onClick={() => {
                  const policy = items.find(
                    (item) => item.datasetKey === dataset,
                  );
                  if (policy) {
                    setSelect(false);
                    setEditor({ policy, preview: true });
                  }
                }}
              >
                Continue
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {editor && (
        <RetentionEditor
          policy={editor.policy}
          previewOnly={editor.preview}
          close={() => setEditor(undefined)}
          saved={() => {
            setEditor(undefined);
            onSaved();
          }}
        />
      )}
      {protectedPolicy && (
        <DetailDrawer
          title={protectedPolicy.name}
          close={() => setProtectedPolicy(undefined)}
        >
          <State value="Protected" />
          <p>{protectedPolicy.protection}</p>
        </DetailDrawer>
      )}
    </div>
  );
}

function ScheduleEditor({
  initial,
  close,
  saved,
}: {
  initial: Schedule;
  close: () => void;
  saved: () => void;
}) {
  const [value, setValue] = useState(initial);
  const [reason, setReason] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    setSaving(true);
    setError("");
    try {
      await send(maintenanceURL + "/schedule", "PUT", {
        ...value,
        reason,
        confirmed,
      });
      saved();
    } catch (error) {
      setError(errorText(error));
    } finally {
      setSaving(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <DialogContent
        dismissDirty={value !== initial || reason !== ""}
        dismissLocked={saving}
      >
        <DialogHeader>
          <DialogTitle>Configure cleanup</DialogTitle>
          <DialogDescription>
            Schedule background cleanup in UTC.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit}>
          <DialogBody>
            <div className="admin-stack">
              <label className="alauda-choice">
                <input
                  type="checkbox"
                  className="alauda-checkbox"
                  checked={value.enabled}
                  onChange={(e) =>
                    setValue({ ...value, enabled: e.target.checked })
                  }
                />{" "}
                Enable automatic cleanup
              </label>
              <div className="admin-form-row">
                <Field
                  label="Time (UTC)"
                  type="time"
                  value={scheduleTime(value).slice(0, 5)}
                  required
                  set={(text) => {
                    const [hour, minute] = text.split(":").map(Number);
                    if (Number.isFinite(hour) && Number.isFinite(minute))
                      setValue({ ...value, hour, minute });
                  }}
                />
                <Field
                  label="Interval (days)"
                  type="number"
                  value={value.intervalDays}
                  set={(v) => setValue({ ...value, intervalDays: Number(v) })}
                  required
                />
                <Field
                  label="Batch size"
                  type="number"
                  value={value.batchSize}
                  set={(v) => setValue({ ...value, batchSize: Number(v) })}
                  required
                />
                <Field
                  label="Maximum duration (seconds)"
                  type="number"
                  value={value.maxSeconds}
                  set={(v) => setValue({ ...value, maxSeconds: Number(v) })}
                  required
                />
              </div>
              <FormField label="Reason for change">
                <Textarea
                  required
                  maxLength={1000}
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                />
              </FormField>
              {value.enabled && !initial.enabled && (
                <label className="alauda-choice">
                  <input
                    type="checkbox"
                    className="alauda-checkbox"
                    required
                    checked={confirmed}
                    onChange={(e) => setConfirmed(e.target.checked)}
                  />{" "}
                  Confirm that enabled datasets may be permanently cleaned on
                  schedule
                </label>
              )}
              {error && (
                <Alert tone="danger" title="Schedule not saved">
                  {error}
                </Alert>
              )}
            </div>
          </DialogBody>
          <DialogFooter>
            <DialogCancel onClick={close}>Cancel</DialogCancel>
            <Button type="submit" variant="primary" disabled={saving}>
              Save schedule
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ManualCleanup({
  policies,
  schedule,
  close,
  saved,
}: {
  policies: Policy[];
  schedule: Schedule;
  close: () => void;
  saved: () => void;
}) {
  const [selected, setSelected] = useState("");
  const [impact, setImpact] = useState<Impact>();
  const [reason, setReason] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const policy = policies.find((item) => item.datasetKey === selected);
  async function preview() {
    if (!policy) return;
    setWorking(true);
    setImpact(undefined);
    setError("");
    try {
      setImpact(
        await send<Impact>(retentionURL + "/preview", "POST", {
          datasetKey: policy.datasetKey,
          version: policy.version,
          retentionHours: policy.retentionHours,
          cleanupEnabled: true,
          reason: "",
          confirmed: false,
        }),
      );
    } catch (error) {
      setError(errorText(error));
    } finally {
      setWorking(false);
    }
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!policy || !impact?.previewReceipt || !confirmed) return;
    setWorking(true);
    setError("");
    try {
      await send(maintenanceURL + "/cleanup", "POST", {
        datasets: [
          {
            datasetKey: selected,
            version: impact.current.version,
            previewReceipt: impact.previewReceipt,
          },
        ],
        scheduleVersion: schedule.version,
        reason,
        confirmed,
      });
      saved();
    } catch (error) {
      setError(errorText(error));
    } finally {
      setWorking(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <DialogContent
        dismissLocked={working}
        dismissDirty={reason !== "" || confirmed}
      >
        <DialogHeader>
          <DialogTitle>Run cleanup now</DialogTitle>
          <DialogDescription>
            Preview the current policy and queue a background job.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit}>
          <DialogBody>
            <div className="admin-stack">
              <Choice
                label="Dataset"
                placeholder="Select dataset"
                required
                disabled={working}
                value={selected}
                set={(value) => {
                  setSelected(value);
                  setImpact(undefined);
                  setConfirmed(false);
                }}
                choices={policies
                  .filter(
                    (item) => item.cleanupEnabled && item.retentionHours > 0,
                  )
                  .map((item) => ({
                    value: item.datasetKey,
                    label: item.name,
                  }))}
              />
              <Button
                disabled={!selected || working}
                onClick={() => void preview()}
              >
                Preview impact
              </Button>
              {impact && policy && (
                <>
                  <ImpactDetails
                    impact={impact}
                    hours={policy.retentionHours}
                  />
                  <FormField label="Reason for cleanup">
                    <Textarea
                      required
                      value={reason}
                      maxLength={1000}
                      onChange={(e) => setReason(e.target.value)}
                    />
                  </FormField>
                  <label className="alauda-choice">
                    <input
                      type="checkbox"
                      className="alauda-checkbox"
                      checked={confirmed}
                      required
                      onChange={(e) => setConfirmed(e.target.checked)}
                    />{" "}
                    Confirm permanent deletion of eligible history
                  </label>
                </>
              )}
              {error && (
                <Alert tone="danger" title="Cleanup unavailable">
                  {error}
                </Alert>
              )}
            </div>
          </DialogBody>
          <DialogFooter>
            <DialogCancel onClick={close}>Cancel</DialogCancel>
            <Button
              type="submit"
              variant="danger"
              disabled={!impact?.previewReceipt || !confirmed || working}
            >
              Queue cleanup
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function Maintenance({
  policies,
  schedule,
  status,
  revision,
  refresh,
  configure,
}: {
  policies: Policy[];
  schedule?: Schedule;
  status?: MaintenanceStatus;
  revision: number;
  refresh: () => void;
  configure: () => void;
}) {
  const [selection, setSelection] = useState("");
  const [manual, setManual] = useState(false);
  const [queued, setQueued] = useState(false);
  const storage = useAdminData<Storage>(maintenanceURL + "/storage");
  const history = useAdminPage<Execution>(
    maintenanceURL + "/history",
    {},
    revision,
  );
  const detail = useAdminData<Execution>(
    selection ? maintenanceURL + "/history/" + selection : "",
    revision,
  );
  const datasets = storage.data?.datasets ?? [];
  const sizes = datasets.filter((item) => item.bytes != null && item.bytes > 0);
  const total = sizes.reduce((sum, item) => sum + (item.bytes ?? 0), 0);
  const name = (key: string) =>
    policies.find((item) => item.datasetKey === key)?.name ?? key;
  return (
    <div className="admin-stack">
      <Metrics
        items={[
          {
            label: "Database size",
            value: bytes(storage.data?.databaseBytes),
            note: storage.data?.provider,
          },
          {
            label: "Cleanup status",
            value: <State value={status?.status ?? "Unknown"} />,
          },
          {
            label: "Last cleanup",
            value: status?.lastExecution
              ? micros(status.lastExecution.finishedUs)
              : "—",
            note: status?.lastExecution?.status,
          },
        ]}
      />
      <section className="admin-stack">
        <div className="admin-heading">
          <h2>Storage distribution</h2>
          <small className="admin-secondary">
            {storage.data && `Measured ${date(storage.data.measuredAtUtc)}`}
          </small>
        </div>
        {total > 0 ? (
          <div className="admin-box admin-stack">
            <div
              className="admin-stacked"
              role="img"
              aria-label={sizes
                .map((item) => `${item.name} ${bytes(item.bytes)}`)
                .join(", ")}
            >
              {sizes.map((item) => (
                <span
                  key={item.datasetKey}
                  title={`${item.name} — ${bytes(item.bytes)}`}
                  style={{ width: `${((item.bytes ?? 0) * 100) / total}%` }}
                />
              ))}
            </div>
            <ul className="admin-legend">
              {sizes.map((item) => (
                <li key={item.datasetKey}>
                  {item.name} · {bytes(item.bytes)}
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="admin-secondary">
            {storage.loading
              ? "Measuring storage…"
              : "Dataset size unavailable."}
          </p>
        )}
        <AdminTable
          label="Dataset storage"
          columns={[
            "Dataset",
            "Records",
            "Estimated size",
            "Oldest data",
            "Newest data",
          ]}
          loading={storage.loading}
          error={storage.error}
          rows={datasets.map((item) => [
            item.name,
            `${item.estimated ? "≈ " : ""}${count(item.records, item.atLeast)}`,
            bytes(item.bytes),
            date(item.oldestUtc),
            date(item.newestUtc),
          ])}
        />
      </section>
      <section className="admin-stack">
        <div className="admin-heading">
          <h2>Cleanup scheduler</h2>
          <div className="admin-actions">
            <Button onClick={configure} disabled={!schedule}>
              Configure
            </Button>
            <Button
              onClick={() => {
                setQueued(false);
                setManual(true);
              }}
              disabled={
                !schedule?.enabled ||
                !policies.some((item) => item.cleanupEnabled)
              }
            >
              Run cleanup now
            </Button>
          </div>
        </div>
        <AdminTable
          label="Cleanup scheduler"
          columns={[
            "Status",
            "Schedule",
            "Next execution",
            "Batch size",
            "Last result",
          ]}
          rows={
            schedule
              ? [
                  [
                    <State value={schedule.enabled ? "Active" : "Paused"} />,
                    `Every ${schedule.intervalDays} day(s) · ${scheduleTime(schedule)}`,
                    schedule.nextRunUs ? micros(schedule.nextRunUs) : "—",
                    schedule.batchSize,
                    status?.lastExecution?.status ?? "—",
                  ],
                ]
              : []
          }
        />
      </section>
      <section className="admin-stack">
        <div className="admin-heading">
          <h2>Cleanup history</h2>
          <Button size="sm" onClick={refresh}>
            Refresh
          </Button>
        </div>
        {queued && (
          <p role="status">
            Cleanup queued. Execution status appears in the history.
          </p>
        )}
        <AdminTable
          label="Cleanup history"
          columns={[
            "Time",
            "Dataset",
            "Trigger",
            "Eligible",
            "Deleted",
            "Protected",
            "Duration",
            "Result",
            "Details",
          ]}
          loading={history.loading}
          error={history.error}
          rows={(history.data?.items ?? []).map((item) => [
            micros(item.createdUs),
            name(item.datasetKey),
            item.trigger,
            count(item.eligible),
            count(item.deleted),
            count(item.protected),
            item.finishedUs && item.startedUs
              ? `${((item.finishedUs - item.startedUs) / 1e6).toFixed(1)}s`
              : "—",
            <State value={item.status} />,
            <Button size="sm" onClick={() => setSelection(item.id)}>
              View
            </Button>,
          ])}
        />
        {history.pagination}
      </section>
      {selection && (
        <DetailDrawer
          title="Cleanup execution"
          close={() => setSelection("")}
          error={detail.error}
        >
          {detail.data && (
            <DetailsList
              items={[
                ["Execution ID", detail.data.id],
                ["Dataset", name(detail.data.datasetKey)],
                ["Triggered by", detail.data.requestedBy],
                ["Policy version", detail.data.policyVersion],
                ["Cutoff", micros(detail.data.cutoffUs)],
                ["Started", micros(detail.data.startedUs)],
                ["Finished", micros(detail.data.finishedUs)],
                ["Batches", detail.data.batches],
                ["Eligible", count(detail.data.eligible)],
                ["Deleted", count(detail.data.deleted)],
                ["Protected", count(detail.data.protected)],
                ["Result", <State value={detail.data.status} />],
                ["Details", detail.data.detail || "—"],
                ["Correlation ID", detail.data.correlationId],
              ]}
            />
          )}
        </DetailDrawer>
      )}
      {manual && schedule && (
        <ManualCleanup
          policies={policies}
          schedule={schedule}
          close={() => setManual(false)}
          saved={() => {
            setManual(false);
            setQueued(true);
            refresh();
          }}
        />
      )}
    </div>
  );
}

export function SettingsWorkspace() {
  const tab = administrationRoute("settings", useAdministrationLocation()).id;
  const [revision, setRevision] = useState(0);
  const [editing, setEditing] = useState<Schedule>();
  const policies = useAdminData<Page<Policy>>(
    tab === "retention" || tab === "maintenance" ? retentionURL : "",
    revision,
  );
  const status = useAdminData<MaintenanceStatus>(
    tab === "retention" || tab === "maintenance" ? maintenanceURL + "/status" : "",
    revision,
  );
  const schedule = useAdminData<Schedule>(
    tab === "retention" || tab === "maintenance" ? maintenanceURL + "/schedule" : "",
    revision,
  );
  const refresh = () => setRevision((value) => value + 1);
  useEffect(() => {
    if (tab !== "maintenance") return;
    const id = window.setInterval(
      () => setRevision((value) => value + 1),
      15000,
    );
    return () => window.clearInterval(id);
  }, [tab]);
  const configure = () => {
    if (schedule.data) setEditing(schedule.data);
  };
  return (
    <AdministrationLayout area="settings">
      {tab === "general" && <GeneralSettings />}
      {tab === "public-status" && <PublicStatusSettings />}
      {tab === "agent-identity" && <AgentIdentitySettings />}
      {tab === "tls" && <ServerTLSSettings />}
      {tab === "secret-providers" && <SecretProviders key="providers" />}
      {tab === "secret-references" && <SecretProviders key="references" refs />}
      {tab === "retention" && (
        <RetentionWorkspace
          policies={policies}
          schedule={schedule.data}
          last={status.data?.lastExecution}
          onConfigure={configure}
          onSaved={refresh}
        />
      )}
      {tab === "maintenance" && (
        <Maintenance
          policies={policies.data?.items ?? []}
          schedule={schedule.data}
          status={status.data}
          revision={revision}
          refresh={refresh}
          configure={configure}
        />
      )}
      {editing && (
        <ScheduleEditor
          initial={editing}
          close={() => setEditing(undefined)}
          saved={() => {
            setEditing(undefined);
            refresh();
          }}
        />
      )}
    </AdministrationLayout>
  );
}
