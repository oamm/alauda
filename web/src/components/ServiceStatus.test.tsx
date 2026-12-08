import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getPublicServiceStatus, restRequest } from "../api";
import { InternalServiceStatus, PublicServiceStatus } from "./ServiceStatus";
import {
  HealthStatusVisibility,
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
  expect(screen.getByText("100% check success rate")).toBeVisible();
  const history = within(
    screen.getByRole("group", { name: /daily monitoring history/ }),
  );
  const unknown = history.getByRole("button", {
    name: /UTC, Unknown$/,
  });
  unknown.focus();
  expect(screen.getByText("No conclusive evidence")).toBeVisible();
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
  fireEvent.change(screen.getByLabelText("Category"), {
    target: { value: "cat1" },
  });
  fireEvent.change(screen.getByLabelText("History"), {
    target: { value: "90" },
  });
  await waitFor(() =>
    expect(authenticatedRead).toHaveBeenCalledWith(
      expect.stringContaining("days=90&environmentId=env1&categoryId=cat1"),
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    ),
  );
});

it("requires a public name and saves publication independently of check execution settings", async () => {
  authenticatedRead.mockResolvedValue({
    visibility: "hidden",
    displayName: "",
    description: "",
    publicCategory: "",
    affectsOverallStatus: true,
    revision: 0,
    checkRevision: "r1",
  });
  render(
    <StatusAdministration.Provider value>
      <HealthStatusVisibility
        checkId="check1"
        name="private-check"
        locked={false}
      />
    </StatusAdministration.Provider>,
  );
  fireEvent.change(await screen.findByLabelText("Visibility"), {
    target: { value: "public" },
  });
  expect(screen.getByText("Anonymous publication")).toBeVisible();
  const button = screen.getByRole("button", { name: "Save status visibility" });
  expect(button).toBeDisabled();
  fireEvent.change(screen.getByLabelText("Public display name"), {
    target: { value: "Customer status" },
  });
  fireEvent.click(button);
  await waitFor(() =>
    expect(authenticatedRead).toHaveBeenCalledWith(
      "/api/v1/settings/service-status/checks/check1",
      expect.objectContaining({
        method: "PUT",
        body: expect.stringContaining('"displayName":"Customer status"'),
      }),
    ),
  );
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
  expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  fireEvent.change(title, { target: { value: "Draft title" } });
  fireEvent.click(screen.getByRole("button", { name: "Public preview" }));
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
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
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
