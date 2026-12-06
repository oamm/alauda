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
  expect(web.getByText(webBuild.version)).toBeVisible();
  expect(core.getByText("abc1234")).toBeVisible();
  expect(core.getByText("Clean")).toBeVisible();
  expect(core.getByTitle("2026-12-05T12:00:00Z")).toHaveTextContent("UTC");
  expect(screen.getByText("Build: abc1234")).toBeVisible();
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
    screen.getByText(
      webBuild.version === "dev" ? "Web dev" : `Web v${webBuild.version}`,
    ),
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
