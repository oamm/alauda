import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { NetworkBoundaryDiagnostics, type NetworkConfiguration } from "./NetworkPolicyConfiguration";

const configuration: NetworkConfiguration = {
  defaultAction: "Deny", policyVersion:"8",
  protectedDestinations:"Enforced", deploymentBoundary: {status:"Not configured", origin:"Core", key:"networkSecurity.deploymentCeiling", networks:[], executionSource:"Core"},
};

it("omits deployment diagnostics when no independent boundary exists", () => {
  render(<NetworkBoundaryDiagnostics configuration={configuration} />);
  expect(screen.queryByText("Independent operator restrictions")).toBeNull();
});

it("exposes retained operator restrictions without mutation controls", () => {
  render(<NetworkBoundaryDiagnostics configuration={{...configuration, deploymentBoundary:{...configuration.deploymentBoundary, ceilingConfigured:true, networks:["10.1.2.0/24"], allowedPorts:[5432]}}} />);
  fireEvent.click(screen.getByText("Independent operator restrictions"));
  expect(screen.getByText(/10.1.2.0/)).toBeVisible();
  expect(screen.getByText(/5432/)).toBeVisible();
  expect(screen.queryByRole("button")).toBeNull();
});

it("exposes an explicitly empty operator ceiling in consolidated mode", () => {
  render(<NetworkBoundaryDiagnostics configuration={{...configuration, deploymentBoundary:{...configuration.deploymentBoundary, ceilingConfigured:true, status:"Explicitly empty ceiling"}}} />);
  fireEvent.click(screen.getByText("Independent operator restrictions"));
  expect(screen.getByText(/Explicitly empty ceiling/)).toBeVisible();
});
