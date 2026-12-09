import { DetailsList } from "./AdministrationUI";
import { Alert, Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "./ui";

export type NetworkConfiguration = {
  migratedLegacy?: boolean;
  defaultAction: "Deny" | "Allow";
  policyVersion: string;
  protectedDestinations: string;
  deploymentBoundary: {
    allowedPorts?: number[];
    ceilingConfigured?: boolean;
    status: string;
    origin: string;
    key: string;
    networks: string[];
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

export function NetworkBoundaryDiagnostics({configuration}: {configuration: NetworkConfiguration}) {
  const { deploymentBoundary } = configuration;
  if (!deploymentBoundary) return <Alert tone="danger" title="Configuration unavailable">Core did not return its current deployment restrictions.</Alert>;
  if (!deploymentBoundary.ceilingConfigured && !deploymentBoundary.allowedPorts?.length) return null;
  return (
    <details className="network-panel">
      <summary>Independent operator restrictions</summary>
      <p>{deploymentBoundary.status}</p>
      {deploymentBoundary.networks.length > 0 && <p>Operator networks: {deploymentBoundary.networks.join(", ")}</p>}
      {Boolean(deploymentBoundary.allowedPorts?.length) && <p>Operator ports: {deploymentBoundary.allowedPorts?.join(", ")}</p>}
    </details>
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
          <DialogTitle>Independent operator restrictions</DialogTitle>
          <DialogDescription>
            Read-only configuration enforced by Core.
          </DialogDescription>
        </DialogHeader>
        <DialogBody className="admin-stack network-deployment-details">
          <DetailsList
            items={[
              ["Status", boundary.status],
              ["Origin", boundary.origin],
              ["Execution source", boundary.executionSource],
              [
                "Allowed destination ports",
                boundary.allowedPorts?.length
                  ? boundary.allowedPorts.join(", ")
                  : "No additional deployment port restriction",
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
                  ? "The operator ceiling contains no destinations."
                  : "No authorized networks reported."}
              </p>
            )}
          </section>
        </DialogBody>
        <DialogFooter>
          <Button onClick={onClose}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
