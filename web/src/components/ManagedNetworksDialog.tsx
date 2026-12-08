import { useState, type FormEvent } from "react";
import { LockKeyhole, Network, Plus, Shield } from "lucide-react";
import { errorText, networkURL, send } from "./AdministrationUI";
import {
  defaultPolicyLabel,
  type NetworkConfiguration,
} from "./NetworkPolicyConfiguration";
import {
  ActionMenu,
  Alert,
  Button,
  Checkbox,
  Dialog,
  DialogBody,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFeedback,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Switch,
} from "./ui";

export type ManagedNetwork = {
  id: string;
  network: string;
  description: string;
  enabled: boolean;
  createdAtUtc?: string;
  createdBy?: string;
  updatedAtUtc?: string;
  updatedBy?: string;
};

// Presentation-only range parsing for overlap warnings. Core independently
// validates and canonicalizes every submitted entry and decides authorization.
function displayRange(raw: string) {
  const [host, suffix, extra] = raw.trim().split("/");
  if (extra !== undefined) return;
  let words: number[];
  let size: number;
  if (!host.includes(":")) {
    const bytes = host.split(".");
    if (
      bytes.length !== 4 ||
      bytes.some((b) => !/^\d{1,3}$/.test(b) || Number(b) > 255)
    )
      return;
    words = bytes.map(Number);
    size = 32;
  } else {
    const halves = host.split("::");
    if (halves.length > 2) return;
    const left = halves[0] ? halves[0].split(":") : [];
    const right = halves.length === 2 && halves[1] ? halves[1].split(":") : [];
    if ([...left, ...right].some((w) => !/^[\da-f]{1,4}$/i.test(w))) return;
    if (
      (halves.length === 1 && left.length !== 8) ||
      (halves.length === 2 && left.length + right.length >= 8)
    )
      return;
    words = [
      ...left.map((w) => parseInt(w, 16)),
      ...Array<number>(8 - left.length - right.length).fill(0),
      ...right.map((w) => parseInt(w, 16)),
    ];
    size = 128;
  }
  const bits = suffix === undefined ? size : Number(suffix);
  if (!Number.isInteger(bits) || bits < 0 || bits > size || suffix === "")
    return;
  const value = words.reduce(
    (n, w) => (n << BigInt(size === 32 ? 8 : 16)) + BigInt(w),
    0n,
  );
  const shift = BigInt(size - bits);
  const first = (value >> shift) << shift;
  return { size, first, last: first + (1n << shift) - 1n };
}

export function ManagedNetworksDialog({
  configuration,
  onClose,
  onSaved,
}: {
  configuration: NetworkConfiguration;
  onClose: () => void;
  onSaved: () => void;
}) {
  const persisted = configuration.networkAuthorization;
  const [networks, setNetworks] = useState<ManagedNetwork[]>(
    () => persisted?.networks.map((n) => ({ ...n })) ?? [],
  );
  const [publicNames, setPublicNames] = useState(
    persisted?.allowPublicHostnames ?? false,
  );
  const [editing, setEditing] = useState<number>();
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [invalidRow, setInvalidRow] = useState<number>();
  const enabled = networks.filter((n) => n.enabled).length;
  const changed =
    JSON.stringify(networks) !== JSON.stringify(persisted?.networks ?? []) ||
    publicNames !== Boolean(persisted?.allowPublicHostnames);
  // This is a conservative confirmation prompt, not an authorization decision.
  // Core performs canonical validation, coverage checks and the atomic update.
  const expansion =
    (publicNames && !persisted?.allowPublicHostnames) ||
    networks.some(
      (n) =>
        n.enabled &&
        !persisted?.networks.some(
          (old) => old.enabled && old.network === n.network,
        ),
    );
  const missing = networks.findIndex((n) => !n.network.trim());
  const duplicate = networks.findIndex((n, i) =>
    networks
      .slice(0, i)
      .some(
        (old) =>
          old.network.trim().toLowerCase() === n.network.trim().toLowerCase(),
      ),
  );
  const readiness =
    missing >= 0
      ? `Network ${missing + 1}: an address or CIDR is required.`
      : duplicate >= 0
        ? `Network ${duplicate + 1}: remove the duplicate entry.`
        : "";
  const broad = networks.filter((n) => {
    const [host, bits] = n.network.split("/");
    return (
      n.enabled &&
      bits !== undefined &&
      Number(bits) < (host.includes(":") ? 64 : 24)
    );
  });
  const overlaps = networks.flatMap((n, index) => {
    const a = displayRange(n.network);
    if (!n.enabled || !a) return [];
    return networks
      .slice(0, index)
      .filter((old) => {
        const b = displayRange(old.network);
        return (
          old.enabled &&
          b &&
          a.size === b.size &&
          a.first <= b.last &&
          b.first <= a.last
        );
      })
      .map(
        (old) =>
          `${n.network} overlaps ${old.network}. Both entries keep their configured meaning.`,
      );
  });
  function update(index: number, patch: Partial<ManagedNetwork>) {
    setNetworks((rows) =>
      rows.map((n, i) => (i === index ? { ...n, ...patch } : n)),
    );
    setConfirmed(false);
    if (invalidRow === index && patch.network !== undefined) {
      setError("");
      setInvalidRow(undefined);
    }
  }
  async function save(event: FormEvent) {
    event.preventDefault();
    if (
      busy ||
      !changed ||
      readiness ||
      (expansion && !confirmed) ||
      !configuration.canManageNetworks
    )
      return;
    setBusy(true);
    setError("");
    try {
      await send(networkURL + "/allowed-networks", "PUT", {
        policyVersion: configuration.policyVersion,
        networks,
        allowPublicHostnames: publicNames,
        confirmed,
      });
      onSaved();
    } catch (failure) {
      const message = errorText(failure);
      setError(message);
      const row = /Network (\d+):/i.exec(message);
      if (row) {
        const index = Number(row[1]) - 1;
        setInvalidRow(index);
        setEditing(index);
        requestAnimationFrame(() =>
          document.getElementById(`managed-network-${index}`)?.focus(),
        );
      }
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        size="lg"
        className="managed-networks-dialog"
        dismissLocked={busy}
        dismissDirty={changed}
      >
        <DialogHeader>
          <span className="network-rule-heading-icon">
            <Network size={21} aria-hidden="true" />
          </span>
          <div>
            <DialogTitle>Manage allowed networks</DialogTitle>
            <DialogDescription>
              Configure eligible destinations for outbound connections.
            </DialogDescription>
          </div>
        </DialogHeader>
        <form onSubmit={save}>
          <DialogBody>
            <div className="managed-networks-layout">
              <div className="managed-networks-configuration">
                <section>
                  <header className="managed-networks-heading">
                    <div>
                      <h3>Authorized networks</h3>
                      <p>
                        {enabled} enabled{" "}
                        {enabled === 1 ? "network" : "networks"}
                      </p>
                    </div>
                    <Button
                      size="sm"
                      disabled={busy || networks.length >= 256}
                      onClick={() => {
                        setEditing(networks.length);
                        setNetworks((rows) => [
                          ...rows,
                          {
                            id: "",
                            network: "",
                            description: "",
                            enabled: true,
                          },
                        ]);
                        setConfirmed(false);
                      }}
                    >
                      <Plus size={15} aria-hidden="true" />
                      Add network
                    </Button>
                  </header>
                  {networks.length === 0 ? (
                    <p className="managed-networks-empty">
                      No managed networks. Only explicitly enabled public
                      hostname eligibility can provide an alternative.
                    </p>
                  ) : (
                    <div className="managed-networks-table">
                      <div className="managed-networks-column-headings">
                        <span>Network / CIDR</span>
                        <span>Description</span>
                        <span>Status</span>
                        <span className="sr-only">Actions</span>
                      </div>
                      {networks.map((n, index) => (
                        <div
                          className="managed-network-row"
                          key={n.id || `draft-${index}`}
                        >
                          {editing === index ? (
                            <>
                              <label>
                                <span className="sr-only">
                                  Network {index + 1}
                                </span>
                                <Input
                                  id={`managed-network-${index}`}
                                  maxLength={128}
                                  value={n.network}
                                  disabled={busy}
                                  aria-invalid={
                                    invalidRow === index || !n.network.trim()
                                  }
                                  onChange={(e) =>
                                    update(index, { network: e.target.value })
                                  }
                                  placeholder="IPv4, IPv6 or CIDR"
                                />
                              </label>
                              <label>
                                <span className="sr-only">
                                  Description {index + 1}
                                </span>
                                <Input
                                  value={n.description}
                                  maxLength={1000}
                                  disabled={busy}
                                  onChange={(e) =>
                                    update(index, {
                                      description: e.target.value,
                                    })
                                  }
                                  placeholder="Description (optional)"
                                />
                              </label>
                            </>
                          ) : (
                            <>
                              <code>{n.network}</code>
                              <span className="admin-secondary">
                                {n.description || "No description"}
                              </span>
                            </>
                          )}
                          <label className="managed-network-status">
                            <Switch
                              aria-label={`Enable network ${index + 1}`}
                              checked={n.enabled}
                              disabled={busy}
                              onCheckedChange={(value) =>
                                update(index, { enabled: value })
                              }
                            />
                            <span data-tone={n.enabled ? "success" : undefined}>
                              {n.enabled ? "Enabled" : "Disabled"}
                            </span>
                          </label>
                          <ActionMenu
                            label={`Actions for network ${index + 1}`}
                            items={[
                              {
                                label: "Edit",
                                onSelect: () => setEditing(index),
                                disabled: busy,
                              },
                              {
                                label: "Remove",
                                destructive: true,
                                onSelect: () => {
                                  setNetworks((rows) =>
                                    rows.filter((_, i) => i !== index),
                                  );
                                  setEditing(undefined);
                                  setConfirmed(false);
                                  if (invalidRow === index) {
                                    setInvalidRow(undefined);
                                    setError("");
                                  } else if (
                                    invalidRow !== undefined &&
                                    index < invalidRow
                                  ) {
                                    setInvalidRow(invalidRow - 1);
                                  }
                                },
                                disabled: busy,
                              },
                            ]}
                          />
                          {invalidRow === index && (
                            <p className="managed-network-row-error">{error}</p>
                          )}
                        </div>
                      ))}
                    </div>
                  )}
                  <p className="admin-secondary managed-network-help">
                    Individual addresses become /32 or /128. CIDRs use their
                    canonical network address. Eligibility never overrides
                    protected destinations or a deployment ceiling.
                  </p>
                  {broad.length > 0 && (
                    <Alert tone="warning" title="Broad network ranges">
                      Review {broad.map((n) => n.network).join(", ")}.
                      Overlapping ranges keep their individual meaning;
                      mandatory restrictions remain enforced.
                    </Alert>
                  )}
                  {overlaps.length > 0 && (
                    <Alert tone="warning" title="Overlapping network ranges">
                      <ul>
                        {overlaps.map((w) => (
                          <li key={w}>{w}</li>
                        ))}
                      </ul>
                    </Alert>
                  )}
                </section>
                <section className="managed-public-hostnames">
                  <label>
                    <span>
                      <strong>
                        Allow explicitly authorized public hostnames
                      </strong>
                      <small>
                        Allow exact hostname rules to authorize public resolved
                        addresses without registering individual IP ranges.
                        Mandatory protections, explicit denials, and external
                        deployment restrictions remain enforced.
                      </small>
                    </span>
                    <Switch
                      aria-label="Allow explicitly authorized public hostnames"
                      checked={publicNames}
                      disabled={busy}
                      onCheckedChange={(value) => {
                        setPublicNames(value);
                        setConfirmed(false);
                      }}
                    />
                  </label>
                  {publicNames && (
                    <Alert
                      tone="warning"
                      title="Expanded public hostname eligibility"
                    >
                      An active exact hostname Allow must match purpose,
                      protocol, port, environment and execution source. Private,
                      shared and protected addresses cannot use this mechanism.
                    </Alert>
                  )}
                </section>
                {expansion && (
                  <label className="network-confirmation">
                    <Checkbox
                      checked={confirmed}
                      disabled={busy}
                      onCheckedChange={(value) => setConfirmed(value === true)}
                    />
                    I confirm the proposed expansion of destination eligibility.
                  </label>
                )}
              </div>
              <aside className="managed-networks-summary">
                <h3>Effective configuration</h3>
                <p className="admin-secondary">
                  Proposed unsaved changes; no connectivity test.
                </p>
                <dl>
                  <dt>Mode</dt>
                  <dd>Runtime-managed</dd>
                  <dt>Current revision</dt>
                  <dd>{configuration.policyVersion}</dd>
                  <dt>Enabled networks</dt>
                  <dd>
                    {enabled} proposed ·{" "}
                    {persisted?.networks.filter((n) => n.enabled).length ?? 0}{" "}
                    persisted
                  </dd>
                  <dt>Public hostnames</dt>
                  <dd>{publicNames ? "Enabled" : "Disabled"} (proposed)</dd>
                  <dt>Default policy</dt>
                  <dd>{defaultPolicyLabel(configuration.defaultAction)}</dd>
                  <dt>Protected destinations</dt>
                  <dd>{configuration.protectedDestinations}</dd>
                  <dt>Deployment ceiling</dt>
                  <dd>{configuration.deploymentBoundary.status}</dd>
                </dl>
                <div className="network-boundary-note">
                  <LockKeyhole size={16} aria-hidden="true" />
                  <p>
                    Mandatory protections and operator-owned ceilings cannot be
                    overridden. Agent-local restrictions remain independent.
                  </p>
                </div>
              </aside>
            </div>
          </DialogBody>
          {readiness && (
            <DialogFeedback
              tone="warning"
              title="Complete the network configuration"
              message={readiness}
            />
          )}
          {error && (
            <DialogFeedback
              title="Network configuration could not be saved"
              message={error}
            />
          )}
          <DialogFooter>
            <small className="managed-networks-audit">
              <Shield size={15} />
              Changes are audited
            </small>
            <DialogCancel disabled={busy} onClick={onClose}>
              Cancel
            </DialogCancel>
            <Button
              variant="primary"
              type="submit"
              loading={busy}
              disabled={
                busy ||
                !changed ||
                Boolean(readiness) ||
                (expansion && !confirmed) ||
                !configuration.canManageNetworks
              }
            >
              Save changes
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
