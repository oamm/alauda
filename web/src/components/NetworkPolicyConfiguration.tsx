import { useState, type FormEvent } from "react";
import {
  LockKeyhole,
  Network,
  Shield,
  ShieldAlert,
  CircleCheck,
  CircleX,
} from "lucide-react";
import type { ManagedNetwork } from "./ManagedNetworksDialog";
import { DetailsList, errorText, networkURL, send } from "./AdministrationUI";
import {
  DialogFeedback,
  Alert,
  Button,
  Checkbox,
  Dialog,
  DialogBody,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "./ui";

export type NetworkConfiguration = {
  managementMode?: "deployment-managed" | "runtime-managed";
  canManageNetworks?: boolean;
  networkAuthorization?: {
    managementMode: string;
    networks: ManagedNetwork[];
    allowPublicHostnames: boolean;
    legacyImported?: boolean;
  };
  networkWarnings?: string[];
  defaultAction: "Deny" | "Allow";
  policyVersion: string;
  canConfigure: boolean;
  protectedDestinations: string;
  deploymentBoundary: {
    allowedPorts?: number[];
    ceilingConfigured?: boolean;
    status: string;
    origin: string;
    key: string;
    networks: string[];
    boundaryOnly: boolean;
    executionSource: string;
  };
};

export const defaultPolicyLabel = (
  action?: NetworkConfiguration["defaultAction"],
) =>
  action === "Allow"
    ? "Default allow"
    : action === "Deny"
      ? "Default deny"
      : "Unavailable";

export function EffectiveNetworkConfiguration({
  configuration,
  error,
  loading,
  view,
  configure,
  manage,
}: {
  configuration?: NetworkConfiguration;
  error?: string;
  loading: boolean;
  view: () => void;
  configure: () => void;
  manage?: () => void;
}) {
  const boundary = configuration?.deploymentBoundary;
  const runtime = configuration?.managementMode === "runtime-managed";
  const count = runtime
    ? (configuration?.networkAuthorization?.networks.filter((n) => n.enabled)
        .length ?? 0)
    : (boundary?.networks.length ?? 0);
  const publicNames =
    runtime &&
    Boolean(configuration?.networkAuthorization?.allowPublicHostnames);
  return (
    <section
      className="network-panel"
      aria-labelledby="effective-network-heading"
    >
      <header className="network-panel-heading">
        <div>
          <h2 id="effective-network-heading">
            Effective security configuration
          </h2>
          <p>
            Destination eligibility, authorization and mandatory protections.
          </p>
        </div>
      </header>
      {loading && <p role="status">Loading effective configuration…</p>}
      {error && (
        <Alert tone="danger" title="Configuration unavailable">
          {error}
        </Alert>
      )}
      {boundary && configuration && (
        <div className="network-config-rows">
          <div>
            <span className="network-setting-icon">
              {runtime ? (
                <Network size={18} aria-hidden="true" />
              ) : (
                <LockKeyhole size={18} aria-hidden="true" />
              )}
            </span>
            <div>
              <h3>Allowed networks</h3>
              <strong>
                {count
                  ? `${count} authorized ${count === 1 ? "network" : "networks"}`
                  : runtime
                    ? "No managed networks"
                    : "No networks authorized"}
              </strong>
              <p>
                {runtime ? "Runtime-managed" : "Deployment-managed · Read-only"}{" "}
                · Policy revision {configuration.policyVersion}
              </p>
              <p>
                {runtime
                  ? publicNames
                    ? "Explicit public hostname authorization enabled. Matching Allow rules are required."
                    : "Public hostname authorization disabled. Enabled managed networks establish eligibility only."
                  : "Deployment networks define the mandatory boundary and existing grant behavior."}
              </p>
            </div>
            {runtime ? (
              configuration.canManageNetworks && manage ? (
                <Button size="sm" onClick={manage}>
                  Manage networks
                </Button>
              ) : (
                <span className="admin-secondary">Read-only</span>
              )
            ) : (
              <Button size="sm" onClick={view}>
                View configuration
              </Button>
            )}
          </div>
          <div>
            <span className="network-setting-icon">
              <Shield size={18} aria-hidden="true" />
            </span>
            <div>
              <h3>Default network policy</h3>
              <strong
                data-tone={
                  configuration.defaultAction === "Allow"
                    ? "warning"
                    : undefined
                }
              >
                {defaultPolicyLabel(configuration.defaultAction)}
              </strong>
              <p>
                Fallback for eligible Core health destinations after explicit
                denials and applicable rules.
              </p>
            </div>
            {configuration.canConfigure && (
              <Button size="sm" onClick={configure}>
                Configure
              </Button>
            )}
          </div>
          <div>
            <span className="network-setting-icon">
              <LockKeyhole size={18} aria-hidden="true" />
            </span>
            <div>
              <h3>Protected destinations</h3>
              <span>System-managed</span>
              <p>
                Rules and default policy cannot grant access to protected
                addresses or infrastructure metadata.
              </p>
            </div>
            <strong
              data-tone={
                configuration.protectedDestinations === "Enforced"
                  ? "success"
                  : undefined
              }
            >
              {configuration.protectedDestinations}
            </strong>
          </div>
          <div>
            <span className="network-setting-icon">
              <LockKeyhole size={18} aria-hidden="true" />
            </span>
            <div>
              <h3>Deployment restrictions</h3>
              <strong>
                {runtime && boundary.status === "Not configured"
                  ? "Not configured"
                  : boundary.status}
              </strong>
              <p>Externally managed · Read-only</p>
              <p>
                {runtime && boundary.status === "Not configured"
                  ? "Mandatory security protections remain enforced. No external CIDR ceiling is configured."
                  : boundary.status === "Explicitly empty ceiling"
                    ? "The explicitly empty external ceiling denies outbound service connections."
                    : "Runtime authorization cannot exceed the operator-owned network and port limits."}
              </p>
              {boundary.networks.length > 0 && (
                <div className="network-code-list">
                  {boundary.networks.slice(0, 4).map((n) => (
                    <code key={n}>{n}</code>
                  ))}
                  {boundary.networks.length > 4 && (
                    <small>+{boundary.networks.length - 4} more</small>
                  )}
                </div>
              )}
            </div>
            <Button size="sm" onClick={view}>
              View deployment configuration
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}

export function DeploymentNetworkDialog({
  boundary,
  onClose,
}: {
  boundary: NetworkConfiguration["deploymentBoundary"];
  onClose: () => void;
}) {
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent size="lg" className="network-config-dialog">
        <DialogHeader>
          <DialogTitle>
            {boundary.key === "health.allowedNetworks"
              ? "Deployment network boundary"
              : "Deployment restrictions"}
          </DialogTitle>
          <DialogDescription>
            Read-only configuration enforced by Core.
          </DialogDescription>
        </DialogHeader>
        <DialogBody className="admin-stack network-deployment-details">
          <DetailsList
            items={[
              ["Status", boundary.status],
              ["Configuration key", <code>{boundary.key}</code>],
              ["Origin", boundary.origin],
              ["Execution source", boundary.executionSource],
              [
                "Allowed destination ports",
                boundary.allowedPorts?.length
                  ? boundary.allowedPorts.join(", ")
                  : "No additional deployment port restriction",
              ],
              [
                "Mode",
                boundary.status === "Not configured"
                  ? "No external network ceiling"
                  : boundary.boundaryOnly
                    ? "Mandatory boundary only"
                    : "Mandatory boundary with inherited Core grants",
              ],
            ]}
          />
          <section>
            <h3>Authorized networks</h3>
            {boundary.networks.length ? (
              <ul className="network-code-list">
                {boundary.networks.map((cidr) => (
                  <li key={cidr}>
                    <code>{cidr}</code>
                  </li>
                ))}
              </ul>
            ) : (
              <p>
                {boundary.status === "No networks authorized"
                  ? "Core has no authorized outbound networks."
                  : "No authorized networks reported."}
              </p>
            )}
          </section>
          <p className="network-deployment-guidance">
            Ask the deployment administrator to review{" "}
            <code>{boundary.key}</code> and <code>health.allowedPorts</code> in
            the effective Core configuration, then restart Core replicas with
            the same configuration. Managed rules cannot expand configured
            deployment limits. When no external ceiling is configured, mandatory
            protections and runtime eligibility remain enforced.
          </p>
        </DialogBody>
        <DialogFooter>
          <Button onClick={onClose}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function DefaultNetworkPolicyDialog({
  configuration,
  onClose,
  onSaved,
}: {
  configuration: NetworkConfiguration;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [action, setAction] = useState(configuration.defaultAction);
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const needsConfirmation =
    action === "Allow" && configuration.defaultAction === "Deny";
  const canSave =
    configuration.canConfigure &&
    action !== configuration.defaultAction &&
    (!needsConfirmation || confirmed);
  async function save(event: FormEvent) {
    event.preventDefault();
    if (busy || !canSave) return;
    setBusy(true);
    setError("");
    try {
      await send(networkURL + "/configuration", "PUT", {
        defaultAction: action,
        policyVersion: configuration.policyVersion,
        confirmed,
      });
      onSaved();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  }
  const modes = [
    {
      action: "Deny",
      Icon: Shield,
      description:
        configuration.managementMode === "runtime-managed"
          ? "Requires an explicit Allow rule within eligible destinations."
          : "Requires an explicit rule or inherited deployment grant.",
      note: "Recommended for production environments.",
    },
    {
      action: "Allow",
      Icon: ShieldAlert,
      description:
        "Unmatched eligible destinations may be allowed within mandatory boundaries.",
      note: "Suitable for controlled environments.",
    },
  ] as const;
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        size="lg"
        className="network-config-dialog network-default-dialog"
        dismissLocked={busy}
        dismissDirty={false}
      >
        <DialogHeader>
          <DialogTitle>Configure default network policy</DialogTitle>
          <DialogDescription>
            Define the fallback authorization behavior for Core health checks.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={save}>
          <DialogBody className="admin-stack">
            <fieldset className="network-mode-options" disabled={busy}>
              <legend className="sr-only">Default network policy</legend>
              {modes.map((mode) => (
                <label className="network-mode-card" key={mode.action}>
                  <input
                    type="radio"
                    name="default-network-policy"
                    checked={mode.action === action}
                    onChange={() => {
                      setAction(mode.action);
                      setConfirmed(false);
                    }}
                  />
                  <mode.Icon
                    className="network-mode-icon"
                    size={22}
                    data-tone={mode.action === "Allow" ? "warning" : undefined}
                    aria-hidden="true"
                  />
                  <span>
                    <strong>{defaultPolicyLabel(mode.action)}</strong>
                    {mode.description}
                    <small className="admin-secondary">{mode.note}</small>
                  </span>
                </label>
              ))}
            </fieldset>
            <table className="network-preview-table">
              <caption>Effective behavior preview</caption>
              <thead>
                <tr>
                  <th scope="col">Connection scenario</th>
                  <th scope="col">Effective decision</th>
                </tr>
              </thead>
              <tbody>
                {(
                  [
                    ["Explicit Allow rule", true],
                    ["Explicit Deny rule", false],
                    ["No matching authorization", action === "Allow"],
                    ["Protected system destination", false],
                    ["Outside destination eligibility", false],
                    ["Outside an external deployment ceiling", false],
                  ] as const
                ).map(([scenario, allowed]) => (
                  <tr key={scenario}>
                    <th scope="row">{scenario}</th>
                    <td>
                      <span
                        className="network-decision"
                        data-tone={allowed ? "success" : "danger"}
                      >
                        {allowed ? (
                          <CircleCheck size={15} />
                        ) : (
                          <CircleX size={15} />
                        )}
                        {allowed
                          ? "Allowed within eligible destinations and mandatory limits"
                          : "Denied"}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="network-boundary-note">
              <LockKeyhole size={16} aria-hidden="true" />
              <div>
                <strong>Mandatory security boundaries</strong>
                <p>
                  Destination eligibility, configured deployment ceilings and
                  protected destinations cannot be overridden by this setting.
                  Explicit denials take precedence. Agent, DNS and
                  secret-provider requirements still apply.
                </p>
              </div>
            </div>
            {action === "Allow" && (
              <Alert tone="warning" title="More permissive authorization">
                Destinations without matching authorization may be allowed only
                within eligible destinations and mandatory network boundaries.
                Explicit denials and protected destination restrictions remain
                enforced.
              </Alert>
            )}
            {needsConfirmation && (
              <label className="network-confirmation">
                <Checkbox
                  checked={confirmed}
                  onCheckedChange={(value) => setConfirmed(value === true)}
                  disabled={busy}
                />
                I understand that unmatched Core destinations can be allowed.
              </label>
            )}
            {error && (
              <DialogFeedback
                title="Configuration could not be saved"
                message={error}
              />
            )}
          </DialogBody>
          <DialogFooter>
            {action !== configuration.defaultAction && (
              <small className="network-unsaved" role="status">
                Unsaved changes
              </small>
            )}
            <DialogCancel onClick={onClose} disabled={busy}>
              Cancel
            </DialogCancel>
            <Button
              type="submit"
              variant="primary"
              loading={busy}
              disabled={busy || !canSave}
            >
              Save configuration
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
