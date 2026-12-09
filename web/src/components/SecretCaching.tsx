import { useState, type FormEvent } from "react";
import { date, DetailsList, errorText, send, settingsURL, useAdminData } from "./AdministrationUI";
import { formatDuration } from "../utils/format";
import { Alert, Button, FormField, Input, Switch } from "./ui";

export const secretCachePath = settingsURL + "/secret-cache";
export type SecretCachePolicy = {
  revision: number;
  enabled: boolean;
  defaultTTLSeconds: number;
  maxEntries: number;
  refreshOnAuthenticationFailure: boolean;
  allowExpiredSecrets: boolean;
  staleGraceSeconds: number;
};

type CacheMetadata = {
  status: string;
  effectiveTTLSeconds: number;
  lastResolved?: string;
  expiresAt?: string;
};

export function SecretCaching() {
  const [open, setOpen] = useState(false);
  const [revision, refresh] = useState(0);
  const policy = useAdminData<SecretCachePolicy>(open ? secretCachePath : "", revision, true);
  return <details className="secret-cache-settings" onToggle={(event) => setOpen(event.currentTarget.open)}>
    <summary>Secret caching</summary>
    <p className="admin-secondary">Reuse resolved credentials to reduce provider requests.</p>
    {policy.loading && !policy.data && <p role="status">Loading cache policy</p>}
    {policy.error && <Alert tone="danger" title="Cache policy unavailable">{policy.error}</Alert>}
    {policy.data && <CachePolicyForm key={policy.data.revision} policy={policy.data} onSaved={() => refresh((current) => current + 1)} />}
  </details>;
}

function CachePolicyForm({ policy, onSaved }: { policy: SecretCachePolicy; onSaved: () => void }) {
  const [draft, update] = useState(policy);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const patch = (change: Partial<SecretCachePolicy>) => update((current) => ({ ...current, ...change }));
  async function save(event?: FormEvent) {
    event?.preventDefault();
    setBusy(true);
    setError("");
    try {
      await send(secretCachePath, event ? "PUT" : "DELETE", event ? draft : {});
      onSaved();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  return <form onSubmit={(event) => void save(event)}>
    <p role="status" className="admin-secondary">{policy.enabled
      ? `Active · ${policy.defaultTTLSeconds ? formatDuration(policy.defaultTTLSeconds) : "No inherited caching"} · ${policy.maxEntries} entries · Authentication refresh ${policy.refreshOnAuthenticationFailure ? "on" : "off"}`
      : "Disabled"}</p>
    {error && <Alert tone="danger" title="Cache policy operation failed">{error}</Alert>}
    <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
      <FormField label="Enable secret caching"><Switch checked={draft.enabled} onCheckedChange={(enabled) => patch({ enabled })} /></FormField>
      <FormField label="Refresh on authentication failure">
        <Switch disabled={!draft.enabled} checked={draft.refreshOnAuthenticationFailure}
          onCheckedChange={(refreshOnAuthenticationFailure) => patch({ refreshOnAuthenticationFailure })} />
      </FormField>
    </div>
    <div className="admin-form-row max-w-xl">
      <FormField label="Default TTL (seconds)" hint="Zero disables inherited caching.">
        <Input type="number" min={0} max={86400} required disabled={!draft.enabled} value={draft.defaultTTLSeconds}
          onChange={(event) => patch({ defaultTTLSeconds: Number(event.target.value) })} />
      </FormField>
      <FormField label="Maximum cached entries">
        <Input type="number" min={1} max={10000} required disabled={!draft.enabled} value={draft.maxEntries}
          onChange={(event) => patch({ maxEntries: Number(event.target.value) })} />
      </FormField>
    </div>
    <div className="flex flex-wrap gap-2">
      <Button type="submit" variant="primary" disabled={busy}>Save changes</Button>
      <Button type="button" disabled={busy || !policy.enabled} onClick={() => void save()}>Invalidate all cached secrets</Button>
    </div>
  </form>;
}

export function SecretCacheDetails({ path, revision, onInvalidate, disabled }: {
  path: string;
  revision: number;
  onInvalidate: () => void;
  disabled: boolean;
}) {
  const cache = useAdminData<CacheMetadata>(path, revision);
  if (cache.status === 403) return null;
  if (cache.error) return <Alert tone="danger" title="Cache metadata unavailable">{cache.error}</Alert>;
  if (!cache.data) return <p role="status">Loading cache metadata</p>;
  const { status, effectiveTTLSeconds, lastResolved, expiresAt } = cache.data;
  const items: [string, string][] = [
    ["Cache status", status],
    ["Effective TTL", effectiveTTLSeconds ? formatDuration(effectiveTTLSeconds) : "Disabled"],
  ];
  if (lastResolved) items.push(["Last resolved", date(lastResolved)]);
  if (expiresAt) items.push(["Expires at", date(expiresAt)]);
  if (status === "Cached") items.push(["Resolution source", "Memory cache"]);
  return <>
    <DetailsList items={items} />
    <Button type="button" disabled={disabled} onClick={onInvalidate}>Invalidate cache</Button>
  </>;
}
