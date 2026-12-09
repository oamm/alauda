// Build web/dist first, then supply the local Playwright package root.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { mkdir, readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(
  path.join(process.env.PLAYWRIGHT_PACKAGE_ROOT || root, "package.json"),
);
const { chromium } = require("playwright");
const dist = path.join(root, "web", "dist");
const output = path.join(
  root,
  ".artifacts",
  "service-status-review",
  "screenshots",
);
await mkdir(output, { recursive: true });
const mime = {
  ".html": "text/html",
  ".css": "text/css",
  ".js": "application/javascript",
  ".svg": "image/svg+xml",
};
const server = createServer(async (request, response) => {
  const pathname = new URL(request.url, "http://127.0.0.1").pathname;
  const file = path.resolve(
    dist,
    pathname.startsWith("/assets/") ? "." + pathname : "index.html",
  );
  if (!file.startsWith(dist + path.sep)) return response.writeHead(404).end();
  try {
    const body = await readFile(file);
    response
      .writeHead(200, {
        "Content-Type": mime[path.extname(file)] || "application/octet-stream",
      })
      .end(body);
  } catch {
    response.writeHead(404).end();
  }
});
await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const url = "http://127.0.0.1:" + server.address().port;
const env = [
  { id: "dev", key: "dev", name: "Development", enabled: true },
  { id: "staging", key: "staging", name: "Staging", enabled: true },
];
const services = [
  { id: "redis", name: "Redis", displayName: "Redis" },
  { id: "pg", name: "PostgreSQL", displayName: "PostgreSQL" },
  { id: "payments", name: "Payments API", displayName: "Payments API" },
];
const user = {
  id: "fixture-admin",
  username: "admin",
  displayName: "Fixture administrator",
  role: "Administrator",
  enabled: true,
};
const catalog = services.map((service, index) => ({
  id: "check-" + index,
  name: service.name + " readiness",
  serviceId: service.id,
  serviceName: service.name,
  environmentId: index < 2 ? "dev" : "staging",
  environmentName: index < 2 ? "Development" : "Staging",
  categoryId: "core",
  category: "Core infrastructure",
  publicApproved: index === 0,
}));
const initialSettings = {
  enabled: false,
  title: "Platform Service Status",
  description: "Real-time availability of our services.",
  days: 0,
  range: "24h",
  revision: 5,
  publishedEnvironments: [{ id: "dev", label: "dev" }],
  groups: [
    {
      id: "core",
      name: "Core infrastructure",
      components: catalog.slice(0, 2).map((check, index) => ({
        id: "display-" + index,
        serviceId: check.serviceId,
        environmentId: check.environmentId,
        displayName: check.serviceName,
        checkIds: [check.id],
        visibility: index === 0 ? "public" : "internal",
      })),
    },
  ],
};
const ranges = {
  "1h": [12, 5],
  "6h": [24, 15],
  "24h": [24, 60],
  "7d": [28, 360],
  "30d": [30, 1440],
  "90d": [90, 1440],
};
const iso = (at) => new Date(at).toISOString();
const now = Date.parse("2026-12-08T19:45:25Z");
function snapshot(range, publicView, settings) {
  const [segments, step] = ranges[range];
  const width = step * 60_000;
  const start = Math.floor(now / width) * width - (segments - 1) * width;
  const items = catalog.slice(0, publicView ? 1 : 2).map((check, index) => {
    const days = Array.from({ length: segments }, (_, i) => {
      const at = start + i * width;
      const status =
        i === 0 || i === 4
          ? "No data"
          : i % 8 === 5
            ? "Degraded"
            : i % 9 === 2 || index === 1
              ? "Unknown"
              : "Operational";
      return {
        date: iso(at).slice(0, 10),
        startUtc: iso(at),
        endUtc: iso(Math.min(at + width, now)),
        status,
        successfulChecks:
          status === "Operational" ? 22 : status === "Degraded" ? 17 : 0,
        failedChecks: status === "Degraded" ? 1 : 0,
        unknownResults: status === "Unknown" ? 5 : 0,
        ...(status === "Operational" || status === "Degraded"
          ? { checkSuccessRate: status === "Operational" ? 100 : 94.4 }
          : {}),
      };
    });
    const successful = days.reduce((sum, day) => sum + day.successfulChecks, 0);
    const conclusiveResults = days.reduce(
      (sum, day) => sum + day.successfulChecks + day.failedChecks,
      0,
    );
    const recordedResults = days.reduce(
      (sum, day) =>
        sum + day.successfulChecks + day.failedChecks + day.unknownResults,
      0,
    );
    return {
      name: check.serviceName,
      description: publicView ? "dev" : check.environmentName,
      category: "Core infrastructure",
      status: index === 0 ? "Operational" : "Unknown",
      days,
      checkSuccessRate: (100 * successful) / conclusiveResults,
      conclusiveRate: (100 * conclusiveResults) / recordedResults,
      conclusiveResults,
      recordedResults,
      lastCompletedCheckUtc: iso(now - (index === 0 ? 24 : 48) * 1000),
      ...(publicView
        ? {}
        : {
            checkId: check.id,
            serviceId: check.serviceId,
            environmentId: check.environmentId,
          }),
    };
  });
  return {
    title: publicView ? settings.title : "Service Status",
    description: publicView ? settings.description : "",
    range,
    days: 0,
    updatedAt: iso(now),
    overall: publicView ? "Operational" : "Unknown",
    items,
    summary: {
      total: items.length,
      operational: 1,
      degraded: 0,
      unavailable: 0,
      unknown: publicView ? 0 : 1,
    },
  };
}
let browser;
try {
  browser = await chromium.launch(
    process.env.PLAYWRIGHT_EXECUTABLE_PATH
      ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH }
      : {},
  );
  for (const scenario of [
    { width: 1440, height: 900, theme: "light" },
    { width: 1440, height: 900, theme: "dark" },
    { width: 390, height: 844, theme: "light" },
    { width: 390, height: 844, theme: "dark" },
  ]) {
    const { width, height, theme } = scenario;
    const label = width + "x" + height + "-" + theme;
    const page = await browser.newPage({
      viewport: { width, height },
      reducedMotion: "reduce",
      hasTouch: width < 600,
    });
    page.setDefaultTimeout(7000);
    const errors = [];
    const requests = [];
    let settings = structuredClone(initialSettings);
    let anonymous = false;
    page.on("pageerror", (error) => errors.push(error.message));
    await page.addInitScript(
      (selected) => localStorage.setItem("alauda.theme", selected),
      theme,
    );
    await page.route("**/*", async (route) => {
      const requestURL = new URL(route.request().url());
      const pathname = requestURL.pathname;
      if (requestURL.origin !== url) return route.abort();
      if (
        !pathname.startsWith("/api/") &&
        !pathname.startsWith("/registry.v1.")
      )
        return route.continue();
      requests.push([route.request().method(), pathname]);
      const range = requestURL.searchParams.get("range") || settings.range;
      let json;
      if (pathname === "/api/v1/public/service-status") {
        assert.equal(route.request().headers().authorization, undefined);
        return anonymous
          ? route.fulfill({ json: snapshot(range, true, settings) })
          : route.fulfill({ status: 404, json: { message: "Unavailable" } });
      }
      if (pathname === "/api/v1/health/service-status")
        json = snapshot(range, false, settings);
      else if (pathname === "/api/v1/settings/service-status/preview")
        json = snapshot(range, true, settings);
      else if (pathname === "/api/v1/settings/service-status/catalog")
        json = { items: catalog };
      else if (pathname === "/api/v1/settings/service-status") {
        if (route.request().method() === "PUT")
          settings = {
            ...route.request().postDataJSON(),
            revision: settings.revision + 1,
          };
        json = settings;
      } else if (pathname === "/api/v1/auth/me")
        json = {
          user,
          scopes: ["admin", "read", "write"],
          mustChangePassword: false,
        };
      else if (pathname === "/api/v1/environments")
        json = { environments: env, nextPageToken: "" };
      else if (pathname === "/api/v1/services")
        json = { services, nextPageToken: "" };
      else if (pathname === "/api/v1/service-categories")
        json = { categories: [{ id: "core", name: "Core infrastructure" }] };
      else if (pathname === "/api/v1/health/status")
        json = { services: {}, instances: {}, monitored: {} };
      else json = { items: [], nextPageToken: "" };
      return route.fulfill({ json });
    });
    const capture = (view) =>
      page.screenshot({
        path: path.join(output, view + "-" + label + ".png"),
        animations: "disabled",
      });
    const timeline = () =>
      page.getByRole("group", { name: "Redis monitoring history" });
    const geometry = async () => {
      assert.equal(
        await page.evaluate(() => document.documentElement.dataset.theme),
        theme,
      );
      assert(
        await page.evaluate(
          () =>
            document.documentElement.scrollWidth <=
            document.documentElement.clientWidth + 1,
        ),
      );
    };

    await page.goto(url + "/service-status");
    await page.getByRole("tab", { name: "Overview", exact: true }).waitFor();
    await timeline().waitFor();
    await page
      .getByText("Monitoring status partially unknown", { exact: true })
      .waitFor();
    assert.equal(await timeline().getByRole("button").count(), 24);
    await geometry();
    await capture("overview");
    await page.getByLabel("History", { exact: true }).selectOption("1h");
    await page.waitForFunction(
      () =>
        document.querySelector(".service-status-history")?.children.length ===
        12,
    );
    const gap = timeline()
      .getByRole("button", { name: /UTC, No data$/ })
      .first();
    await gap.focus();
    await page.getByRole("dialog", { name: "Interval evidence" }).waitFor();
    await page.getByText("No recorded evidence in this interval.").waitFor();
    if (width === 1440) await capture("interval-no-data");
    await page.keyboard.press("ArrowRight");
    assert(
      await timeline()
        .getByRole("button")
        .nth(1)
        .evaluate((element) => element === document.activeElement),
    );
    await page.keyboard.press("Escape");
    await page
      .getByRole("dialog", { name: "Interval evidence" })
      .waitFor({ state: "hidden" });
    await page.getByLabel("History", { exact: true }).selectOption("90d");
    await page.waitForFunction(
      () =>
        document.querySelector(".service-status-history")?.children.length ===
        90,
    );
    if (width < 600) {
      await page.getByLabel("Inspect interval for Redis").selectOption("0");
      await page.getByRole("dialog", { name: "Interval evidence" }).waitFor();
      await page.keyboard.press("Escape");
    }
    if (width === 1440) {
      await page
        .getByRole("button", { name: "Full screen", exact: true })
        .click();
      await page.waitForFunction(() =>
        document.fullscreenElement?.classList.contains(
          "internal-service-status",
        ),
      );
      await page
        .getByRole("button", { name: "Exit full screen", exact: true })
        .click();
      await page.waitForFunction(() => document.fullscreenElement === null);
    }

    await page.getByRole("tab", { name: "Configuration", exact: true }).click();
    await page.waitForURL("**/service-status/configuration");
    await page.getByRole("heading", { name: "Component visibility" }).waitFor();
    await page.getByRole("button", { name: "Save configuration" }).waitFor();
    assert.equal(
      await page
        .getByRole("checkbox", { name: "Publish Payments API in Staging" })
        .isEnabled(),
      false,
    );
    await geometry();
    await capture("configuration");
    await page
      .getByRole("heading", { name: "Page composition" })
      .scrollIntoViewIfNeeded();
    await capture("configuration-composition");
    await page
      .getByRole("textbox", { name: "Public page title" })
      .fill("Unsaved title");
    await page.getByRole("button", { name: "Preview saved page" }).click();
    await page.waitForURL("**/service-status/public-preview");
    await page.getByRole("heading", { name: settings.title }).waitFor();
    assert.equal(
      await page
        .locator(".public-service-status")
        .getByText("PostgreSQL", { exact: true })
        .count(),
      0,
    );
    assert.equal(
      requests.some(([method]) => method === "PUT"),
      false,
    );
    assert.equal(
      requests.some(
        ([, pathname]) => pathname === "/api/v1/public/service-status",
      ),
      false,
    );
    await geometry();
    await capture("public-preview");
    await page.getByRole("tab", { name: "Configuration", exact: true }).click();
    assert.equal(
      await page
        .getByRole("textbox", { name: "Public page title" })
        .inputValue(),
      "Unsaved title",
    );
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    assert.equal(
      await page
        .getByRole("textbox", { name: "Public page title" })
        .inputValue(),
      settings.title,
    );

    anonymous = true;
    await page.goto(url + "/status");
    await page.getByRole("heading", { name: settings.title }).waitFor();
    assert.equal(await page.getByRole("navigation").count(), 0);
    assert.equal(await timeline().getByRole("button").count(), 24);
    await geometry();
    await capture("public");
    anonymous = false;
    await page.evaluate(() =>
      document.dispatchEvent(new Event("visibilitychange")),
    );
    await page.getByText("This status page is unavailable.").waitFor();
    assert.equal(await page.getByText("Redis", { exact: true }).count(), 0);
    assert.deepEqual(errors, []);
    console.log(
      "PASS " +
        label +
        " overview, history, configuration, preview, and public presentation",
    );
    await page.close();
  }
} finally {
  await browser?.close();
  await new Promise((resolve) => server.close(resolve));
}
