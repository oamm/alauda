import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import path from "node:path";

const fixture = JSON.parse(readFileSync(0, "utf8"));
const origin = new URL(fixture.origin);
if (origin.hostname !== "127.0.0.1" || origin.protocol !== "https:") {
  throw new Error("Browser audit requires a disposable loopback listener");
}
const require = createRequire(path.join(process.env.PLAYWRIGHT_PACKAGE_ROOT || process.cwd(), "package.json"));
const { chromium } = require("playwright");
const browser = await chromium.launch(process.env.PLAYWRIGHT_CHROME_CHANNEL
  ? { channel: process.env.PLAYWRIGHT_CHROME_CHANNEL } : {});
const screens = {
  Dashboard: "/",
  Agents: "/agents",
  Health: "/health/monitors",
  Queue: "/execution-queue",
  Services: "/services",
  Events: "/events",
};
const run = [];

function summarize(requests, started, ended) {
  const report = {};
  for (const row of requests.filter((row) => row.at >= started && row.at < ended)) {
    const item = report[row.route] ||= { starts: 0, response: {}, complete_ms: [] };
    item.starts++;
    if (row.status) item.response[row.status] = (item.response[row.status] || 0) + 1;
    if (row.duration >= 0) item.complete_ms.push(Math.round(row.duration));
  }
  return report;
}

try {
  for (const [name, route] of Object.entries(screens)) {
    const context = await browser.newContext({
      ignoreHTTPSErrors: true,
      extraHTTPHeaders: { Authorization: `Bearer ${fixture.token}` },
    });
    await context.route("**/*", (request) =>
      new URL(request.request().url()).origin === origin.origin ? request.continue() : request.abort());
    const page = await context.newPage();
    if (process.env.ALAUDA_AUDIT_HIDDEN === "1" && (name === "Dashboard" || name === "Queue")) {
      await page.addInitScript(() => {
        let hidden = true;
        Object.defineProperty(document, "hidden", { get: () => hidden });
        Object.defineProperty(document, "visibilityState", { get: () => hidden ? "hidden" : "visible" });
        window.addEventListener("audit-make-visible", () => {
          hidden = false;
          document.dispatchEvent(new Event("visibilitychange"));
        });
      });
    }
    const requests = new Map();
    page.on("request", (request) => {
      const pathname = new URL(request.url()).pathname;
      if (pathname.startsWith("/api/") || pathname.startsWith("/registry.v1.")) {
        requests.set(request, { at: Date.now(), route: `${request.method()} ${pathname}`, duration: -1 });
      }
    });
    page.on("response", (response) => {
      const entry = requests.get(response.request());
      if (entry) entry.status = response.status();
    });
    page.on("requestfinished", (request) => {
      const entry = requests.get(request);
      if (entry) entry.duration = request.timing().responseEnd;
    });
    run.push({ name, route, page, requests });
  }
  const started = Date.now();
  await Promise.all(run.map(({ page, route }) =>
    page.goto(new URL(route, origin).href, { waitUntil: "domcontentloaded" })));
  const navigated = new Map();
  const agents = run.find(({ name }) => name === "Agents");
  await agents.page.waitForTimeout(12_000);
  const servicesButton = agents.page.getByRole("button", { name: "Services", exact: true }).first();
  if (process.env.ALAUDA_AUDIT_HIDDEN === "1" && await servicesButton.isVisible()) {
    await servicesButton.click();
    await agents.page.waitForURL("**/services");
    navigated.set(agents.name, new URL(agents.page.url()).pathname);
  }
  let resumedAt;
  if (process.env.ALAUDA_AUDIT_HIDDEN === "1" && process.env.ALAUDA_AUDIT_RESUME === "1") {
    await agents.page.waitForTimeout(Math.max(1, 32_500 - (Date.now() - started)));
    resumedAt = Date.now();
    await Promise.all(run.filter(({ name }) => name === "Dashboard" || name === "Queue")
      .map(({ page }) => page.evaluate(() => window.dispatchEvent(new Event("audit-make-visible")))));
  }
  await agents.page.waitForTimeout(Math.max(0, 36_000 - (Date.now() - started)));
  const ended = Date.now();
  for (const { name, page, requests } of run) {
    const evidence = {
      screen: name,
      location: new URL(page.url()).pathname,
      title: await page.locator("h1").first().textContent({ timeout: 1_000 }).catch(() => null),
      visibility: await page.evaluate(() => document.visibilityState),
      navigatedTo: navigated.get(name),
      startup: summarize([...requests.values()], started, started + 8_000),
      steady: summarize([...requests.values()], started + 8_000, resumedAt ?? ended),
      ...(resumedAt ? { resumed: summarize([...requests.values()], resumedAt, ended) } : {}),
    };
    console.log("BROWSER", JSON.stringify(evidence));
  }
} finally {
  await browser.close();
}
