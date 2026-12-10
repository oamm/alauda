import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getPublicServiceStatus, restRequest } from "../api";
import { InternalServiceStatus, PublicServiceStatus } from "./ServiceStatus";
import { ServiceStatusWorkspace } from "./ServiceStatusWorkspace";
import {
  PublicStatusSettings,
  StatusAdministration,
} from "./StatusPublication";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  getPublicServiceStatus: vi.fn(),
  restRequest: vi.fn(),
}));

const publicRead = vi.mocked(getPublicServiceStatus);
const authenticatedRead = vi.mocked(restRequest);
const snapshot = {
  title: "Platform status",
  description: "Public view",
  overall: "Unknown",
  updatedAt: "2026-06-04T16:00:00Z",
  days: 7,
  summary: {
    total: 1,
    operational: 0,
    degraded: 0,
    unavailable: 0,
    unknown: 1,
  },
  items: [
    {
      name: "<script>Fixture component</script>",
      status: "Unknown",
      coveredDays: 1,
      checkSuccessRate: 100,
      days: [
        {
          date: "2026-06-03",
          status: "Operational",
          covered: true,
          checkSuccessRate: 100,
        },
        { date: "2026-06-04", status: "Unknown", covered: false },
      ],
    },
  ],
};

beforeEach(() => {
  vi.clearAllMocks();
});

it("renders approved content as text and supports keyboard exploration of unknown history", async () => {
  publicRead.mockResolvedValueOnce(snapshot);
  const { container } = render(<PublicServiceStatus />);
  expect(
    await screen.findByRole("heading", { name: "Platform status" }),
  ).toBeVisible();
  expect(screen.getByText("<script>Fixture component</script>")).toBeVisible();
  expect(container.querySelector("script")).toBeNull();
  expect(screen.getByText("Monitoring status unknown")).toBeVisible();
  expect(screen.getByText("Insufficient evidence")).toBeVisible();
  expect(screen.queryByText("Check success")).not.toBeInTheDocument();
  const history = within(
    screen.getByRole("group", { name: /monitoring history/ }),
  );
  const unknown = history.getByRole("button", {
    name: /UTC, Unknown$/,
  });
  act(() => unknown.focus());
  expect(await screen.findByText(/insufficient to determine availability/)).toBeInTheDocument();
  fireEvent.keyDown(unknown, { key: "ArrowLeft" });
  expect(history.getByRole("button", { name: /Operational/ })).toHaveFocus();
  expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: /view health history/ }),
  ).not.toBeInTheDocument();
  expect(authenticatedRead).not.toHaveBeenCalled();
});

it("removes an old public snapshot when access is revoked", async () => {
  publicRead
    .mockResolvedValueOnce(snapshot)
    .mockRejectedValueOnce(
      Object.assign(new Error("Disabled"), { status: 404 }),
    );
  render(<PublicServiceStatus />);
  await screen.findByRole("heading", { name: "Platform status" });
  fireEvent(document, new Event("visibilitychange"));
  expect(
    await screen.findByText("This status page is unavailable."),
  ).toBeVisible();
  expect(
    screen.queryByText("<script>Fixture component</script>"),
  ).not.toBeInTheDocument();
});

it("sends bounded filters through the existing authenticated client and links to existing history", async () => {
  const onHistory = vi.fn();
  authenticatedRead.mockResolvedValue({
    ...snapshot,
    items: snapshot.items.map((item) => ({
      ...item,
      checkId: "c1",
      serviceId: "s1",
      environmentId: "env1",
      evidenceCheckIds: ["c1", "c2"],
      days: [{ date: "2026-06-04", status: "Unknown", startUtc: "2026-06-04T15:55:00Z", endUtc: "2026-06-04T16:00:00.123456789Z",
        reason: "ExecutionBlocked", recordedResults: 2, outcomes: { blocked: 2 } }],
    })),
  });
  render(
    <InternalServiceStatus
      environment="env1"
      categories={[{ id: "cat1", name: "Platform" }]}
      onHistory={onHistory}
    />,
  );
  await screen.findByText("Monitoring status unknown");
  fireEvent.click(screen.getByRole("button", { name: /View health history/ }));
  expect(onHistory).toHaveBeenCalledWith("s1", "c1", "env1");
  fireEvent.click(screen.getByRole("button", { name: /UTC, Unknown$/ }));
  expect(await screen.findByText(/were blocked before/)).toBeInTheDocument();
  // Chromium tests real visibility and positioning. JSDOM supplies no anchor geometry.
  fireEvent.click(await screen.findByText("View matching results", { selector: "button" }));
  expect(onHistory).toHaveBeenCalledWith("s1", "", "env1", {
    from: "2026-06-04T15:55:00Z", to: "2026-06-04T16:00:00.123456789Z", checks: ["c1", "c2"],
  });
  fireEvent.change(screen.getByLabelText("Category"), {
    target: { value: "cat1" },
  });
  fireEvent.change(screen.getByLabelText("History"), {
    target: { value: "90d" },
  });
  await waitFor(() =>
    expect(authenticatedRead).toHaveBeenCalledWith(
      expect.stringContaining("range=90d&environmentId=env1&categoryId=cat1"),
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    ),
  );
});

it("opens saved Public preview independently of configuration and preserves unsaved edits", async () => {
  window.history.replaceState({}, "", "/service-status");
  authenticatedRead.mockImplementation(async (path) => {
    if (path.endsWith("/catalog")) return { items: [] };
    if (path.endsWith("/preview"))
      return { ...snapshot, title: "Saved public page" };
    if (path === "/api/v1/settings/service-status")
      return {
        enabled: false,
        title: "Saved public page",
        description: "",
        days: 0,
        range: "24h",
        groups: [],
        publishedEnvironments: [],
        revision: 1,
      };
    return snapshot;
  });
  render(
    <StatusAdministration.Provider value>
      <ServiceStatusWorkspace
        admin
        environment=""
        categories={[]}
        onHistory={() => {}}
        onService={() => {}}
        theme={{ dark: false, toggle: () => {} }}
      />
    </StatusAdministration.Provider>,
  );
  fireEvent.click(screen.getByRole("tab", { name: "Configuration" }));
  const title = await screen.findByRole("textbox", {
    name: "Public page title",
  });
  fireEvent.change(title, { target: { value: "Unsaved public page" } });
  fireEvent.click(screen.getByRole("tab", { name: "Public preview" }));
  expect(
    await screen.findByRole("heading", { name: "Saved public page" }),
  ).toBeVisible();
  expect(
    screen.queryByRole("heading", { name: "Unsaved public page" }),
  ).toBeNull();
  expect(window.location.pathname).toBe("/service-status/public-preview");
  expect(publicRead).not.toHaveBeenCalled();
  expect(
    authenticatedRead.mock.calls.every(([, init]) => init?.method !== "PUT"),
  ).toBe(true);
  fireEvent.click(screen.getByRole("tab", { name: "Configuration" }));
  expect(
    screen.getByRole("textbox", { name: "Public page title" }),
  ).toHaveValue("Unsaved public page");
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(
    screen.getByRole("textbox", { name: "Public page title" }),
  ).toHaveValue("Saved public page");
  window.history.replaceState({}, "", "/");
});

afterEach(() => vi.unstubAllGlobals());

it("previews unsaved composition through the authenticated sanitized endpoint and saves atomically", async () => {
  const configured = {
    enabled: true,
    title: snapshot.title,
    description: snapshot.description,
    days: 7,
    groupByCategory: true,
    revision: 3,
    groups: [],
    publishedEnvironments: [],
  };
  authenticatedRead.mockImplementation(async (path, request) => {
    if (path.endsWith("/catalog")) return { items: [] };
    if (path.endsWith("/preview")) return { ...snapshot, title: "Draft title" };
    if (request?.method === "PUT")
      return { ...JSON.parse(String(request.body)), revision: 4 };
    return configured;
  });
  render(
    <StatusAdministration.Provider value={true}>
      <PublicStatusSettings />
    </StatusAdministration.Provider>,
  );
  const title = await screen.findByRole("textbox", {
    name: "Public page title",
  });
  expect(
    screen.getByRole("button", { name: "Save configuration" }),
  ).toBeDisabled();
  fireEvent.change(title, { target: { value: "Draft title" } });
  fireEvent.click(screen.getByRole("button", { name: "Preview draft" }));
  const dialog = await screen.findByRole("dialog", {
    name: "Public preview · Draft",
  });
  expect(
    await within(dialog).findByRole("heading", { name: "Draft title" }),
  ).toBeVisible();
  expect(authenticatedRead).toHaveBeenCalledWith(
    "/api/v1/settings/service-status/preview",
    expect.objectContaining({
      method: "POST",
      body: expect.stringContaining('"title":"Draft title"'),
    }),
  );
  expect(publicRead).not.toHaveBeenCalled();
  expect(
    authenticatedRead.mock.calls.some(([, init]) => init?.method === "PUT"),
  ).toBe(false);
  fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
  fireEvent.click(
    screen.getByRole("switch", { name: "Enable public status page" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Save configuration" }));
  await screen.findByText("Status page configuration saved.");
  const update = authenticatedRead.mock.calls.find(
    ([, init]) => init?.method === "PUT",
  );
  expect(JSON.parse(String(update?.[1]?.body))).toMatchObject({
    ...configured,
    enabled: false,
    title: "Draft title",
  });
});

it("does not request publication settings without administrative access", () => {
  const { container } = render(<PublicStatusSettings />);
  expect(container).toBeEmptyDOMElement();
  expect(authenticatedRead).not.toHaveBeenCalled();
});
