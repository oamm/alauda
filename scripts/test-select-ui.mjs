// Run after building the UI. Set PLAYWRIGHT_PACKAGE_ROOT to an installed Playwright package root.
// Run --before with a pre-fix build to capture the native picker and its wheel events.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { mkdir, readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("..", import.meta.url));
const require = createRequire(
  path.join(process.env.PLAYWRIGHT_PACKAGE_ROOT || root, "package.json"),
);
const { chromium } = require("playwright");
const dist = path.join(root, "web/dist");
const output = path.join(root, ".artifacts/select-ux");
const before = process.argv.includes("--before");
const small = process.argv.includes("--small");
const viewportSuffix = small ? "-small" : "";
const mime = {
  ".html": "text/html",
  ".js": "application/javascript",
  ".css": "text/css",
  ".svg": "image/svg+xml",
};
await mkdir(output, { recursive: true });
const server = createServer(async (request, response) => {
  const route = new URL(request.url, "http://127.0.0.1").pathname;
  const file = path.resolve(
    dist,
    route.startsWith("/assets/") ? "." + route : "index.html",
  );
  if (!file.startsWith(dist + path.sep)) return response.writeHead(404).end();
  try {
    const body = await readFile(file);
    response
      .writeHead(200, {
        "Content-Type": mime[path.extname(file)] ?? "application/octet-stream",
      })
      .end(body);
  } catch {
    response.writeHead(404).end();
  }
});
await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const origin = `http://127.0.0.1:${server.address().port}`;
const groups = {
  Applications: [
    ["http", "HTTP", "REST API (HTTP)"],
    ["https", "HTTPS", "REST API (HTTPS)"],
    ["grpc", "GRPC", "gRPC service"],
  ],
  Databases: [
    ["redis", "REDIS", "Redis"],
    ["postgres", "POSTGRES", "PostgreSQL"],
    ["sql-server", "SQL_SERVER", "SQL Server"],
    ["mysql", "MYSQL", "MySQL / MariaDB"],
    ["mongodb", "MONGODB", "MongoDB"],
  ],
  Messaging: [
    ["rabbitmq", "RABBITMQ", "RabbitMQ"],
    ["kafka", "KAFKA", "Kafka"],
  ],
  Infrastructure: [
    ["tcp", "TCP", "TCP connection"],
    ["tls", "TLS", "TLS handshake"],
    ["dns", "DNS", "DNS resolution"],
  ],
  "Fixture checks": Array.from({ length: 24 }, (_, i) => [
    `test-${i}`,
    `FIXTURE_${i}`,
    `Fixture protocol ${i + 1}`,
  ]),
};
const providers = Object.entries(groups).flatMap(([category, entries]) =>
  entries.map(([id, type, name]) => ({
    id,
    type: `HEALTH_CHECK_TYPE_${type}`,
    name,
    category,
    defaultOperation: id === "http" ? "http-request" : undefined,
    ...(id === "postgres" ? {
      defaultOperation: "postgres-connect",
      defaultPort: 5432,
      operations: ["postgres-connect", "postgres-readiness"],
      operationDetails: [
        {id: "postgres-connect", name: "PostgreSQL connection", category: "Protocol", description: "Checks the handshake."},
        {id: "postgres-readiness", name: "Built-in readiness query", category: "Readiness",
          description: "Checks a fixed readiness query.", authentication: ["PostgresSelectOne"], authenticationRequired: true},
      ],
    } : {}),
    ...(id === "http" ? {
      operations: ["http-request", "opensearch-cluster-health"],
      operationDetails: [{id: "opensearch-cluster-health", name: "OpenSearch cluster health", category: "Readiness",
        description: "Checks cluster health", path: "/_cluster/health", httpPort: 9200,
        parameter: {key: "acceptedClusterHealth", label: "Accepted cluster health", options: ["green", "yellow"], default: "green"}}],
    } : {}),
    verificationLevel: "Functional",
    suggestedName: `${id}-ready`,
    intervalSeconds: 30,
    timeoutSeconds: 5,
    failureThreshold: 3,
    recoveryThreshold: 2,
    fields:
      id === "http"
        ? [
            { key: "path", default: "/ready" },
            { key: "expectedStatus", default: "200" },
          ]
        : [],
  })),
);
const environment = {
  id: "dev",
  key: "dev",
  name: "Development",
  enabled: true,
};
const agentEnvironments = [
  environment,
  ...Array.from({ length: 32 }, (_, i) => ({
    id: `agent-env-${i}`,
    key: `agent-env-${i}`,
    name: `Agent environment ${i + 1}`,
    enabled: true,
  })),
];
const secretFixtures = Array.from({length: 24}, (_, index) => ({
  id: `secret-${index}`,
  name: index === 21 ? "monitor-password" : `fixture-secret-${index}`,
  source: index < 16 ? "Local" : "External",
  providerName: index < 16 ? undefined : "Infisical",
  secretPath: index < 16 ? undefined : "/monitor",
  secretName: index < 16 ? undefined : `KEY_${index}`,
  environmentIds: index < 16 ? undefined : ["dev", "agent-env-0"],
  revision: 3, enabled: true, reusable: true,
}));
const restrictedAgent = {
  id: "fixture-agent", name: "Fixture Agent", environmentId: "dev", environmentIds: ["dev"],
  administrativeStatus: "Enabled", enrollment: "Consumed", connectivity: "Online", readiness: "Restricted",
  readinessReason: "LocalExecutionDisabled", identityMode: "Legacy", lastHeartbeat: Math.floor(Date.now() / 1000),
  registeredAt: Math.floor(Date.now() / 1000) - 60, hostname: "fixture-worker", architecture: "amd64", version: "0.18.6",
};
const choice = (id, name, role, provider, group = false) => ({
  id, name, role, provider, operation: "PostgresSelectOne", revision: "approved",
  destination: {environmentId: "dev"},
  ...(group ? {groupId: "group-postgres", groupName: "PostgreSQL credentials", mappingId: id + "-mapping"} : {}),
});
const wheelSettled = (page) =>
  page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(resolve)),
      ),
  );
const scrollTop = (locator) => locator.evaluate((node) => node.scrollTop);
const browser = await chromium.launch(
  process.env.CHROME_PATH ? { executablePath: process.env.CHROME_PATH } : {},
);
try {
  for (const theme of ["light", "dark"]) {
    const page = await browser.newPage({
      viewport: { width: 1440, height: small ? 690 : 900 },
      reducedMotion: "reduce",
    });
    page.setDefaultTimeout(8000);
    await page.addInitScript(
      (value) => localStorage.setItem("alauda.theme", value),
      theme,
    );
    let savedMutation = false;
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      const p = url.pathname;
      if (!p.startsWith("/api/") && !p.startsWith("/registry.v1."))
        return route.continue();
      let json = { items: [] };
      if (p === "/api/v1/auth/me")
        json = {
          user: {
            id: "fixture",
            username: "admin",
            role: "Administrator",
            enabled: true,
          },
          scopes: ["admin", "read", "write"],
        };
      if (p === "/api/v1/environments")
        json = { environments: before ? [environment] : agentEnvironments };
      if (p === "/api/v1/services") json = { services: [] };
      if (p === "/api/v1/health/status")
        json = { services: {}, instances: {}, monitored: {} };
      if (p === "/api/v1/health/checks")
        json = { items: [], total: 0, page: 1, pageSize: 25 };
      if (p === "/api/v1/health/providers")
        json = { minimumTLSMode: "disable", providers, directAuthenticationAvailable: true, externalAuthenticationAvailable: true };
      if (p === "/api/v1/settings/secret-bindings/choices")
        json = {items: [
          choice("secret-1", "independent-password", "credential", "Local"),
          choice("secret-2", "independent-username", "username", "Local"),
          choice("secret-3", "password", "credential", "Infisical", true),
          choice("secret-4", "username", "username", "Local", true),
        ]};
      if (p === "/api/v1/settings/secret-references") {
        const search = url.searchParams.get("search") || "";
        json = {items: secretFixtures.filter(({name, providerName}) =>
          name.includes(search) || providerName?.includes(search)), nextPageToken: ""};
        if (route.request().method() === "POST") savedMutation = true;
      }
      if (p === "/api/v1/settings/secret-references/test")
        json = {result: "Available", source: "Local", resolution: "Supplied value", maskedValue: "\u2022".repeat(8), durationMs: 0};
      if (p === "/api/v1/settings/secret-groups" && route.request().method() === "POST")
        savedMutation = true;
      if (p === "/api/v1/settings/secret-groups/test") {
        const { references } = route.request().postDataJSON();
        json = {resolved: references.length, total: references.length,
          items: references.map((row) => ({...row, status: "Available"}))};
      }
      if (p === "/api/v1/settings/agents")
        json = { enabled: true, permissions: { enroll: true }, agents: [restrictedAgent] };
      if (p === "/api/v1/settings/agents/fixture-agent")
        json = restrictedAgent;
      if (p === "/api/v1/settings/agents/fixture-agent/history")
        json = [];
      return route.fulfill({ json });
    });
    await page.goto(origin + "/health/checks");
    await page
      .getByRole("button", { name: "Create health check", exact: true })
      .click();
    const dialog = page.getByRole("dialog", { name: /create health check/i });
    const type = dialog.getByRole("combobox", { name: "Type", exact: true });
    if (before) {
      await type
        .locator("option", { hasText: "SQL Server" })
        .waitFor({ state: "attached" });
      await type.click();
      await page.waitForFunction(
        () => document.querySelector("select:open") != null,
      );
      if (!small)
        await page.screenshot({
          path: path.join(output, `before-${theme}.png`),
        });
      await page.evaluate(() => {
        window.baselineWheel = [];
        window.addEventListener(
          "wheel",
          (event) =>
            window.baselineWheel.push({
              prevented: event.defaultPrevented,
              target: event.target.tagName,
            }),
          { passive: true },
        );
      });
      const option = type.locator("option", { hasText: "PostgreSQL" });
      const rect = await option.boundingBox();
      assert(
        rect && rect.height > 0,
        "native Chromium picker should be rendered",
      );
      const modalViewport = dialog.locator(
        ".health-editor-body > .alauda-scroll-viewport",
      );
      const measureModal = () =>
        modalViewport.evaluate((node) => ({
          top: node.scrollTop,
          height: node.scrollHeight,
          client: node.clientHeight,
        }));
      const modalBefore = await measureModal();
      await page.mouse.move(rect.x + 15, rect.y + rect.height / 2);
      await page.mouse.wheel(0, 224);
      await page.evaluate(
        () =>
          new Promise((resolve) =>
            requestAnimationFrame(() => requestAnimationFrame(resolve)),
          ),
      );
      const after = await option.boundingBox();
      const modalAfter = await measureModal();
      await page.mouse.wheel(0, -150);
      await page.evaluate(
        () =>
          new Promise((resolve) =>
            requestAnimationFrame(() => requestAnimationFrame(resolve)),
          ),
      );
      const back = await option.boundingBox();
      await page.mouse.wheel(0, 2300);
      await page.evaluate(
        () =>
          new Promise((resolve) =>
            requestAnimationFrame(() => requestAnimationFrame(resolve)),
          ),
      );
      const modalAtEnd = await measureModal();
      await page.mouse.wheel(0, 430);
      await page.evaluate(
        () =>
          new Promise((resolve) =>
            requestAnimationFrame(() => requestAnimationFrame(resolve)),
          ),
      );
      const modalAtBoundary = await measureModal();
      const wheel = await page.evaluate(() => window.baselineWheel);
      console.log(
        `BEFORE ${theme}: ${JSON.stringify({ optionTop: rect.y, afterWheel: after?.y, afterUp: back?.y, modalBefore, modalAfter, modalAtEnd, modalAtBoundary, wheel })}`,
      );
    } else {
      await type.click();
      const popup = dialog.locator(".alauda-picker");
      const viewport = popup.locator(".alauda-picker-viewport");
      const list = popup.getByRole("listbox", { name: "Type" });
      const search = popup.getByRole("combobox", { name: "Search check type" });
      const modalViewport = dialog.locator(
        ".health-editor-body > .alauda-scroll-viewport",
      );
      const enoughOptions = async () => {
        await list.getByRole("group", { name: "Databases" }).waitFor();
        await page.waitForFunction(() => {
          const menu = document
            .querySelector(".alauda-picker-viewport")
            ?.getBoundingClientRect();
          return menu && menu.top >= 0 && menu.bottom <= window.innerHeight;
        });
      };
      await enoughOptions();
      await page.screenshot({
        path: path.join(output, `after-${theme}${viewportSuffix}.png`),
        animations: "disabled",
      });
      await page.addScriptTag({
        path: path.join(root, "web/node_modules/axe-core/axe.min.js"),
      });
      const violations = await popup.evaluate(async (node) => {
        const result = await window.axe.run(node, {
          runOnly: ["wcag2a", "wcag2aa"],
        });
        return result.violations.map(({ id }) => id);
      });
      assert.deepEqual(violations, []);
      assert(await search.evaluate((node) => document.activeElement === node));
      assert(
        await page.evaluate(() =>
          document.body.hasAttribute("data-scroll-locked"),
        ),
      );
      const initialModal = await scrollTop(modalViewport);

      async function wheelChanges(location, amount) {
        await location.hover();
        const start = await scrollTop(viewport);
        await page.mouse.wheel(0, amount);
        await page.waitForFunction(
          ({ start, amount }) => {
            const current = document.querySelector(
              ".alauda-picker-viewport",
            )?.scrollTop;
            return amount > 0 ? current > start : current < start;
          },
          { start, amount },
        );
        assert.equal(await scrollTop(modalViewport), initialModal);
      }
      await wheelChanges(list.getByRole("option", { name: "PostgreSQL" }), 170);
      // Wheel upward under the mouse again while the modal is still at its top boundary.
      await page.mouse.wheel(0, -300);
      await page.waitForFunction(
        () => document.querySelector(".alauda-picker-viewport").scrollTop <= 1,
      );
      await wheelChanges(popup.getByText("Databases", { exact: true }), 132);
      const group = list.getByRole("group", { name: "Messaging" });
      await group.hover({ position: { x: 2, y: 2 } });
      let position = await scrollTop(viewport);
      await page.mouse.wheel(0, 120);
      await page.waitForFunction(
        (start) =>
          document.querySelector(".alauda-picker-viewport").scrollTop > start,
        position,
      );
      assert.equal(await scrollTop(modalViewport), initialModal);

      const frame = await viewport.boundingBox();
      await page.mouse.move(frame.x + 2, frame.y + frame.height - 8);
      await page.mouse.wheel(0, 10000);
      await page.waitForFunction(() => {
        const node = document.querySelector(".alauda-picker-viewport");
        return node.scrollTop >= node.scrollHeight - node.clientHeight - 1;
      });
      position = await scrollTop(viewport);
      await page.mouse.wheel(0, 470);
      await wheelSettled(page);
      assert.equal(await scrollTop(viewport), position);
      assert.equal(await scrollTop(modalViewport), initialModal);
      await page.mouse.wheel(0, -10000);
      await page.waitForFunction(
        () => document.querySelector(".alauda-picker-viewport").scrollTop <= 1,
      );
      await page.mouse.wheel(0, -470);
      await wheelSettled(page);
      assert.equal(await scrollTop(modalViewport), initialModal);

      const form = await modalViewport.boundingBox();
      await page.mouse.move(
        form.x + form.width - 30,
        form.y + form.height * 0.55,
      );
      await page.mouse.wheel(0, 48);
      await page.waitForFunction(
        (start) =>
          document.querySelector(
            ".health-editor-body > .alauda-scroll-viewport",
          ).scrollTop > start,
        initialModal,
      );
      assert.equal(await popup.count(), 1);
      await wheelSettled(page);
      const shifted = await viewport.boundingBox();
      await page.mouse.move(shifted.x + 2, shifted.y + shifted.height / 2);
      const scrolledModal = await scrollTop(modalViewport);
      await page.mouse.wheel(0, -190);
      await wheelSettled(page);
      assert.equal(await scrollTop(modalViewport), scrolledModal);
      assert.equal(await scrollTop(viewport), 0);
      await page.mouse.move(
        form.x + form.width - 30,
        form.y + form.height * 0.55,
      );
      await page.mouse.wheel(0, -10000);
      await page.waitForFunction(
        () =>
          document.querySelector(
            ".health-editor-body > .alauda-scroll-viewport",
          ).scrollTop <= 1,
      );

      await page.keyboard.press("Escape");
      await popup.waitFor({ state: "hidden" });
      assert(await type.evaluate((node) => node === document.activeElement));
      assert(await dialog.isVisible());
      for (let repeat = 0; repeat < 3; repeat++) {
        await type.click();
        await enoughOptions();
        await wheelChanges(
          list.getByRole("option", { name: "PostgreSQL" }),
          160,
        );
        await page.keyboard.press("Escape");
        await popup.waitFor({ state: "hidden" });
        assert(
          await page.evaluate(() =>
            document.body.hasAttribute("data-scroll-locked"),
          ),
        );
      }

      await type.click();
      await search.fill("SQL Server");
      assert.equal(await list.getByRole("group").count(), 1);
      assert.equal(
        await list.getByRole("option", { name: "SQL Server" }).count(),
        1,
      );
      await search.fill("fixture unavailable");
      await popup
        .getByRole("status")
        .getByText("No matching options")
        .waitFor();
      assert.equal(await list.getByRole("group").count(), 0);
      await search.clear();
      await search.press("Tab");
      await popup.waitFor({ state: "hidden" });
      assert(
        await dialog
          .getByLabel("Check name")
          .evaluate((node) => node === document.activeElement),
      );
      await type.click();
      await search.press("Home");
      for (let index = 0; index < 3; index++) await search.press("ArrowDown");
      const active = await search.getAttribute("aria-activedescendant");
      assert.equal(
        active,
        await list
          .getByRole("option", { name: "Redis", exact: true })
          .getAttribute("id"),
      );
      await search.press("End");
      const last = await list.getByRole("option").last().boundingBox();
      const area = await viewport.boundingBox();
      assert(last.y + last.height <= area.y + area.height + 1);
      await search.press("Home");
      for (let index = 0; index < 3; index++) await search.press("ArrowDown");
      await search.press("Enter");
      await popup.waitFor({ state: "hidden" });
      assert.match((await type.textContent()).trim(), /^Redis$/);
      assert(await type.evaluate((node) => node === document.activeElement));
      console.log(
        `PASS ${theme}: Health Check grouped search, wheel, both boundaries, modal isolation, focus and keyboard`,
      );
      await type.click();
      await popup.getByRole("option", {name: "REST API (HTTP)", exact: true}).click();
      await dialog.getByLabel("Operation", {exact: true}).selectOption("opensearch-cluster-health");
      await dialog.getByLabel("Accepted cluster health").selectOption("yellow");
      const fixedPath = dialog.getByLabel("HTTP path", {exact: true});
      assert.equal(await fixedPath.inputValue(), "/_cluster/health");
      assert.equal(await fixedPath.evaluate((node) => node.readOnly), true);
      assert.equal(await dialog.getByLabel("Expected status", {exact: true}).count(), 0);
      await dialog.getByLabel("Accepted cluster health").scrollIntoViewIfNeeded();
      await page.screenshot({path: path.join(output, `native-operation-${theme}${viewportSuffix}.png`)});
      console.log(`PASS ${theme}: selectable native operation, fixed path and bounded cluster-health setting`);

      await page.goto(origin + "/health/checks");
      const openCheck = page.getByRole("button", { name: "Create health check", exact: true });
      await openCheck.click();
      await type.click();
      await enoughOptions();
      await wheelSettled(page);
      const closeCheck = dialog.getByRole("button", { name: "Close dialog" });
      // Position the real picker over the header as it can land when it flips upward.
      await popup.evaluate((node) => {
        const close = node.closest(".alauda-dialog").querySelector(".alauda-dialog-close").getBoundingClientRect();
        const bounds = node.getBoundingClientRect();
        node.style.transform = `translate(${close.x - bounds.x - 8}px, ${close.y - bounds.y - 8}px)`;
      });
      await wheelSettled(page);
      const closeBounds = await closeCheck.boundingBox();
      const popupBounds = await popup.boundingBox();
      const x = closeBounds.x + closeBounds.width / 2;
      const y = closeBounds.y + closeBounds.height / 2;
      assert(
        x >= popupBounds.x && x < popupBounds.x + popupBounds.width &&
        y >= popupBounds.y && y < popupBounds.y + popupBounds.height,
        JSON.stringify({ closeBounds, popupBounds }),
      );
      await closeCheck.click({ timeout: 3000 });
      await dialog.waitFor({ state: "hidden" });
      await popup.waitFor({ state: "hidden" });
      await page.waitForFunction((node) => document.activeElement === node, await openCheck.elementHandle());
      console.log(`PASS ${theme}: Close dialog remains clickable over an open picker`);

      await page.setViewportSize({ width: 990, height: 650 });
      await page.goto(origin + "/agents");
      await page.getByRole("button", { name: "Add agent" }).click();
      const enrollment = page.getByRole("dialog", { name: "Enroll agent" });
      const environments = enrollment.getByRole("button", {
        name: "Environments",
        exact: true,
      });
      await environments.click();
      const multiple = enrollment.getByRole("listbox", {
        name: "Environments",
      });
      assert.equal(await multiple.getAttribute("aria-multiselectable"), "true");
      const multiPopup = enrollment.locator(".alauda-picker");
      const multiFrame = multiPopup.locator(".alauda-picker-viewport");
      const choices = multiple.getByRole("option");
      await choices.nth(1).hover();
      const agentModalViewport = enrollment.locator(".alauda-dialog-viewport");
      const initialAgentScroll = await scrollTop(agentModalViewport);
      const initialOptionScroll = await scrollTop(multiFrame);
      await page.mouse.wheel(0, 230);
      await page.waitForFunction(
        (initial) =>
          document.querySelector(".alauda-picker-viewport").scrollTop > initial,
        initialOptionScroll,
      );
      assert.equal(await scrollTop(agentModalViewport), initialAgentScroll);
      const searchEnvironments = multiPopup.getByRole("combobox", {
        name: "Search environments",
      });
      await searchEnvironments.fill("Agent environment 21");
      await searchEnvironments.press("Enter");
      assert.equal(
        await multiple
          .getByRole("option", { name: "Agent environment 21", exact: true })
          .getAttribute("aria-selected"),
        "true",
      );
      await searchEnvironments.clear();
      await multiple
        .getByRole("option", { name: "Development", exact: true })
        .click();
      assert.equal(
        await multiple
          .getByRole("option", { name: "Development", exact: true })
          .getAttribute("aria-selected"),
        "true",
      );
      await page.keyboard.press("Escape");
      await multiPopup.waitFor({ state: "hidden" });
      assert(
        await environments.evaluate((node) => node === document.activeElement),
      );
      assert(await enrollment.isVisible());
      await wheelSettled(page);
      await page.keyboard.press("Escape");
      await enrollment.waitFor({ state: "hidden" });
      await page.waitForFunction(
        () => !document.body.hasAttribute("data-scroll-locked"),
      );

      await page.setViewportSize(theme === "dark" ? { width: 390, height: 700 } : { width: 1440, height: 900 });
      await page.getByRole("button", { name: "Fixture Agent", exact: true }).click();
      const agentDetails = page.getByRole("dialog", { name: "Fixture Agent" });
      await agentDetails.getByText("The installed local policy disables execution.", { exact: false }).waitFor();
      await agentDetails.getByText("Last authenticated heartbeat", { exact: true }).waitFor();
      const footerClose = agentDetails.getByRole("button", { name: "Close", exact: true });
      const agentFooterBounds = await footerClose.boundingBox();
      assert(agentFooterBounds.y + agentFooterBounds.height <= page.viewportSize().height);
      await footerClose.click();
      await agentDetails.waitFor({ state: "hidden" });
      await page.setViewportSize({ width: 990, height: 650 });
      console.log(`PASS ${theme}: Agent detail reason, heartbeat and visible footer at the selected viewport`);

      const globalPicker = page.getByRole("combobox", {
        name: "Environment selector",
      });
      // Position this real, non-modal option catalog at the viewport edge to
      // exercise the shared collision handling deterministically.
      await globalPicker.evaluate((node) =>
        Object.assign(node.style, {
          position: "fixed",
          bottom: "12px",
          right: "16px",
          width: "225px",
        }),
      );
      await globalPicker.press("ArrowDown");
      const outside = page.locator(".alauda-picker");
      const outsideList = outside.getByRole("listbox", {
        name: "Environment selector",
      });
      const outsideFrame = outside.locator(".alauda-picker-viewport");
      await page.waitForFunction(() => {
        const anchor = document.querySelector(".alauda-environment-picker");
        const overlay = document.querySelector(
          ".alauda-picker[data-side='top']",
        );
        if (!anchor || !overlay) return false;
        const menu = overlay.getBoundingClientRect();
        return (
          menu.y >= 0 && menu.bottom <= anchor.getBoundingClientRect().top + 1
        );
      });
      const triggerBounds = await globalPicker.boundingBox();
      const menuBounds = await outside.boundingBox();
      assert(
        menuBounds.y >= 0 &&
          menuBounds.y + menuBounds.height <= triggerBounds.y + 1,
        JSON.stringify({ menuBounds, triggerBounds }),
      );
      assert(Math.abs(menuBounds.width - triggerBounds.width) < 2);
      await outsideList
        .getByRole("option", { name: "Development", exact: true })
        .hover();
      await page.mouse.wheel(0, 165);
      await page.waitForFunction(
        () => document.querySelector(".alauda-picker-viewport").scrollTop > 0,
      );
      assert((await scrollTop(outsideFrame)) > 0);
      await page.keyboard.press("Escape");
      await outside.waitFor({ state: "hidden" });
      assert(
        await globalPicker.evaluate((node) => node === document.activeElement),
      );
      console.log(
        `PASS ${theme}: Agent MultiSelect, lock cleanup and non-modal placement above the viewport edge`,
      );

      await page.setViewportSize({width: theme === "dark" ? 430 : 1100, height: 760});
      await page.goto(origin + "/settings/secrets");
      await page.getByRole("button", {name: "Create secret", exact: true}).click();
      const secretEditor = page.getByRole("dialog", {name: "Create secret"});
      await secretEditor.getByLabel("Name", {exact: true}).fill("Fixture secret");
      await secretEditor.getByLabel("Secret value").fill("short-fixture");
      await secretEditor.getByRole("button", {name: "Test secret"}).click();
      await secretEditor.getByText("Value validated").waitFor();
      await page.screenshot({path: path.join(output, `secret-editor-${theme}${viewportSuffix}.png`)});
      await secretEditor.getByRole("button", {name: "Cancel"}).click();

      await page.goto(origin + "/settings/secret-groups");
      await page.getByRole("button", {name: "Create group", exact: true}).click();
      const groupEditor = page.getByRole("dialog", {name: "Create group"});
      await groupEditor.getByLabel("Name", {exact: true}).fill("Database credentials");
      await groupEditor.getByRole("button", {name: "Add mapping"}).click();
      await groupEditor.getByLabel("Alias 1").fill("password");
      const picker = groupEditor.getByRole("combobox", {name: "Secret 1"});
      await picker.click();
      const secretPopup = groupEditor.locator(".alauda-picker");
      const secretSearch = secretPopup.getByRole("combobox", {name: "Search secrets"});
      const secretOptions = secretPopup.getByRole("listbox", {name: "Secret 1"});
      const heading = secretOptions.getByText("Local secrets", {exact: true});
      const secretFrame = secretPopup.locator(".alauda-picker-viewport");
      await heading.click();
      assert.equal(await secretPopup.count(), 1);
      assert.equal(await heading.getAttribute("tabindex"), null);
      const groupFrame = groupEditor.locator(".alauda-dialog-viewport");
      const groupScroll = await scrollTop(groupFrame);
      await heading.hover();
      await page.mouse.wheel(0, 300);
      await page.waitForFunction(() => document.querySelector(".alauda-picker-viewport")?.scrollTop > 0);
      assert.equal(await scrollTop(groupFrame), groupScroll);
      const secretPopupBounds = await secretFrame.boundingBox();
      assert(secretPopupBounds.y >= 0 && secretPopupBounds.y + secretPopupBounds.height <= 760);
      await page.screenshot({path: path.join(output, `secret-picker-${theme}${viewportSuffix}.png`)});
      await secretSearch.fill("fixture-secret-7");
      await secretOptions.getByRole("option", {name: /fixture-secret-7/}).waitFor();
      await secretSearch.press("Enter");
      await secretPopup.waitFor({state: "hidden"});
      assert(await picker.evaluate((node) => node === document.activeElement));
      await groupEditor.getByRole("button", {name: "Test group"}).click();
      await groupEditor.getByText("1 of 1 mappings resolved successfully.").waitFor();
      const mappingScroll = groupEditor.locator(".secret-mappings .alauda-table-scroll");
      const mappingWidths = await mappingScroll.evaluate((node) => {
        const table = node.querySelector("table");
        return { scroll: node.scrollWidth, viewport: node.clientWidth, table: table.getBoundingClientRect().width,
          columns: [...table.querySelectorAll("th")].map((column) => ({ label: column.textContent, width: column.getBoundingClientRect().width })) };
      });
      assert(mappingWidths.scroll <= mappingWidths.viewport + 1, JSON.stringify(mappingWidths));
      await page.screenshot({path: path.join(output, `secret-group-${theme}${viewportSuffix}.png`)});
      await groupEditor.getByRole("button", {name: "Cancel"}).click();
      assert.equal(savedMutation, false);

      await page.goto(origin + "/health/checks");
      await page.getByRole("button", {name: "Create health check", exact: true}).click();
      await type.click();
      await popup.getByRole("option", {name: "PostgreSQL", exact: true}).click();
      await dialog.getByRole("combobox", {name: "Environment", exact: true}).click();
      await dialog.getByRole("option", {name: "Development", exact: true}).click();
      await dialog.getByLabel("Hostname or IP address").fill("database.example.test");
      const source = dialog.getByLabel("Credential source");
      await source.selectOption("Direct");
      await dialog.getByLabel("Username", {exact: true}).fill("fixture");
      await dialog.getByLabel("Password", {exact: true}).fill("fixture");
      await page.screenshot({path: path.join(output, `inline-credentials-${theme}${viewportSuffix}.png`)});
      await source.selectOption("registered");
      const password = dialog.getByRole("combobox", {name: "Password", exact: true});
      await password.click();
      await dialog.getByRole("option", {name: /independent-password/}).waitFor();
      assert.equal(await dialog.getByRole("option", {name: /^password/}).count(), 0);
      await page.keyboard.press("Escape");
      await source.selectOption("group");
      const groups = dialog.getByRole("combobox", {name: "Secret group", exact: true});
      await groups.click();
      await dialog.getByRole("option", {name: /PostgreSQL credentials/}).click();
      assert.match((await password.textContent()).trim(), /^password$/);
      await password.click();
      await dialog.getByRole("option", {name: /^password/}).waitFor();
      assert.equal(await dialog.getByRole("option", {name: /independent-password/}).count(), 0);
      await page.keyboard.press("Escape");
      await page.screenshot({path: path.join(output, `group-credentials-${theme}${viewportSuffix}.png`)});
      console.log(`PASS ${theme}: secret and group drafts, isolated picker scroll and focus, and separate Health Check credential sources`);

      if (theme === "dark") {
        await page.setViewportSize({ width: 430, height: 800 });
        const touch = await page.context().newCDPSession(page);
        await touch.send("Emulation.setTouchEmulationEnabled", {
          enabled: true,
          maxTouchPoints: 1,
        });
        await page.goto(origin + "/health/checks");
        await page
          .getByRole("button", { name: "Create health check", exact: true })
          .click();
        await type.click();
        await enoughOptions();
        const bounds = await viewport.boundingBox();
        const x = Math.floor(bounds.x + bounds.width / 2);
        const startY = Math.floor(bounds.y + bounds.height - 24);
        const initial = await scrollTop(modalViewport);
        await touch.send("Input.dispatchTouchEvent", {
          type: "touchStart",
          touchPoints: [{ x, y: startY }],
        });
        for (const delta of [22, 48, 83, 118]) {
          await touch.send("Input.dispatchTouchEvent", {
            type: "touchMove",
            touchPoints: [{ x, y: startY - delta }],
          });
          await wheelSettled(page);
        }
        await touch.send("Input.dispatchTouchEvent", {
          type: "touchEnd",
          touchPoints: [],
        });
        await page.waitForFunction(
          () => document.querySelector(".alauda-picker-viewport").scrollTop > 0,
        );
        assert.equal(await scrollTop(modalViewport), initial);
        console.log(
          "PASS narrow Chromium viewport: touch swipe scrolls the dropdown without scrolling the modal",
        );
      }
    }
    await page.close();
  }
} finally {
  await browser.close();
  await new Promise((resolve) => server.close(resolve));
}
