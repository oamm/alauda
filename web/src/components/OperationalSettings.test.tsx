import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { OperationalSettings } from "./OperationalSettings";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

it("shows effective internal values and sources in a read-only dialog", async () => {
  const item = {
    key: "health.workerCount",
    label: "Core health workers",
    behavior: "restart",
    effective: "4",
    bootstrap: "4",
    source: "Environment variable",
    min: 1,
    max: 256,
  };
  const protectedItem = {
    key: "server.logLevel",
    label: "Log level",
    behavior: "live",
    effective: "info",
    bootstrap: "info",
    source: "Deployment enforcement",
    options: ["info", "error"],
    protected: true,
  };
  const request = vi.mocked(restRequest);
  request.mockResolvedValueOnce({
    revision: 1,
    canEdit: true,
    items: [item, protectedItem],
  });
  render(<OperationalSettings />);
  fireEvent.click(
    await screen.findByRole("button", { name: "View diagnostics" }),
  );
  expect(await screen.findByText("Core health workers")).toBeVisible();
  expect(screen.queryByRole("spinbutton")).toBeNull();
  expect(screen.queryByRole("combobox")).toBeNull();
});
