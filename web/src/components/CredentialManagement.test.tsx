import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { restRequest } from "../api";
import {
  CredentialManagement,
  type CredentialManagementState,
} from "./CredentialManagement";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

const api = vi.mocked(restRequest);
const initial: CredentialManagementState = {
  allowRegistration: true,
  registrationAvailable: true,
  policyEditable: true,
  revision: 3,
  algorithm: "AES-256-GCM",
  keySource: "Automatically managed",
  keyStatus: "Available",
  keyVersion: "v1.0000000000000000",
  protectedProviders: 1,
  unavailableProviders: 0,
  previousKeyProviders: 0,
};

it("updates the registration policy through the current revision", async () => {
  let state = initial;
  api.mockImplementation(async (_url, options) => {
    if (options?.method === "PUT") {
      expect(JSON.parse(String(options.body))).toEqual({
        allowRegistration: false,
        revision: 3,
      });
      state = { ...state, allowRegistration: false, revision: 4 };
    }
    return state;
  });
  render(<CredentialManagement />);
  const toggle = await screen.findByRole("switch", {
    name: "Allow application-managed credentials",
  });
  fireEvent.click(toggle);
  await waitFor(() => expect(toggle).not.toBeChecked());
  expect(
    screen.getByText("Credential registration policy updated."),
  ).toBeVisible();
});

it("shows protected deployment settings as read-only", async () => {
  api.mockReset();
  api.mockResolvedValue({
    ...initial,
    policyEditable: false,
    registrationAvailable: false,
    allowRegistration: false,
    reason: "DeploymentRestriction",
    keyStatus: "Recovery required",
    unavailableProviders: 1,
  });
  render(<CredentialManagement />);
  expect(await screen.findByRole("switch")).toBeDisabled();
  expect(screen.getByText("Recovery required")).toBeVisible();
  expect(screen.getByText(/Core deployment prohibits/)).toBeVisible();
  expect(api).toHaveBeenCalledTimes(1);
});
