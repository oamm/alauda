// Run against the production frontend build with PLAYWRIGHT_PACKAGE_ROOT set to the Playwright installation.
import assert from "node:assert/strict";
import { mkdir, readFile } from "node:fs/promises";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { mockResponse } from "../web/src/test/fixtures.ts";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.join(root, "web", "dist");
const captures = path.resolve(
  process.env.INSTANCE_MODAL_SCREENSHOTS ||
    path.join(root, ".artifacts", "instance-refinement"),
);
const { chromium } = createRequire(
  path.join(process.env.PLAYWRIGHT_PACKAGE_ROOT || root, "package.json"),
)("playwright");
const browser = await chromium.launch(
  process.env.PLAYWRIGHT_CHROME_CHANNEL
    ? { channel: process.env.PLAYWRIGHT_CHROME_CHANNEL }
    : {},
);
const mime = {
  ".html": "text/html",
  ".js": "text/javascript",
  ".css": "text/css",
};
const server = createServer(async (request, response) => {
  const route = new URL(request.url, "http://localhost").pathname;
  const file = route.startsWith("/assets/")
    ? path.join(dist, "assets", path.basename(route))
    : path.join(dist, "index.html");
  try {
    response.setHeader(
      "Content-Type",
      mime[path.extname(file)] ?? "application/octet-stream",
    );
    response.end(await readFile(file));
  } catch {
    response.writeHead(404).end();
  }
});

const names = ["development", "Staging"];
const viewports = [
  { width: 1920, height: 1080 },
  { width: 1440, height: 900 },
  { width: 1280, height: 720 },
  { width: 768, height: 1024 },
  { width: 390, height: 844 },
];

async function focus(locator) {
  await locator.evaluate((node) => {
    node.scrollIntoView({ block: "nearest", inline: "nearest" });
    node.focus({ preventScroll: true });
  });
}
async function box(locator) {
  return locator.evaluate((node) => {
    const { x, y, width, height } = node.getBoundingClientRect();
    return { x, y, width, height };
  });
}
async function position(dialog) {
  return {
    dialog: await box(dialog),
    header: await box(dialog.locator(".alauda-dialog-header")),
    footer: await box(dialog.locator(".alauda-dialog-footer")),
    table: await box(dialog.locator(".instance-endpoint-table")),
    scroll: await dialog
      .locator(".alauda-dialog-viewport")
      .evaluate((element) => element.scrollTop),
  };
}
async function currentFocus(page, locator) {
  const handle = await locator.elementHandle();
  try {
    await page.waitForFunction(
      (element) => element === document.activeElement,
      handle,
    );
  } finally {
    await handle.dispose();
  }
}
async function assertInstanceConfiguration(dialog, viewportWidth) {
  const dialogWidth = (await box(dialog)).width;
  assert.equal(dialogWidth, Math.min(viewportWidth - 48, 1040));
  const general = dialog.getByRole("group", { name: "General information" });
  const settings = dialog.getByRole("group", { name: "Instance settings" });
  const generalBox = await box(general);
  const settingsBox = await box(settings);
  if (dialogWidth >= 760) {
    assert.equal(settingsBox.width, generalBox.width);
    assert.equal(settingsBox.y, generalBox.y);
    assert.equal(settingsBox.x - generalBox.x - generalBox.width, 24);
  } else {
    assert.equal(settingsBox.x, generalBox.x);
    assert.ok(settingsBox.y > generalBox.y);
  }

  const name = await box(general.getByLabel("Instance name"));
  const address = await box(general.getByLabel("Address / hostname"));
  const environment = await box(
    general.getByRole("button", { name: "Environments" }),
  );
  assert.ok(name.y < address.y && address.y < environment.y);
  assert.equal(
    await settings.getByRole("button", { name: "Environments" }).count(),
    0,
  );
  const description = await box(settings.getByLabel("Description (optional)"));
  assert.equal(description.height, 80);
  const primary = await box(
    settings.getByRole("switch", { name: "Primary instance" }),
  );
  const enabled = await box(
    settings.getByRole("switch", { name: "Instance enabled" }),
  );
  assert.ok(primary.y > description.y + description.height);
  assert.equal(primary.y, enabled.y);
  assert.ok(primary.x < enabled.x);

  const config = await box(dialog.locator(".instance-config-columns"));
  const endpoints = await box(
    dialog.getByRole("region", { name: "Endpoints", exact: true }),
  );
  assert.equal(endpoints.y - config.y - config.height, 24);
  return { general, settings };
}

function attachFixtures(page) {
  const instances = [
    {
      id: "inst-1",
      serviceId: "svc-1",
      deploymentId: "dep-1",
      name: "Postgres",
      address: "192.168.0.109",
      environmentIds: ["env-1", "env-stg"],
      primaryEnvironmentIds: ["env-1"],
      enabled: true,
      description: "Primary database pool for billing and reporting.",
    },
    {
      id: "inst-2",
      serviceId: "svc-1",
      deploymentId: "dep-1",
      name: "Archive",
      address: "192.168.0.110",
      environmentIds: ["env-stg"],
      primaryEnvironmentIds: ["env-stg"],
      enabled: false,
    },
  ];
  const endpoint = {
    instanceId: "inst-1",
    kind: "POSTGRES",
    path: "",
    primary: false,
    enabled: true,
  };
  const endpoints = [
    { ...endpoint, id: "end-1", name: "default", port: 6432, primary: true },
    ...Array.from({ length: 2 }, (_, i) => ({
      ...endpoint,
      id: "extra-" + i,
      name: "replica-" + (i + 1),
      port: 6433 + i,
    })),
    {
      ...endpoint,
      id: "end-archive",
      instanceId: "inst-2",
      name: "archive",
      port: 5432,
      primary: true,
    },
  ];
  const check = {
    id: "hc-1",
    instanceId: "inst-1",
    endpointId: "end-1",
    name: "PostgreSQL connectivity",
    type: "HEALTH_CHECK_TYPE_POSTGRES",
    enabled: true,
    latestStatus: "healthy",
    monitorStatus: "healthy",
  };
  const writes = [];
  page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (
      !url.pathname.startsWith("/api/") &&
      !url.pathname.startsWith("/registry.")
    )
      return route.continue();
    if (request.headers().accept === "text/event-stream") {
      return route.fulfill({
        contentType: "text/event-stream",
        body: "retry: 60000\n\n",
      });
    }
    const body = request.postDataJSON();
    const pathname = url.pathname;
    let json =
      mockResponse(pathname + url.search, {
        method: request.method(),
        body: request.postData(),
      }) ?? {};
    if (pathname === "/api/v1/environments") {
      json = {
        environments: names.map((name, index) => ({
          id: index === 0 ? "env-1" : "env-stg",
          key: index === 0 ? "prod" : "stage",
          name,
          enabled: true,
        })),
      };
    } else if (pathname === "/api/v1/services") {
      json.services = json.services.map((service) => ({
        ...service,
        displayName: "Postgres",
        metadata: { "alauda.technology": "postgres" },
        category: {
          id: "database",
          name: "Database",
          iconKey: "database",
          colorKey: "blue",
        },
      }));
    } else if (pathname === "/api/v1/health/providers") {
      json = {
        providers: [],
        technologies: [
          { id: "postgres", providers: ["postgres"], suggestedPorts: [5432] },
        ],
      };
    } else if (pathname.endsWith("/ListInstances")) {
      json = { instances };
    } else if (pathname.endsWith("/ListEndpoints")) {
      json = { endpoints };
    } else if (pathname.endsWith("/ListHealthChecks")) {
      json = { healthChecks: [check] };
    } else if (pathname === "/api/v1/health/checks") {
      json = { items: [check], total: 1, page: 1, pageSize: 100 };
    } else if (
      /\/(?:CreateEndpoint|UpdateEndpoint|DeleteEndpoint|UpdateInstance)$/.test(
        pathname,
      ) ||
      (pathname.endsWith("/checkout/instances") && request.method() === "POST")
    ) {
      writes.push({ pathname, body });
    }
    return route.fulfill({ json });
  });
  return {
    writes,
    addOverflowRows: () =>
      endpoints.push(
        ...Array.from({ length: 18 }, (_, i) => ({
          ...endpoint,
          id: "overflow-" + i,
          name: "overflow-" + (i + 1),
          port: 6500 + i,
        })),
      ),
  };
}

await mkdir(captures, { recursive: true });
await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
try {
  for (const theme of process.env.INSTANCE_MODAL_THEME
    ? [process.env.INSTANCE_MODAL_THEME]
    : ["light", "dark"]) {
    for (const viewport of viewports.filter(
      ({ width }) =>
        !process.env.INSTANCE_MODAL_WIDTH ||
        width === Number(process.env.INSTANCE_MODAL_WIDTH),
    )) {
      const page = await browser.newPage({ colorScheme: theme, viewport });
      page.setDefaultTimeout(8000);
      await page.addInitScript(
        (theme) => localStorage.setItem("alauda.theme", theme),
        theme,
      );
      const { writes, addOverflowRows } = attachFixtures(page);
      const screenshot = (state) =>
        page.screenshot({
          animations: "disabled",
          path: path.join(
            captures,
            theme + "-" + viewport.width + "-" + state + ".png",
          ),
        });
      const hiddenParent = page.locator(".instance-config-dialog");
      const editorPanel = page.locator(".instance-endpoint-dialog");
      const endpointTable = (panel) =>
        panel.getByRole("table", { name: "Instance endpoints" });
      await page.goto(
        "http://127.0.0.1:" + server.address().port + "/services",
      );
      await page.getByRole("button", { name: "Open service details" }).click();
      await page.getByRole("link", { name: "Instances", exact: true }).click();
      await page.getByRole("button", { name: "Add instance" }).click();
      const add = page.getByRole("dialog", { name: "Add instance" });
      assert.equal(
        await page.locator("html").getAttribute("data-theme"),
        theme,
      );
      const { general, settings } = await assertInstanceConfiguration(
        add,
        viewport.width,
      );
      await general.getByText("1 environment selected.").waitFor();
      await endpointTable(add)
        .getByRole("cell", { name: "5432", exact: true })
        .waitFor();
      await screenshot("01-add-one");

      const addEndpoint = add.getByRole("button", { name: "Add endpoint" });
      await focus(addEndpoint);
      const before = await position(hiddenParent);
      await addEndpoint.press("Enter");
      const child = page.getByRole("dialog", { name: "Add endpoint" });
      await child.waitFor();
      assert.deepEqual(await position(hiddenParent), before);
      assert.equal(await hiddenParent.getAttribute("aria-hidden"), "true");
      assert.equal(
        (await box(child)).width,
        Math.min(viewport.width - 48, 600),
      );
      assert.equal(
        await child.getByText("Postgres", { exact: true }).count(),
        1,
      );
      assert.ok(
        (await box(child.locator(".alauda-dialog-footer"))).y + 64 <=
          viewport.height,
      );
      await currentFocus(page, child.getByLabel("Endpoint name"));
      await page.keyboard.press("Tab");
      await currentFocus(page, child.getByLabel("Endpoint type"));
      await child.getByLabel("Endpoint name").fill("metrics");
      for (const [kind, port] of [["AMQP", 5672], ["AMQPS", 5671]]) {
        await child.getByLabel("Endpoint type").selectOption(kind);
        await child.getByText(`Typical port ${port}.`, { exact: true }).waitFor();
        assert.equal(await child.getByLabel("Path", { exact: true }).count(), 0);
      }
      await child.getByLabel("Endpoint type").selectOption("POSTGRES");
      await child.getByLabel("Port").fill("6432");
      await screenshot("03-add-with-endpoint-dialog");
      await child.getByRole("button", { name: "Add endpoint" }).click();
      await endpointTable(add)
        .getByRole("cell", { name: "metrics", exact: true })
        .waitFor();
      await currentFocus(page, addEndpoint);
      assert.equal(writes.length, 0);
      await add
        .locator(".alauda-dialog-viewport")
        .evaluate((node) => node.scrollTo(0, 0));
      await screenshot("02-add-many");
      await add.getByLabel("Instance name").fill("testing-db");
      await add.getByLabel("Address / hostname").fill("test.example");

      const pendingAction = endpointTable(add).getByRole("button", {
        name: "Edit endpoint metrics",
        exact: true,
      });
      await focus(pendingAction);
      await pendingAction.press("Enter");
      let editEndpoint = page.getByRole("dialog", { name: "Edit endpoint" });
      await editEndpoint
        .getByText("Postgres / testing-db", { exact: true })
        .waitFor();
      await editEndpoint.getByLabel("Endpoint name").fill("discard-me");
      await screenshot("04-edit-pending-endpoint");
      await page.keyboard.press("Escape");
      await editEndpoint.waitFor({ state: "hidden" });
      await currentFocus(page, pendingAction);
      assert.equal(await endpointTable(add).getByText("discard-me").count(), 0);
      assert.equal(writes.length, 0);

      await general.getByRole("button", { name: "Environments" }).click();
      await page.getByRole("option", { name: "Staging" }).click();
      await page.getByRole("listbox", { name: "Environments" }).press("Escape");
      await settings.getByRole("switch", { name: "Primary instance" }).click();
      await add.getByText(/Replaces the current primary in/).waitFor();
      await add
        .locator(".alauda-dialog-viewport")
        .evaluate((node) => node.scrollTo(0, 0));
      await screenshot("09-primary-enabled");
      await add.getByRole("button", { name: "Cancel", exact: true }).click();
      await page.getByRole("button", { name: "Discard changes" }).click();
      await add.waitFor({ state: "hidden" });

      await page
        .getByRole("button", { name: "View details for Postgres" })
        .click();
      let details = page.getByRole("dialog", { name: "Postgres" });
      await details.getByText("Primary assignment", { exact: true }).waitFor();
      await screenshot("06-registered-details");
      const detailsAdd = details.getByRole("button", { name: "Add endpoint" });
      await focus(detailsAdd);
      const detailParent = page.locator(".instance-details-dialog");
      const detailBefore = await position(detailParent);
      await detailsAdd.press("Enter");
      await child.waitFor();
      assert.deepEqual(await position(detailParent), detailBefore);
      await screenshot("07-details-with-endpoint-dialog");
      await child.getByRole("button", { name: "Cancel", exact: true }).click();
      await currentFocus(page, detailsAdd);
      assert.deepEqual(await position(detailParent), detailBefore);

      await details.getByRole("tab", { name: "Monitoring" }).click();
      await details
        .getByRole("table", { name: "Instance monitors" })
        .getByText("Healthy", { exact: true })
        .waitFor();
      await screenshot("08-monitoring");
      await details.getByRole("button", { name: "Edit instance" }).click();
      const edit = page.getByRole("dialog", { name: "Edit instance" });
      const editFields = await assertInstanceConfiguration(
        edit,
        viewport.width,
      );
      await editFields.general
        .getByText("Shared across 2 environments.")
        .waitFor();
      await edit.getByText(/Partially primary in development/).waitFor();
      await screenshot("05-edit-instance");
      await screenshot("10-partially-primary");
      assert.equal(await edit.getByRole("button", { name: "Done" }).count(), 0);
      await focus(
        edit.getByRole("button", {
          name: "Edit endpoint default",
          exact: true,
        }),
      );
      await page.keyboard.press("Enter");
      editEndpoint = page.getByRole("dialog", { name: "Edit endpoint" });
      await editEndpoint.getByLabel("Endpoint name").fill("draft");
      await editEndpoint.getByRole("button", { name: "Save changes" }).click();
      await endpointTable(edit)
        .getByRole("button", { name: "Edit endpoint draft" })
        .waitFor();
      await edit
        .getByRole("button", { name: "Remove endpoint replica-1" })
        .click();
      assert.equal(
        await endpointTable(edit)
          .getByRole("button", { name: "Edit endpoint replica-1" })
          .count(),
        0,
      );
      assert.equal(writes.length, 0);
      await edit.getByRole("button", { name: "Cancel" }).click();
      await page.getByRole("button", { name: "Discard changes" }).click();
      details = page.getByRole("dialog", { name: "Postgres" });
      await details
        .getByRole("button", { name: "Edit endpoint default", exact: true })
        .waitFor();
      await details.getByRole("button", { name: "Done" }).click();

      await page
        .getByRole("button", { name: "View details for Archive" })
        .click();
      const archive = page.getByRole("dialog", { name: "Archive" });
      assert.equal(await archive.locator(".instance-metadata > p").count(), 0);
      await screenshot("11-no-description");
      await archive.getByRole("tab", { name: "Monitoring" }).click();
      await archive.getByText("No monitoring configured").waitFor();
      await screenshot("12-no-monitoring");
      await archive.getByRole("button", { name: "Done" }).click();
      addOverflowRows();
      await page.reload();
      await page
        .getByRole("button", { name: "View details for Postgres" })
        .click();
      const longDetails = page.getByRole("dialog", { name: "Postgres" });
      const scrollBody = longDetails.locator(".alauda-dialog-viewport");
      const header = await box(longDetails.locator(".alauda-dialog-header"));
      const footer = await box(longDetails.locator(".alauda-dialog-footer"));
      const scrollable = await scrollBody.evaluate((node) => ({
        height: node.scrollHeight - node.clientHeight,
        nested: [...node.querySelectorAll("*")].filter(
          (child) =>
            /^(auto|scroll)$/.test(getComputedStyle(child).overflowY) &&
            child.scrollHeight > child.clientHeight + 1,
        ).length,
      }));
      assert.ok(scrollable.height > 100);
      assert.equal(scrollable.nested, 0);
      if (viewport.width === 390) {
        assert.equal(
          await scrollBody.evaluate((node) => node.scrollWidth),
          (await box(scrollBody)).width,
        );
        assert.equal(
          await longDetails
            .locator(".alauda-table-scroll")
            .evaluate((node) => node.scrollWidth > node.clientWidth),
          true,
        );
      }
      const body = await box(scrollBody);
      await page.mouse.move(body.x + 80, body.y + body.height / 2);
      await page.mouse.wheel(0, 310);
      await page.waitForFunction(
        () =>
          document.querySelector(
            ".instance-details-dialog .alauda-dialog-viewport",
          ).scrollTop >= 250,
      );
      assert.deepEqual(
        await box(longDetails.locator(".alauda-dialog-header")),
        header,
      );
      assert.deepEqual(
        await box(longDetails.locator(".alauda-dialog-footer")),
        footer,
      );
      const editLower = longDetails.getByRole("button", {
        name: "Edit endpoint overflow-7",
        exact: true,
      });
      await focus(editLower);
      const scrollingPosition = await position(longDetails);
      await editLower.press("Enter");
      await editEndpoint.waitFor();
      const parent = page.locator(".instance-details-dialog");
      assert.deepEqual(await position(parent), scrollingPosition);
      for (let index = 0; index < 8; index++) {
        await page.keyboard.press("Tab");
        assert.equal(
          await editorPanel.evaluate((node) =>
            node.contains(document.activeElement),
          ),
          true,
        );
      }
      await page.keyboard.press("Escape");
      await editEndpoint.waitFor({ state: "hidden" });
      await currentFocus(page, editLower);
      assert.deepEqual(await position(parent), scrollingPosition);
      assert.equal(writes.length, 0);
      console.log(
        theme +
          " " +
          viewport.width +
          "×" +
          viewport.height +
          ": 12 states, modal stacking, focus and cancellation passed",
      );
      await page.close();
    }
  }
} finally {
  await browser.close();
  await new Promise((resolve) => server.close(resolve));
}
