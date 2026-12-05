import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { Agents, agentsURL } from "./Agents";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const api = vi.mocked(restRequest);
const environments = [
  { id: "fixture", key: "fixture", name: "Fixture", enabled: true },
];
const agent = {
  id: "a1",
  name: "East probe",
  registeredAt: 0,
  lastHeartbeat: 0,
  environmentId: "fixture",
  enrollment: "Pending",
  connectivity: "Online",
  readiness: "Restricted",
  administrativeStatus: "Enabled",
};
const page = {
  enabled: true,
  coreUrl: "https://core.example",
  permissions: { enroll: true },
  counts: { total: 1, online: 1, offline: 0, restricted: 1 },
  agents: [agent],
  nextPageToken: "",
};
beforeEach(() => { api.mockReset(); });

it("shows connectivity independently of readiness and respects enrollment permission", async () => {
  api.mockResolvedValue({ ...page, permissions: {} });
  render(<Agents environments={environments} />);
  const row = await screen.findByRole("row", { name: /East probe/ });
  expect(within(row).getByText("Online")).toBeInTheDocument();
  expect(within(row).getByText("Restricted")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Add agent" })).toBeDisabled();
});

it("generates the invitation only on request and clears the one-time value on close", async () => {
  const token = "fixture-one-time-invitation";
  api.mockImplementation(async (path) =>
    path.endsWith("/enrollments")
      ? { id: agent.id, enrollmentToken: token }
      : path.endsWith("/a1")
        ? agent
        : page,
  );
  render(<Agents environments={environments} />);
  const add = screen.getByRole("button", { name: "Add agent" });
  await waitFor(() => expect(add).toBeEnabled());
  fireEvent.click(add);
  const modal = within(screen.getByRole("dialog"));
  fireEvent.change(modal.getByLabelText("Agent name"), {
    target: { value: "East probe" },
  });
  fireEvent.change(modal.getByLabelText("Environment"), {
    target: { value: "fixture" },
  });
  fireEvent.click(modal.getByRole("button", { name: "Continue" }));
  expect(modal.getByText(/official releases/i)).toHaveAttribute(
    "href",
    "https://github.com/oamm/alauda/releases",
  );
  fireEvent.click(modal.getByRole("button", { name: "Continue" }));
  expect(api.mock.calls.some(([p]) => p.endsWith("/enrollments"))).toBe(false);
  fireEvent.click(modal.getByRole("button", { name: "Generate token" }));
  expect(await modal.findByDisplayValue(token)).toBeVisible();
  expect(
    api.mock.calls.filter(([p]) => p === agentsURL + "/enrollments"),
  ).toHaveLength(1);
  expect(JSON.stringify([localStorage, sessionStorage])).not.toContain(token);
  fireEvent.click(modal.getByRole("button", { name: "Close" }));
  await waitFor(() =>
    expect(screen.queryByDisplayValue(token)).not.toBeInTheDocument(),
  );
});
