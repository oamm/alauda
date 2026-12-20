// Build with npm --prefix web run build, then run with PLAYWRIGHT_PACKAGE_ROOT
// pointing to the Playwright installation, as for capture-readme-screenshots.mjs.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { mockResponse } from "../web/src/test/fixtures.ts";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.join(root, "web", "dist");
const { chromium } = createRequire(path.join(process.env.PLAYWRIGHT_PACKAGE_ROOT || root, "package.json"))("playwright");
const browser = await chromium.launch(process.env.PLAYWRIGHT_CHROME_CHANNEL ? { channel: process.env.PLAYWRIGHT_CHROME_CHANNEL } : {});
const mime = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css" };
const server = createServer(async (request, response) => {
  const route = new URL(request.url, "http://localhost").pathname;
  const file = route.startsWith("/assets/") ? path.join(dist, "assets", path.basename(route)) : path.join(dist, "index.html");
  try {
    response.setHeader("Content-Type", mime[path.extname(file)] ?? "application/octet-stream");
    response.end(await readFile(file));
  } catch (error) {
    console.error(route, file, error.message);
    response.writeHead(404).end();
  }
});

function bounds(locator) {
  return locator.evaluate((element) => {
    const { x, y, width, height } = element.getBoundingClientRect();
    return { x, y, width, height };
  });
}

await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
try {
  for (const theme of ["light", "dark"]) {
    for (const viewport of [{ width: 1280, height: 700 }, { width: 390, height: 720 }]) {
      const page = await browser.newPage({ colorScheme: theme, viewport });
      page.setDefaultTimeout(8000);
      await page.addInitScript((theme) => localStorage.setItem("alauda.theme", theme), theme);
      let writes = 0;
      await page.route("**/*", async (route) => {
        const request = route.request();
        const url = new URL(request.url());
        if (!url.pathname.startsWith("/api/") && !url.pathname.startsWith("/registry.")) return route.continue();
        if (/\/(?:CreateEndpoint|UpdateEndpoint|UpdateInstance)$/.test(url.pathname) ||
            url.pathname.endsWith("/checkout/instances") && request.method() === "POST") writes++;
        if (request.headers().accept === "text/event-stream") {
          return route.fulfill({ contentType: "text/event-stream", body: "retry: 60000\n\n" });
        }
        const json = mockResponse(url.pathname + url.search, { method: request.method(), body: request.postData() }) ?? {};
        if (url.pathname.endsWith("/ListEndpoints")) {
          const source = json.endpoints[0];
          json.endpoints.push(...Array.from({ length: 10 }, (_, index) => ({
            ...source,
            id: "browser-" + index,
            name: "extra-" + index,
            port: 8100 + index,
            primary: false,
          })));
        }
        await route.fulfill({ json });
      });

      await page.goto("http://127.0.0.1:" + server.address().port + "/services");
      await page.getByRole("button", { name: "Open service details" }).click();
      await page.getByRole("link", { name: "Instances", exact: true }).click();
      await page.getByRole("button", { name: "Add instance" }).click();
      const creation = page.getByRole("dialog", { name: "Add instance" });
      assert.equal(await page.locator("html").getAttribute("data-theme"), theme);
      const narrow = viewport.width < 640;
      const width = (await bounds(creation)).width;
      assert.ok(narrow ? width < viewport.width : width >= 960 && width <= 1100);
      const general = await bounds(creation.getByRole("heading", { name: "General information" }));
      const settings = await bounds(creation.getByRole("heading", { name: "Instance settings" }));
      assert.ok(narrow ? settings.y > general.y && settings.x === general.x : settings.x > general.x && settings.y === general.y);
      const createTable = creation.getByRole("table", { name: "Instance endpoints" });
      const tableViewport = createTable.locator("..");
      assert.equal((await bounds(tableViewport)).x, general.x);
      assert.ok((await bounds(tableViewport)).width > width * 0.8);

      const addEndpoint = creation.getByRole("button", { name: "Add endpoint" });
      await addEndpoint.focus();
      await page.keyboard.press("Enter");
      const endpoint = creation.getByRole("form", { name: "Add endpoint" });
      await endpoint.waitFor();
      assert.equal(await page.getByRole("dialog").count(), 1);
      assert.equal(await endpoint.getByLabel("Name", { exact: true }).evaluate((field) => field === document.activeElement), true);
      await page.keyboard.press("Tab");
      assert.equal(await endpoint.getByLabel("Endpoint type").evaluate((field) => field === document.activeElement), true);
      assert.equal(await creation.getByRole("button", { name: "Add instance" }).isDisabled(), true);
      await endpoint.getByLabel("Name", { exact: true }).fill("pending");
      await endpoint.getByRole("button", { name: "Save endpoint" }).click();
      await createTable.getByRole("cell", { name: "pending", exact: true }).waitFor();
      assert.equal(writes, 0);
      await creation.getByRole("button", { name: "Cancel", exact: true }).click();
      await page.getByRole("button", { name: "Discard changes" }).click();
      await creation.waitFor({ state: "hidden" });

      const row = page.getByRole("button", { name: "View details for checkout-a" });
      await row.click();
      const details = page.getByRole("dialog", { name: "checkout-a" });
      await details.getByRole("button", { name: "Instance actions" }).click();
      const removal = page.getByRole("menuitem", { name: "Remove instance" });
      await removal.press("Escape");
      await removal.waitFor({ state: "hidden" });
      await details.getByRole("button", { name: "Edit instance" }).click();
      const edit = page.getByRole("dialog", { name: "Edit instance" });
      const footer = edit.locator(".alauda-dialog-footer");
      const header = edit.locator(".alauda-dialog-header");
      const body = edit.locator(".alauda-dialog-viewport");
      assert.equal(await body.count(), 1);
      const startHeader = await bounds(header);
      const startFooter = await bounds(footer);
      const scroll = await body.evaluate((element) => ({
        overflow: element.scrollHeight - element.clientHeight,
        nestedVertical: [...element.querySelectorAll("*")].filter((node) =>
          /^(auto|scroll)$/.test(getComputedStyle(node).overflowY) && node.scrollHeight > node.clientHeight + 1).length,
      }));
      assert.ok(scroll.overflow > 100);
      assert.equal(scroll.nestedVertical, 0);
      const bodyBox = await bounds(body);
      await page.mouse.move(bodyBox.x + 30, bodyBox.y + 120);
      await page.mouse.wheel(0, 300);
      await page.waitForFunction(() => document.querySelector(".instance-config-dialog .alauda-dialog-viewport").scrollTop > 0);
      assert.deepEqual(await bounds(header), startHeader);
      assert.deepEqual(await bounds(footer), startFooter);
      await edit.getByRole("tab", { name: "Monitoring" }).click();
      await edit.getByText(/health check configured/).waitFor();
      await edit.getByRole("button", { name: "Cancel", exact: true }).click();
      await details.getByRole("button", { name: "Done" }).click();
      assert.equal(writes, 0);
      console.log(theme + " " + viewport.width + "px: layout, inline editor, cancel, monitoring and single-body wheel scrolling passed");
      await page.close();
    }
  }
} finally {
  await browser.close();
  await new Promise((resolve) => server.close(resolve));
}
