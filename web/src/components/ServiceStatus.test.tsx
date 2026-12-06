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

it("previews the saved page and preserves settings when disabling public access", async () => {
  const configured = {
    enabled: true,
    title: snapshot.title,
    description: snapshot.description,
    days: 7,
    groupByCategory: true,
    revision: 3,
  };
  authenticatedRead.mockImplementation(async (path, request) => {
    if (path.endsWith("/preview")) return snapshot;
    if (request?.method === "PUT")
      return { ...JSON.parse(String(request.body)), revision: 4 };
    return configured;
  });
  const copy = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: copy } });
  render(
    <StatusAdministration.Provider value={true}>
      <PublicStatusSettings />
    </StatusAdministration.Provider>,
  );

  const access = await screen.findByRole("region", { name: "Public access" });
  const publicURL = new URL("/status", window.location.origin).href;
  expect(
    within(access).getByRole("textbox", { name: "Public status URL" }),
  ).toHaveValue(publicURL);
  expect(
    within(access).getByRole("link", { name: "Open public page" }),
  ).toHaveAttribute("href", publicURL);
  fireEvent.click(within(access).getByRole("button", { name: "Copy link" }));
  await screen.findByText("Public status link copied.");
  expect(copy).toHaveBeenCalledWith(publicURL);

  const appearance = screen.getByRole("region", { name: "Page appearance" });
  const title = within(appearance).getByRole("textbox", {
    name: "Public page title",
  });
  const description = within(appearance).getByRole("textbox", {
    name: "Public page description",
  });
  expect(description.tagName).toBe("TEXTAREA");
  expect(
    screen.getByRole("region", { name: "History & organization" }),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  fireEvent.change(title, { target: { value: "Draft title" } });
  fireEvent.click(screen.getByRole("button", { name: "Preview saved page" }));
  const dialog = await screen.findByRole("dialog", {
    name: "Public status preview",
  });
  expect(
    await within(dialog).findByRole("heading", { name: snapshot.title }),
  ).toBeVisible();
  expect(
    within(dialog).queryByRole("heading", { name: "Draft title" }),
  ).not.toBeInTheDocument();
  expect(
    authenticatedRead.mock.calls.some(([, init]) => init?.method === "PUT"),
  ).toBe(false);
  expect(publicRead).not.toHaveBeenCalled();
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Close" }),
  );
  expect(title).toHaveValue("Draft title");
  fireEvent.change(title, { target: { value: snapshot.title } });
  fireEvent.change(description, {
    target: { value: "First line\nSecond line" },
  });
  fireEvent.click(
    within(access).getByRole("switch", { name: "Enable public status page" }),
  );
  expect(
    within(access).getByRole("link", { name: "Open public page" }),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  await screen.findByText("Public status settings saved.");
  const update = authenticatedRead.mock.calls.find(
    ([, init]) => init?.method === "PUT",
  );
  expect(JSON.parse(String(update?.[1]?.body))).toEqual({
    ...configured,
    enabled: false,
    description: "First line Second line",
  });
  expect(
    within(access).queryByRole("link", { name: "Open public page" }),
  ).not.toBeInTheDocument();
  fireEvent.click(
    within(access).getByRole("button", { name: "Preview public page" }),
  );
  expect(
    await screen.findByRole("heading", { name: snapshot.title }),
  ).toBeVisible();
});

it("does not request publication settings without administrative access", () => {
  const { container } = render(<PublicStatusSettings />);
  expect(container).toBeEmptyDOMElement();
  expect(authenticatedRead).not.toHaveBeenCalled();
});
