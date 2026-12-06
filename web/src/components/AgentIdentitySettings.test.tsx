import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { APIError, restRequest } from "../api";
import { SettingsWorkspace } from "./SettingsWorkspace";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const api = vi.mocked(restRequest);
const url = "/api/v1/settings/agents/certificate-authority";
const inactive = {
  managed: true,
  external: false,
  externalTrusted: false,
  status: "Not initialized",
  lifetimeHours: 720,
  renewalHours: 168,
  enrollmentMinutes: 15,
  canInitialize: true,
  summary: { valid: 0, expiring: 0, expired: 0, revoked: 0, pending: 0 },
};
const certificate = {
  commonName: "Alauda Agent Client CA",
  issuer: "Alauda Agent Client CA",
  fingerprint: "1a".repeat(32),
  serial: "81cafe",
  algorithm: "ECDSA",
  issuedAt: 1786000000,
  expiresAt: 1944000000,
};

beforeEach(() => {
  api.mockReset();
  window.history.replaceState({}, "", "/settings/agent-identity");
});
afterEach(() => window.history.replaceState({}, "", "/"));

it("opens the dedicated route and initializes only after confirmation", async () => {
  let active = false;
  api.mockImplementation(async (path, init) => {
    if (path === url + "/initialize" && init?.method === "POST") {
      active = true;
      return undefined;
    }
    if (path !== url) return { items: [] };
    return active
      ? {
          ...inactive,
          certificate,
          publicCertificate: "public fixture",
          status: "Active",
          canInitialize: false,
        }
      : inactive;
  });
  render(<SettingsWorkspace />);
  expect(screen.getByRole("link", { name: "Agent identity" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Initialize managed CA" }),
  );
  const confirmation = within(
    screen.getByRole("dialog", { name: "Initialize managed agent CA?" }),
  );
  expect(api.mock.calls.some(([path]) => path.endsWith("/initialize"))).toBe(
    false,
  );
  fireEvent.click(
    confirmation.getByRole("button", {
      name: "Initialize certificate authority",
    }),
  );
  await waitFor(() =>
    expect(api).toHaveBeenCalledWith(
      url + "/initialize",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ confirmed: true }),
      }),
    ),
  );
  const ca = within(
    await screen.findByRole("region", {
      name: "Managed certificate authority",
    }),
  );
  expect(await ca.findByText(certificate.fingerprint)).toBeVisible();
  expect(
    ca.getByRole("button", { name: "Download public CA certificate" }),
  ).toBeVisible();
  expect(
    ca.queryByRole("button", { name: "Initialize managed CA" }),
  ).not.toBeInTheDocument();
});

it("shows external trust and hides initialization when it is unavailable", async () => {
  api.mockImplementation(async (path) =>
    path === url
      ? {
          ...inactive,
          managed: false,
          external: true,
          externalTrusted: true,
          status: "Disabled",
          canInitialize: false,
        }
      : { items: [] },
  );
  render(<SettingsWorkspace />);
  expect(
    await screen.findByText("External issuers trusted by deployment"),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Initialize managed CA" }),
  ).not.toBeInTheDocument();
});

it("shows permission denial without exposing trust actions", async () => {
  api.mockImplementation(async (path) => {
    if (path === url) throw new APIError("Permission denied", 403);
    return { items: [] };
  });
  render(<SettingsWorkspace />);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Permission denied",
  );
  expect(
    screen.queryByRole("button", { name: "Initialize managed CA" }),
  ).not.toBeInTheDocument();
});
