import { useEffect, useState } from "react";
import { Trash2 } from "lucide-react";
import {
  deleteEnvironmentReviewed,
  reviewEnvironmentDeletion,
  type Environment,
  type EnvironmentDeletionReview,
} from "../api";
import {
  Button,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFeedback,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FormField,
  Input,
  Select,
  StatusIndicator,
} from "./ui";

export function EnvironmentDeletionDialog({
  environment,
  environments,
  onCancel,
  onDeleted,
}: {
  environment: Environment;
  environments: Environment[];
  onCancel: () => void;
  onDeleted: (id: string) => Promise<void>;
}) {
  const [destination, setDestination] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [review, setReview] = useState<{
    destination: string;
    data: EnvironmentDeletionReview;
  }>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [deleted, setDeleted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [reload, setReload] = useState(0);
  const current =
    !loading && !loadError && review?.destination === destination
      ? review.data
      : undefined;
  useEffect(() => {
    const abort = new AbortController();
    setLoadError("");
    setLoading(true);
    reviewEnvironmentDeletion(environment.id, destination, abort.signal).then(
      (data) => {
        if (!abort.signal.aborted) {
          setReview({ destination, data });
          setLoading(false);
        }
      },
      (e) => {
        if (!abort.signal.aborted) {
          setLoading(false);
          setLoadError(
            e instanceof Error
              ? e.message
              : "Dependencies could not be loaded.",
          );
        }
      },
    );
    return () => abort.abort();
  }, [environment.id, destination, reload]);
  const display = review?.data;
  const sourceName = display?.name ?? environment.name;
  const needsDestination = Boolean(display?.reassignmentInstances ?? display?.services);
  const eligible = environments.filter(
    (e) => e.id !== environment.id && e.enabled,
  );
  const blockers =
    display?.dependencies.filter(
      (d) =>
        d.classification === "blocking" || d.classification === "resolution",
    ) ?? [];
  const transfer = eligible.find((e) => e.id === destination);
  async function remove() {
    if (
      busy ||
      (!deleted &&
        (!current || current.blocked || confirmation !== current.name))
    )
      return;
    setBusy(true);
    setError("");
    let committed = deleted;
    try {
      if (!deleted) {
        await deleteEnvironmentReviewed(environment.id, {
          destinationId: destination,
          confirmation,
          revision: current!.revision,
        });
        committed = true;
        setDeleted(true);
      }
      await onDeleted(environment.id);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Environment deletion failed.");
      if (!committed) setReload((n) => n + 1);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onCancel();
      }}
    >
      <DialogContent
        size="md"
        dismissLocked={busy}
        style={{ width: "min(660px, calc(100vw - 2rem))", maxWidth: 660 }}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Trash2 size={20} className="text-[var(--danger)]" />
            Delete environment
          </DialogTitle>
          <DialogDescription>
            Review dependencies before removing this environment.
          </DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-4">
          <div className="grid gap-2">
            <strong>{sourceName}</strong>
            <span className="break-words text-sm text-[var(--text-secondary)]">
              {display?.key ?? environment.key} {"\u00b7"} {environment.id}
            </span>
            <StatusIndicator
              domain="configuration"
              status={(display?.enabled ?? environment.enabled) ? "enabled" : "disabled"}
            />
            {Boolean(display?.sharedInstances) && <p className="text-sm">{display!.sharedInstances} shared instances will remain in their other environments.</p>}
            <div className="flex gap-6 text-sm">
              <span>
                Services <strong>{display?.services ?? "Loading"}</strong>
              </span>
              <span>
                Instances <strong>{display?.instances ?? "Loading"}</strong>
              </span>
            </div>
          </div>
          {display &&
            (needsDestination ? (
              <>
                <p className="text-sm text-[var(--text-secondary)]">
                  This environment contains registered services. Select a
                  destination environment before continuing.
                </p>
                <FormField label="Destination environment (required)">
                  <Select
                    value={destination}
                    disabled={busy}
                    onChange={(e) => {
                      setDestination(e.target.value);
                      setError("");
                    }}
                  >
                    <option value="">Select a destination environment</option>
                    {eligible.map((e) => (
                      <option key={e.id} value={e.id}>
                        {e.name} {"\u00b7"} {e.key}
                      </option>
                    ))}
                  </Select>
                </FormField>
                {transfer && (
                  <p className="text-sm" role="status">
                    {sourceName} {"\u2192"} {transfer.name} {"\u00b7"}{" "}
                    {display!.services} services {"\u00b7"} {display!.instances}{" "}
                    instances
                  </p>
                )}
              </>
            ) : (
              <p className="text-sm">
                This environment has no registered services or instances.
              </p>
            ))}
          {!!blockers.length && (
            <section aria-label="Blocking dependencies">
              <strong className="text-sm">Resolve before deletion</strong>
              {blockers.length > 4 ? (
                <details open>
                  <summary>
                    {blockers.length} dependencies require resolution
                  </summary>
                  <ul className="grid gap-3 pt-2">
                    {blockers.map((d, i) => (
                      <li key={d.kind + d.id + i} className="text-sm">
                        <strong>{d.name}</strong>
                        <p>{d.reason}</p>
                      </li>
                    ))}
                  </ul>
                </details>
              ) : (
                <ul className="grid gap-3 pt-2">
                  {blockers.map((d, i) => (
                    <li key={d.kind + d.id + i} className="text-sm">
                      <strong>{d.name}</strong>
                      <p>{d.reason}</p>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          )}
          {current?.dependencies.some(
            (d) => d.classification === "retained",
          ) && (
            <details className="text-sm">
              <summary>Historical information retained</summary>
              <ul>
                {current.dependencies
                  .filter((d) => d.classification === "retained")
                  .map((d) => (
                    <li key={d.kind + d.id}>
                      {d.name}{d.count ? `: ${d.count}` : ""}. {d.reason}
                    </li>
                  ))}
              </ul>
            </details>
          )}
          <FormField label={`Type ${sourceName} to confirm`}>
            <Input
              value={confirmation}
              disabled={busy}
              onChange={(e) => setConfirmation(e.target.value)}
              autoComplete="off"
            />
          </FormField>
          {!current && !loadError && (
            <p role="status">Reviewing dependencies...</p>
          )}
        </DialogBody>
        {(error || loadError) && (
          <DialogFeedback
            title={
              deleted
                ? "Environment deleted; refresh required"
                : loadError
                  ? "Dependency review failed"
                  : "Environment could not be deleted"
            }
            message={error || loadError}
          >
            {loadError && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setReload((n) => n + 1)}
              >
                Retry review
              </Button>
            )}
          </DialogFeedback>
        )}
        <DialogFooter>
          <Button variant="secondary" disabled={busy} onClick={onCancel}>
            Cancel
          </Button>
          <Button
            variant="danger"
            disabled={
              busy ||
              (!deleted &&
                (!current || current.blocked || confirmation !== current.name))
            }
            loading={busy}
            onClick={() => void remove()}
          >
            {deleted
              ? "Refresh view"
              : needsDestination
                ? "Reassign and delete"
                : "Delete environment"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
