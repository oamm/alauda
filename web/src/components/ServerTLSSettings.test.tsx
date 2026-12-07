import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { ServerTLSSettings } from "./ServerTLSSettings";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

const request = vi.mocked(restRequest);
beforeEach(() => {
  request.mockReset();
});

it("shows effective external TLS and previews deployment choices without a mutation", async () => {
  request.mockResolvedValue({
    mode: "external",
    https: false,
    connectionProtocol: "http",
    status: "Externally managed",
    autoRenew: false,
    publicBaseURL: "https://alauda.example.test",
    trustedProxies: ["192.0.2.5/32"],
    externalIngressVerified: true,
    origins: { mode: "environment variable" },
  });
  render(<ServerTLSSettings />);
  const choices = await screen.findByRole("group", { name: "Transport setup options" });
  const external = within(choices).getByRole("button", { name: /External TLS termination/ });
  expect(external).toHaveAttribute("aria-pressed", "true");
  expect(within(external).getByText("Active")).toBeVisible();
  expect(screen.getByText("https://alauda.example.test")).toBeVisible();
  expect(screen.getByText("192.0.2.5/32")).toBeVisible();
  expect(screen.getByText("environment variable")).toBeVisible();
  expect(screen.getByText("Received through a trusted proxy over public HTTPS")).toBeVisible();
  expect(screen.queryByRole("heading", { name: "Certificate management" })).not.toBeInTheDocument();
  fireEvent.click(within(choices).getByRole("button", { name: /Managed TLS/ }));
  expect(screen.getByText("Managed TLS setup")).toBeVisible();
  expect(within(external).getByText("Active")).toBeVisible();
  expect(request.mock.calls.map(([path]) => path)).toEqual(["/api/v1/settings/tls"]);
});

it("shows the HTTP warning and omits local certificate actions", async () => {
  request.mockResolvedValue({ mode: "disabled", https: false, connectionProtocol: "http", status: "Disabled", autoRenew: false });
  render(<ServerTLSSettings />);
  expect(await screen.findByText("Core serves unencrypted HTTP")).toBeVisible();
  expect(screen.getByText("Not in use")).toBeVisible();
  expect(screen.getByText("Not applicable")).toBeVisible();
  expect(screen.queryByRole("button", { name: /^(download|renew|prepare certificate)/i })).not.toBeInTheDocument();
});
