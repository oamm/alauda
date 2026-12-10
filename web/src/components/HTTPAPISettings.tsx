import { useEffect, useRef, useState } from "react";
import { LockKeyhole, Network, Pencil, Plus, Trash2 } from "lucide-react";
import { errorText, send, useAdminData } from "./AdministrationUI";
import {
  Alert,
  Button,
  Card,
  Checkbox,
  FormField,
  Input,
  LoadingState,
  Select,
  Switch,
  StatusIndicator,
} from "./ui";
import "./http-api-settings.css";

const endpoint = "/api/v1/settings/tls/http-api";
type Mode = "private-only" | "private-and-shared";
type SourceNetwork = { cidr: string; classification: string };
const modeLabels: Record<Mode, string> = {
  "private-only": "Private networks only",
  "private-and-shared": "Private and shared networks",
};
type Policy = {
  revision: number;
  allowHttp: boolean;
  allowedHttpNetworks: string[];
  sourceNetworkMode: Mode;
  sourceNetworks: SourceNetwork[];
  listener: { available: boolean; address?: string; limitation?: string };
  https: boolean;
  primaryMode: string;
  primaryAddress: string;
  source: string;
  canEdit: boolean;
  status: string;
  trustedProxies?: string[];
};
export function HTTPAPISettings() {
  const result = useAdminData<Policy>(endpoint);
  if (result.error)
    return (
      <Alert tone="danger" title="HTTP API policy unavailable">
        {result.error}
      </Alert>
    );
  if (result.loading) return <LoadingState label="Loading HTTP API policy" />;
  if (!result.data?.revision) return null;
  return <HTTPAPIEditor key={result.data.revision} initial={result.data} />;
}

function HTTPAPIEditor({ initial }: { initial: Policy }) {
  const [saved, setSaved] = useState(initial);
  const [allow, setAllow] = useState(initial.allowHttp);
  const [mode, setMode] = useState(initial.sourceNetworkMode);
  const [sources, setSources] = useState(initial.sourceNetworks);
  const [entry, setEntry] = useState("");
  const [editing, setEditing] = useState<number>();
  const [error, setError] = useState("");
  const [networkError, setNetworkError] = useState("");
  const [success, setSuccess] = useState("");
  const [busy, setBusy] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const pending = useRef(false);
  const input = useRef<HTMLInputElement>(null);
  const feedback = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (error) {
      feedback.current?.focus();
      feedback.current?.scrollIntoView?.({ block: "nearest" });
    }
  }, [error]);
  const networks = sources.map(({ cidr }) => cidr);
  const modeConflict =
    mode === "private-only" &&
    sources.some(({ classification }) => classification === "Shared IPv4");
  const dirty =
    allow !== saved.allowHttp ||
    mode !== saved.sourceNetworkMode ||
    JSON.stringify(networks) !== JSON.stringify(saved.allowedHttpNetworks);
  const expands =
    (mode === "private-and-shared" && mode !== saved.sourceNetworkMode) ||
    (allow &&
      (!saved.allowHttp ||
        networks.some((n) => !saved.allowedHttpNetworks.includes(n))));
  const blocked =
    busy ||
    !saved.canEdit ||
    !dirty ||
    !!entry.trim() ||
    !!networkError ||
    modeConflict ||
    (allow && !saved.listener.available) ||
    (expands && !confirmed);

  function change() {
    setError("");
    setSuccess("");
    setConfirmed(false);
  }
  function discard() {
    setAllow(saved.allowHttp);
    setMode(saved.sourceNetworkMode);
    setSources(saved.sourceNetworks);
    setEntry("");
    setEditing(undefined);
    setNetworkError("");
    setConfirmed(false);
    setError("");
    setSuccess("");
  }
  async function add() {
    if (pending.current || !entry.trim()) return;
    pending.current = true;
    setBusy(true);
    setNetworkError("");
    setSuccess("");
    const proposed =
      editing === undefined
        ? [...networks, entry]
        : networks.map((v, i) => (i === editing ? entry : v));
    try {
      const out = await send<{ sourceNetworks: SourceNetwork[] }>(
        endpoint + "/validate",
        "POST",
        {
          revision: saved.revision,
          allowHttp: allow,
          sourceNetworkMode: mode,
          allowedHttpNetworks: proposed,
        },
      );
      setSources(out.sourceNetworks);
      setEntry("");
      setEditing(undefined);
      change();
    } catch (e) {
      setNetworkError(errorText(e));
      input.current?.focus();
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  async function save() {
    if (blocked || pending.current) return;
    pending.current = true;
    setBusy(true);
    setError("");
    setSuccess("");
    try {
      const out = await send<Policy>(endpoint, "PUT", {
        revision: saved.revision,
        allowHttp: allow,
        sourceNetworkMode: mode,
        allowedHttpNetworks: networks,
        confirmed,
      });
      setSaved(out);
      setAllow(out.allowHttp);
      setMode(out.sourceNetworkMode);
      setSources(out.sourceNetworks);
      setConfirmed(false);
      setSuccess("HTTP API policy saved and applied. No restart required.");
    } catch (e) {
      setError(errorText(e));
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  const statusRows = [
    [
      "Management UI",
      saved.primaryMode === "disabled"
        ? "Explicit HTTP-only deployment"
        : "HTTPS only",
    ],
    ["Registry API · HTTPS", saved.https ? "Enabled" : "Unavailable"],
    ["Registry API · HTTP", saved.status],
    [
      "Trusted source networks",
      saved.allowedHttpNetworks.length + " configured",
    ],
    ["Source network mode", modeLabels[saved.sourceNetworkMode]],
    ["Default HTTP policy", "Deny"],
    ["Agent communication", "Unchanged"],
  ];
  return (
    <Card className="http-api-settings">
      <header>
        <div className="http-api-heading">
          <Network size={18} aria-hidden="true" />
          <h2>Internal API compatibility</h2>
        </div>
        <p>
          Allow internal applications to consume the registry API over HTTP from
          explicitly authorized networks.
        </p>
      </header>
      <div className="http-api-grid">
        <section aria-label="HTTP API configuration">
          <div className="http-api-toggle">
            <div>
              <strong>Allow API over HTTP</strong>
              <p>
                Accept unencrypted API connections alongside HTTPS, restricted
                to authorized source networks.
              </p>
            </div>
            <Switch
              aria-label="Allow API over HTTP"
              checked={allow}
              onCheckedChange={(v) => {
                setAllow(v);
                change();
              }}
              disabled={
                busy || !saved.canEdit || (!saved.listener.available && !allow)
              }
            />
          </div>
          {allow && (
            <Alert tone="warning" title="Unencrypted API traffic">
              HTTP does not encrypt API credentials or traffic. Enable only for
              trusted infrastructure.
            </Alert>
          )}
          {!saved.listener.available && (
            <Alert tone="warning" title="HTTP listener unavailable">
              {saved.listener.limitation}
            </Alert>
          )}
          <div className="http-api-networks">
            <h3>Trusted HTTP Source Networks</h3>
            <FormField
              label="Source network mode"
              error={
                modeConflict
                  ? "Remove shared IPv4 networks before saving Private networks only."
                  : undefined
              }
            >
              <Select
                value={mode}
                disabled={busy || !saved.canEdit}
                onChange={(e) => {
                  setMode(e.target.value as Mode);
                  setNetworkError("");
                  change();
                }}
              >
                <option value="private-only">
                  {modeLabels["private-only"]}
                </option>
                <option value="private-and-shared">
                  {modeLabels["private-and-shared"]}
                </option>
              </Select>
            </FormField>
            <p>
              Shared IPv4 networks (RFC6598) are commonly used by VPNs and
              overlay networks. Only authorize networks under your
              administrative control.
            </p>
            {!allow && (
              <p>
                Configured networks are preserved and inactive while HTTP
                compatibility is disabled.
              </p>
            )}
            {!networks.length && (
              <p className="http-api-empty">
                No source networks are authorized. All HTTP API requests will be
                denied.
              </p>
            )}
            {sources.map(({ cidr: network, classification }, i) => (
              <div className="http-api-network" key={network}>
                <div>
                  <code>{network}</code>
                  <small>{classification}</small>
                </div>
                <div className="http-api-row-actions">
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={"Edit " + network}
                    disabled={busy || !saved.canEdit}
                    onClick={() => {
                      setEntry(network);
                      setEditing(i);
                      setNetworkError("");
                      input.current?.focus();
                    }}
                  >
                    <Pencil size={14} />
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={"Remove " + network}
                    disabled={busy || !saved.canEdit}
                    onClick={() => {
                      setSources(sources.filter((_, j) => j !== i));
                      setEntry("");
                      setEditing(undefined);
                      setNetworkError("");
                      change();
                    }}
                  >
                    <Trash2 size={14} />
                  </Button>
                </div>
              </div>
            ))}
            <div className="http-api-entry">
              <FormField
                label={
                  editing === undefined
                    ? "Network / Address"
                    : "Edit network / address"
                }
                error={networkError}
              >
                <Input
                  ref={input}
                  value={entry}
                  placeholder="192.168.0.0/24 or fd00:1234::/64"
                  disabled={busy || !saved.canEdit}
                  onChange={(e) => {
                    setEntry(e.target.value);
                    setNetworkError("");
                    setSuccess("");
                  }}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      void add();
                    }
                  }}
                />
              </FormField>
              <Button
                size="sm"
                disabled={busy || !entry.trim() || !saved.canEdit}
                onClick={() => void add()}
              >
                <Plus size={14} />
                {editing === undefined ? "Add network" : "Update network"}
              </Button>
            </div>
            {editing !== undefined && (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setEntry("");
                  setEditing(undefined);
                  setNetworkError("");
                }}
              >
                Cancel edit
              </Button>
            )}
            <p>
              Individual addresses are normalized to host CIDRs. Unmatched
              sources are denied.
            </p>
          </div>
        </section>
        <aside
          aria-label="Effective transport policy"
          className="http-api-effective"
        >
          <h3>Effective transport policy</h3>
          <p>Saved configuration · Revision {saved.revision}</p>
          <dl>
            {statusRows.map(([label, value]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>
                  {label === "Registry API · HTTPS" ? (
                    <StatusIndicator
                      domain="administration"
                      status={saved.https ? "available" : "disabled"}
                      label={value}
                    />
                  ) : label === "Registry API · HTTP" ? (
                    <StatusIndicator
                      domain="readiness"
                      status={
                        saved.status === "Restricted"
                          ? "restricted"
                          : "disabled"
                      }
                      label={value}
                    />
                  ) : (
                    value
                  )}
                </dd>
              </div>
            ))}
          </dl>
          <h3>Listener availability</h3>
          <dl>
            <div>
              <dt>Primary listener</dt>
              <dd>
                <code>{saved.primaryAddress}</code>
              </dd>
            </div>
            <div>
              <dt>HTTP capability</dt>
              <dd>
                {saved.listener.available ? (
                  <code>{saved.listener.address}</code>
                ) : (
                  "Unavailable"
                )}
              </dd>
            </div>
            <div>
              <dt>Policy source</dt>
              <dd>{saved.source}</dd>
            </div>
            <div>
              <dt>Proxy boundary</dt>
              <dd>
                {saved.trustedProxies?.join(", ") || "Direct connections"}
              </dd>
            </div>
          </dl>
          <p>
            <LockKeyhole size={13} aria-hidden="true" /> Listener addresses and
            trusted proxy boundaries are deployment-managed. A locally bound
            listener does not prove external reachability. Container ports and
            firewalls must be configured by the operator.
          </p>
        </aside>
      </div>
      <footer className="http-api-footer">
        {expands && (
          <label className="http-api-confirm">
            <Checkbox
              checked={confirmed}
              onCheckedChange={(v) => setConfirmed(v === true)}
              disabled={busy}
            />
            I confirm enabling shared sources or expanding unencrypted API
            access for the listed networks.
          </label>
        )}
        {(entry.trim() || networkError) && (
          <p role="status">
            Add or cancel the network entry before saving.
            {networkError ? " " + networkError : ""}
          </p>
        )}
        {error && (
          <div ref={feedback} tabIndex={-1}>
            <Alert tone="danger" title="HTTP policy could not be applied">
              {error}
            </Alert>
          </div>
        )}
        {success && (
          <Alert tone="success" title="Policy applied">
            {success}
          </Alert>
        )}
        <div className="http-api-save">
          <p>
            {dirty ? "Unsaved changes · " : ""}Changes apply immediately. No
            restart required.
          </p>
          <div>
            <Button
              disabled={busy || (!dirty && !entry.trim())}
              onClick={discard}
            >
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={blocked}
              loading={busy}
              onClick={() => void save()}
            >
              Save &amp; Apply
            </Button>
          </div>
        </div>
      </footer>
    </Card>
  );
}
