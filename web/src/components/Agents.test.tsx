import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { APIError, restRequest } from "../api";
import { Agents, agentsURL } from "./Agents";
import {
  AgentEnrollment,
  agentJoinCommand,
  enrollmentOrigin,
} from "./AgentEnrollment";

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
beforeEach(() => {
  api.mockReset();
});

it("shows connectivity independently of readiness and respects enrollment permission", async () => {
  api.mockResolvedValue({
    ...page,
    permissions: {},
    agents: [
      {
        ...agent,
        enrollment: "Consumed",
        lastHeartbeat: 1700000000,
        registeredAt: 1700000000,
      },
    ],
  });
  render(<Agents environments={environments} />);
  const row = await screen.findByRole("row", { name: /East probe/ });
  expect(within(row).getByText("Online")).toBeInTheDocument();
  expect(within(row).getByText("Restricted")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Add agent" })).toBeDisabled();
});

it("generates the invitation only on request and clears the one-time value on close", async () => {
  userEvent.setup();
  const token = "fixture-one-time-invitation";
  api.mockImplementation(async (path) =>
    path.endsWith("/enrollments")
      ? {
          id: agent.id,
          enrollmentToken: token,
          expiresAt: Math.floor(Date.now() / 1000) + 90,
        }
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
  expect(api.mock.calls.some(([p]) => p.endsWith("/enrollments"))).toBe(false);
  fireEvent.click(modal.getByRole("button", { name: "Generate token" }));
  expect(await modal.findByDisplayValue(token)).toHaveAttribute(
    "type",
    "password",
  );
  expect(
    modal.getByRole("link", { name: "Open official release artifacts" }),
  ).toBeVisible();
  expect(modal.getByText(/alauda-agent join --core/)).not.toHaveTextContent(
    token,
  );
  fireEvent.click(modal.getByRole("button", { name: "Copy command" }));
  await modal.findByRole("button", { name: "Copied" });
  expect(await navigator.clipboard.readText()).toBe(
    `sudo alauda-agent join --core 'https://core.example' --token '${token}'`,
  );
  expect(
    api.mock.calls.filter(([p]) => p === agentsURL + "/enrollments"),
  ).toHaveLength(1);
  expect(JSON.stringify([localStorage, sessionStorage])).not.toContain(token);
  fireEvent.click(modal.getByRole("button", { name: "Close" }));
  await waitFor(() =>
    expect(screen.queryByDisplayValue(token)).not.toBeInTheDocument(),
  );
});

it("counts the complete scope and separates administrative disablement from connectivity", async () => {
  const disabled = {
    ...agent,
    id: "a2",
    name: "Paused probe",
    administrativeStatus: "Disabled",
    connectivity: "Offline",
    readiness: "Disabled",
    enrollment: "Consumed",
    lastHeartbeat: 1700000000,
  };
  const offline = {
    ...agent,
    id: "a3",
    name: "Remote probe",
    connectivity: "Offline",
    readiness: "Restricted",
    enrollment: "Consumed",
  };
  api.mockImplementation(async (path) =>
    new URL(path, "https://core.example").searchParams.get("pageToken") ===
    "100"
      ? { ...page, agents: [disabled, offline], nextPageToken: "" }
      : { ...page, agents: [agent], nextPageToken: "100" },
  );
  render(<Agents environments={environments} environmentScope="fixture" />);
  const summary = await screen.findByRole("group", {
    name: "Agent summary filters",
  });
  const total = within(summary).getByRole("button", { name: /Total agents/ });
  await waitFor(() => expect(total).toHaveTextContent("3"));
  expect(
    within(summary).getByRole("button", { name: /Offline/ }),
  ).toHaveTextContent("1");
  expect(
    within(summary).getByRole("button", { name: /Restricted/ }),
  ).toHaveTextContent("0");
  expect(
    within(summary).getByRole("button", { name: /Disabled/ }),
  ).toHaveTextContent("1");
  expect(
    within(summary).getByRole("button", { name: /Pending enrollment/ }),
  ).toHaveTextContent("1");
  expect(
    api.mock.calls.every(([path]) => path.includes("environment=fixture")),
  ).toBe(true);
  expect(screen.queryByLabelText("Filter environment")).not.toBeInTheDocument();
  const table = within(screen.getByRole("table", { name: "Agents" }));
  const paused = table.getByRole("row", { name: /Paused probe/ });
  expect(within(paused).getByText("Not monitored")).toBeVisible();
  expect(within(paused).queryByText("Offline")).not.toBeInTheDocument();
  const offlineCard = within(summary).getByRole("button", { name: /Offline/ });
  fireEvent.click(offlineCard);
  expect(offlineCard).toHaveAttribute("aria-pressed", "true");
  expect(
    table.queryByRole("row", { name: /Paused probe/ }),
  ).not.toBeInTheDocument();
  expect(table.getByRole("row", { name: /Remote probe/ })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
  expect(total).toHaveAttribute("aria-pressed", "true");
  expect(table.getByRole("row", { name: /Paused probe/ })).toBeVisible();
});

it("preserves the current page and selected drawer during a refresh", async () => {
  const others = Array.from({ length: 26 }, (_, i) => ({
    ...agent,
    id: "probe-" + i,
    name: "Probe " + i,
  }));
  let finishRefresh: (value: unknown) => void = () => {};
  let inventoryReads = 0;
  api.mockImplementation(async (path) => {
    if (path.endsWith("/history")) return [];
    if (path.endsWith("/probe-25")) return others[25];
    if (inventoryReads++ === 0) return { ...page, agents: others };
    return new Promise((resolve) => {
      finishRefresh = resolve;
    });
  });
  const { rerender } = render(<Agents environments={environments} />);
  const table = within(await screen.findByRole("table", { name: "Agents" }));
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  fireEvent.click(table.getByRole("button", { name: "Probe 25" }));
  const drawer = await screen.findByRole("dialog", { name: "Probe 25" });
  expect(
    within(drawer).getByRole("heading", { name: "Assigned health checks" }),
  ).toBeVisible();
  rerender(<Agents environments={environments} refreshRevision={1} />);
  await waitFor(() => expect(inventoryReads).toBe(2));
  expect(
    within(drawer).getByRole("heading", { name: "Connectivity and readiness" }),
  ).toBeVisible();
  expect(
    table.getByText("Probe 25", { selector: "button" }),
  ).toBeInTheDocument();
  finishRefresh({ ...page, agents: others });
  await waitFor(() =>
    expect(
      screen.getByText("Showing 26 to 26 of 26 agents"),
    ).toBeInTheDocument(),
  );
});

it("explains disabled monitoring and keeps enrollment gated", async () => {
  api.mockResolvedValue({ ...page, enabled: false, agents: null });
  render(<Agents environments={environments} />);
  expect(
    await screen.findByText("Distributed monitoring unavailable"),
  ).toBeVisible();
  expect(screen.getByText("agents.enabled")).toBeVisible();
  expect(
    screen.getByText(/reverse proxy must also connect to Core over HTTPS/),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Add agent" })).toBeDisabled();
  expect(screen.getByText("No registered agents")).toBeVisible();
  expect(
    screen.queryByRole("navigation", { name: "Agent pagination" }),
  ).not.toBeInTheDocument();
});

it("distinguishes an API failure from a permission denial and supports retry", async () => {
  api.mockRejectedValueOnce(new APIError("Network unavailable", 503));
  api.mockRejectedValueOnce(new APIError("Scope required", 403));
  render(<Agents environments={environments} />);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Agents unavailable",
  );
  fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
  expect(await screen.findByText("Permission required")).toBeVisible();
  expect(screen.queryByText("No registered agents")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Add agent" })).toBeDisabled();
});

it("uses the existing lifecycle endpoint only after confirmation", async () => {
  api.mockImplementation(async (_path, init) =>
    init?.method === "POST"
      ? { updated: true }
      : { ...page, permissions: { manage: true, revoke: true } },
  );
  render(<Agents environments={environments} />);
  const table = within(await screen.findByRole("table", { name: "Agents" }));
  fireEvent.keyDown(
    table.getByRole("button", { name: "Actions for East probe" }),
    { key: "Enter" },
  );
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Disable agent" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "disable agent?" }),
  );
  expect(api.mock.calls.some(([path]) => path.endsWith("/disable"))).toBe(
    false,
  );
  fireEvent.click(dialog.getByRole("button", { name: "Confirm" }));
  await waitFor(() =>
    expect(api).toHaveBeenCalledWith(
      agentsURL + "/a1/disable",
      expect.objectContaining({ method: "POST", body: "{}" }),
    ),
  );
});

it("prefers managed enrollment and sends only the selected public configuration", async () => {
  api.mockImplementation(async (path) => {
    if (path.endsWith("/enrollments"))
      return {
        id: agent.id,
        enrollmentToken: "synthetic-managed-invitation",
        expiresAt: Math.floor(Date.now() / 1000) + 120,
      };
    if (path.endsWith("/a1"))
      return {
        ...agent,
        identityMode: "Managed",
        certificateStatus: "Pending enrollment",
      };
    return {
      ...page,
      certificateModes: ["Legacy", "Managed"],
      enrollmentMinutes: 10,
    };
  });
  render(<Agents environments={environments} />);
  const add = screen.getByRole("button", { name: "Add agent" });
  await waitFor(() => expect(add).toBeEnabled());
  fireEvent.click(add);
  const modal = within(screen.getByRole("dialog"));
  expect(modal.getByLabelText("Certificate management")).toHaveValue("Managed");
  expect(modal.getByLabelText("Expiration (minutes)")).toHaveValue(10);
  fireEvent.change(modal.getByLabelText("Agent name"), {
    target: { value: "East probe" },
  });
  fireEvent.change(modal.getByLabelText("Environment"), {
    target: { value: "fixture" },
  });
  fireEvent.click(modal.getByRole("button", { name: "Generate token" }));
  expect(
    await modal.findByDisplayValue("synthetic-managed-invitation"),
  ).toBeVisible();
  expect(modal.getByText(/alauda-agent join --core.*--managed/)).toBeVisible();
  expect(modal.getByText("Waiting for enrollment")).toBeVisible();
  expect(api).toHaveBeenCalledWith(
    agentsURL + "/enrollments",
    expect.objectContaining({
      method: "POST",
      body: JSON.stringify({
        name: "East probe",
        environmentId: "fixture",
        minutes: 10,
        mode: "Managed",
      }),
    }),
  );
});

it("presents certificate validity independently from connectivity and revocation", async () => {
  const offline = {
    ...agent,
    identityMode: "Managed",
    certificateStatus: "Valid",
    registeredAt: 1700000000,
    connectivity: "Offline",
    enrollment: "Consumed",
  };
  const revoked = {
    ...offline,
    id: "a2",
    name: "Revoked fixture",
    administrativeStatus: "Revoked",
    certificateStatus: "Revoked",
  };
  api.mockImplementation(async (path) => {
    if (path.endsWith("/a1")) return offline;
    if (path.endsWith("/history")) return [];
    return { ...page, agents: [offline, revoked] };
  });
  render(<Agents environments={environments} />);
  const row = within(await screen.findByRole("row", { name: /East probe/ }));
  expect(row.getByText("Offline", { exact: true })).toBeVisible();
  expect(row.getByText("Valid", { exact: true })).toBeVisible();
  const inactive = within(screen.getByRole("row", { name: /Revoked fixture/ }));
  expect(inactive.getByText("Not monitored")).toBeVisible();
  expect(
    inactive.getAllByText("Revoked", { exact: true }).length,
  ).toBeGreaterThan(0);
  fireEvent.click(row.getByRole("button", { name: "East probe" }));
  const drawer = within(
    await screen.findByRole("dialog", { name: "East probe" }),
  );
  expect(await drawer.findByText("Mutual TLS")).toBeVisible();
});

it("quotes every argument and validates the enrollment origin", () => {
  expect(enrollmentOrigin("https://agent.example:9700/")).toBe(
    "https://agent.example:9700",
  );
  for (const url of [
    "http://agent.example",
    "https://agent.example/path",
    "https://user@agent.example",
    "https://agent.example/?token=x",
  ]) {
    expect(enrollmentOrigin(url)).toBeUndefined();
  }
  expect(
    agentJoinCommand({
      core: "https://agent.example",
      token: "fixture",
      mode: "Managed",
      ca: "/opt/a'b.pem",
    }),
  ).toBe(
    `sudo alauda-agent join --core 'https://agent.example' --managed --token 'fixture' --server-ca '/opt/a'"` +
      `'"'b.pem'`,
  );
});

it("waits for an authenticated heartbeat after accepting enrollment", async () => {
  vi.useFakeTimers();
  try {
    api.mockResolvedValueOnce({
      ...agent,
      enrollment: "Consumed",
      connectivity: "Never connected",
    });
    api.mockResolvedValue({
      ...agent,
      enrollment: "Consumed",
      connectivity: "Online",
      lastHeartbeat: 1700000000,
    });
    const clearToken = vi.fn();
    const onConnected = vi.fn();
    render(
      <AgentEnrollment
        id="a1"
        name="Fixture"
        environment="Development"
        mode="Managed"
        advertisedCore="https://core.example"
        requiresCA={false}
        token="fixture-invitation"
        expires={Date.now() / 1000 + 60}
        busy={false}
        clearToken={clearToken}
        onConnected={onConnected}
      />,
    );
    await act(async () => {});
    expect(
      screen.getByText("Waiting for authenticated heartbeat"),
    ).toBeVisible();
    expect(clearToken).toHaveBeenCalled();
    expect(onConnected).not.toHaveBeenCalled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(screen.getByText("Agent connected")).toBeVisible();
    expect(onConnected).toHaveBeenCalledOnce();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(6000);
    });
    expect(api).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
  }
});

it("offers explicit replacement after expiry and clears the original token", () => {
  const regenerate = vi.fn();
  const clearToken = vi.fn();
  render(
    <AgentEnrollment
      id="a1"
      name="Fixture"
      environment="Development"
      mode="Managed"
      advertisedCore="https://core.example"
      requiresCA={false}
      token="expired-fixture-invitation"
      expires={Date.now() / 1000 - 5}
      busy={false}
      clearToken={clearToken}
      onConnected={vi.fn()}
      regenerate={regenerate}
    />,
  );
  expect(clearToken).toHaveBeenCalledOnce();
  expect(screen.getByText("Token expired")).toBeVisible();
  expect(
    screen.queryByDisplayValue("expired-fixture-invitation"),
  ).not.toBeInTheDocument();
  expect(regenerate).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Generate new token" }));
  expect(regenerate).toHaveBeenCalledOnce();
  expect(api).not.toHaveBeenCalled();
});

it("requires acknowledgement before deleting an assigned agent", async () => {
  api.mockResolvedValue({
    ...page,
    agents: [{ ...agent, assignedCheck: "fixture-check" }],
    permissions: { delete: true },
  });
  render(<Agents environments={environments} />);
  fireEvent.keyDown(
    (
      await screen.findAllByRole("button", { name: "Actions for East probe" })
    )[0],
    { key: "Enter" },
  );
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Delete agent" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Delete agent" }),
  );
  const confirm = dialog.getByRole("button", { name: "Delete agent" });
  expect(confirm).toBeDisabled();
  expect(
    dialog.getByText(/wait|remain unavailable until a replacement/),
  ).toBeVisible();
  fireEvent.click(dialog.getByRole("checkbox"));
  fireEvent.click(confirm);
  await waitFor(() =>
    expect(api).toHaveBeenCalledWith(
      agentsURL + "/a1",
      expect.objectContaining({
        method: "DELETE",
        body: JSON.stringify({
          confirmed: true,
          expectedCheck: "fixture-check",
          acknowledgeAssignment: true,
        }),
      }),
    ),
  );
});
