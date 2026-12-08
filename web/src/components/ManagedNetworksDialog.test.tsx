import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { ManagedNetworksDialog } from "./ManagedNetworksDialog";
import {
  EffectiveNetworkConfiguration,
  type NetworkConfiguration,
} from "./NetworkPolicyConfiguration";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const api = vi.mocked(restRequest);
const configuration: NetworkConfiguration = {
  managementMode: "runtime-managed",
  defaultAction: "Deny",
  policyVersion: "8",
  canConfigure: true,
  canManageNetworks: true,
  protectedDestinations: "Enforced",
  networkAuthorization: {
    managementMode: "runtime-managed",
    networks: [
      {
        id: "private",
        network: "192.168.0.109/32",
        description: "Database server",
        enabled: true,
      },
    ],
    allowPublicHostnames: false,
  },
  deploymentBoundary: {
    status: "Not configured",
    key: "networkSecurity.deploymentCeiling",
    origin: "Core deployment configuration",
    networks: [],
    boundaryOnly: true,
    executionSource: "Core and Agent preflight",
  },
};
beforeEach(() => {
  api.mockReset();
});

it("keeps unchanged configuration unsaved and requires confirmation for public expansion", async () => {
  const saved = vi.fn();
  api.mockResolvedValue({});
  render(
    <ManagedNetworksDialog
      configuration={configuration}
      onClose={() => {}}
      onSaved={saved}
    />,
  );
  expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  expect(screen.queryByRole("alert")).toBeNull();
  fireEvent.click(
    screen.getByRole("switch", {
      name: "Allow explicitly authorized public hostnames",
    }),
  );
  expect(
    screen.getByText("Expanded public hostname eligibility"),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  fireEvent.click(screen.getByRole("checkbox"));
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  await waitFor(() => expect(saved).toHaveBeenCalledOnce());
  expect(JSON.parse(String(api.mock.calls[0][1]?.body))).toMatchObject({
    policyVersion: "8",
    allowPublicHostnames: true,
    confirmed: true,
    networks: configuration.networkAuthorization?.networks,
  });
});

it("keeps operation failure outside scrolling content and preserves entries", async () => {
  api.mockRejectedValue(
    new Error("The configuration changed. Reload and try again."),
  );
  render(
    <ManagedNetworksDialog
      configuration={configuration}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("switch", { name: "Enable network 1" }));
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  const feedback = await screen.findByRole("alert");
  expect(feedback).toHaveTextContent("The configuration changed");
  expect(feedback.closest(".alauda-dialog-body")).toBeNull();
  expect(screen.getByText("192.168.0.109/32")).toBeVisible();
  expect(
    screen.getByRole("switch", { name: "Enable network 1" }),
  ).not.toBeChecked();
  expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
  fireEvent.click(
    screen.getByRole("switch", {
      name: "Allow explicitly authorized public hostnames",
    }),
  );
  expect(feedback).toHaveTextContent("The configuration changed");
});

it("supports inline entries, visible readiness, overlap warnings and removal", async () => {
  const user = userEvent.setup();
  render(
    <ManagedNetworksDialog
      configuration={configuration}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Add network" }));
  expect(
    screen.getByText("Network 2: an address or CIDR is required."),
  ).toBeVisible();
  fireEvent.change(screen.getByLabelText("Network 2"), {
    target: { value: "192.168.0.0/24" },
  });
  expect(screen.getByText("Overlapping network ranges")).toBeVisible();
  await user.click(
    screen.getByRole("button", { name: "Actions for network 2" }),
  );
  await user.click(screen.getByRole("menuitem", { name: "Remove" }));
  expect(screen.queryByLabelText("Network 2")).toBeNull();
  expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
});

it("explains empty runtime networks without suggesting public hostname eligibility is disabled", () => {
  const value = {
    ...configuration,
    networkAuthorization: {
      ...configuration.networkAuthorization!,
      networks: [],
      allowPublicHostnames: true,
    },
  };
  render(
    <EffectiveNetworkConfiguration
      configuration={value}
      loading={false}
      view={() => {}}
      configure={() => {}}
      manage={() => {}}
    />,
  );
  expect(screen.getByText("No managed networks")).toBeVisible();
  expect(
    screen.getByText(/Explicit public hostname authorization enabled/),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Manage networks" })).toBeVisible();
  expect(screen.getByText("Not configured")).toBeVisible();
  expect(screen.queryByText("No networks authorized")).toBeNull();
});

it("does not offer runtime editing in deployment-managed mode", () => {
  render(
    <EffectiveNetworkConfiguration
      configuration={{
        ...configuration,
        managementMode: "deployment-managed",
        canManageNetworks: false,
      }}
      loading={false}
      view={() => {}}
      configure={() => {}}
      manage={() => {}}
    />,
  );
  expect(screen.queryByRole("button", { name: "Manage networks" })).toBeNull();
  expect(
    screen.getByRole("button", { name: "View configuration" }),
  ).toBeVisible();
});
