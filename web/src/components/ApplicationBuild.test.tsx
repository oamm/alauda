import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import {
  ApplicationBuildProvider,
  ApplicationInformation,
  SidebarApplicationBuild,
  describeBuild,
  webBuild,
} from "./ApplicationBuild";

afterEach(() => vi.unstubAllGlobals());

function renderBuild() {
  render(
    <ApplicationBuildProvider>
      <SidebarApplicationBuild />
      <ApplicationInformation />
    </ApplicationBuildProvider>,
  );
}

it("renders independent Core and Web builds and copies only build metadata", async () => {
  const fetchVersion = vi.fn().mockResolvedValue(
    Response.json({
      application: "Alauda",
      version: "0.6.1-rc.1",
      channel: "prerelease",
      commit: "abc1234",
      modified: false,
      buildDate: "2026-12-05T12:00:00Z",
      password: "secret-canary",
      hostname: "internal-canary",
    }),
  );
  vi.stubGlobal("fetch", fetchVersion);
  const copy = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: copy } });
  renderBuild();
  const details = within(
    screen.getByRole("region", { name: "Application information" }),
  );
  const core = within(
    details.getByRole("region", { name: "Core build information" }),
  );
  const web = within(
    details.getByRole("region", { name: "Web build information" }),
  );
  expect(await core.findByText("0.6.1-rc.1")).toBeVisible();
  expect(web.getByText(describeBuild(webBuild).technical)).toBeVisible();
  expect(core.getByText("abc1234")).toBeVisible();
  expect(core.getByText("Clean")).toBeVisible();
  expect(core.getByTitle("2026-12-05T12:00:00Z")).toHaveTextContent("UTC");
  expect(screen.getByText("Build abc1234")).toBeVisible();
  fireEvent.click(
    details.getByRole("button", { name: "Copy build information" }),
  );
  await details.findByText("Build information copied.");
  expect(fetchVersion).toHaveBeenCalledTimes(1);
  const text = copy.mock.calls[0][0];
  expect(text).toContain("Core build: abc1234");
  expect(text).toContain("Core build date: 2026-12-05T12:00:00Z");
  expect(text).toContain("Release channel: Prerelease");
  expect(text).toContain(`Web version: ${webBuild.version}`);
  expect(text).not.toMatch(/secret-canary|internal-canary/);
});

it("falls back to the web build when Core is unavailable", async () => {
  vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("offline")));
  renderBuild();
  expect(
    await screen.findByText("Core version information is unavailable."),
  ).toBeVisible();
  expect(
    screen.getAllByText(
      describeBuild(webBuild).product
        ? `v${describeBuild(webBuild).product}`
        : "Version unavailable",
    )[0],
  ).toBeVisible();
  expect(
    screen.queryByText("Core build", { exact: true }),
  ).not.toBeInTheDocument();
});

it("uses a stable version without a status badge", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(
      Response.json({
        version: "0.6.1",
        channel: "stable",
      }),
    ),
  );
  renderBuild();
  const sidebar = within(
    screen.getByLabelText("Application version", { exact: true }),
  );
  await waitFor(() => expect(sidebar.getByText("v0.6.1")).toBeVisible());
  expect(sidebar.queryByText("DEV")).not.toBeInTheDocument();
  expect(sidebar.queryByText("Prerelease")).not.toBeInTheDocument();
});

it.each([
  ["0.11.1", "release", "v0.11.1", undefined],
  ["0.11.1+local.20261207.network-dialog", undefined, "v0.11.1", "LOCAL"],
  ["0.11.1-dev+9e6d2fe", undefined, "v0.11.1", "DEV"],
  ["0.12.0-alpha.1", "alpha", "v0.12.0-alpha.1", "ALPHA"],
  ["0.12.0-beta.1", "beta", "v0.12.0-beta.1", "BETA"],
  ["0.12.0-rc.1", "rc", "v0.12.0-rc.1", "RC"],
])(
  "renders compact %s with full metadata in the popover",
  async (version, buildType, short, badge) => {
    const branch = "feature/" + "very-long-branch-".repeat(35);
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        Response.json({
          version,
          buildType,
          channel: "stable",
          commit: "9e6d2fe",
          branch,
        }),
      ),
    );
    const copy = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", {
      ...navigator,
      clipboard: { writeText: copy },
    });
    render(
      <ApplicationBuildProvider>
        <SidebarApplicationBuild />
      </ApplicationBuildProvider>,
    );
    expect(await screen.findByText(short)).toBeVisible();
    const sidebar = screen.getByLabelText("Application version", {
      exact: true,
    });
    if (badge) expect(within(sidebar).getByText(badge)).toBeVisible();
    expect(sidebar).not.toHaveTextContent("network-dialog");
    fireEvent.click(
      screen.getByRole("button", { name: "View build information" }),
    );
    const popover = await screen.findByRole("dialog", {
      name: "Build information",
    });
    expect(within(popover).getByText("v" + version)).toBeVisible();
    expect(within(popover).getByText(branch)).toBeVisible();
    expect(within(popover).queryByText("Build date")).toBeNull();
    fireEvent.click(
      within(popover).getByRole("button", { name: "Copy build information" }),
    );
    await waitFor(() => expect(copy).toHaveBeenCalledOnce());
    expect(copy.mock.calls[0][0]).toContain("Full version: v" + version);
    expect(copy.mock.calls[0][0]).toContain("Branch: " + branch);
  },
);

it("does not call a modified release official and omits missing commit and date", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(
      Response.json({
        version: "0.11.1",
        buildType: "release",
        modified: true,
      }),
    ),
  );
  render(
    <ApplicationBuildProvider>
      <SidebarApplicationBuild />
    </ApplicationBuildProvider>,
  );
  expect(await screen.findByText("LOCAL")).toBeVisible();
  expect(screen.queryByText(/^Build /)).toBeNull();
  fireEvent.click(
    screen.getByRole("button", { name: "View build information" }),
  );
  const popover = await screen.findByRole("dialog", {
    name: "Build information",
  });
  expect(within(popover).queryByText("Commit")).toBeNull();
  expect(within(popover).queryByText("Build date")).toBeNull();
  expect(within(popover).getByText("Modified")).toBeVisible();
});

it("keeps legacy v-prefixed identifiers readable without duplicating the prefix", () => {
  const view = describeBuild({
    version: "v0.11.1+local.20261207.network-dialog",
    channel: "stable",
  });
  expect(view.product).toBe("0.11.1");
  expect(view.technical).toBe("v0.11.1+local.20261207.network-dialog");
  expect(view.badge).toBe("LOCAL");
  expect(view.channel).toBe("Stable base");
});
