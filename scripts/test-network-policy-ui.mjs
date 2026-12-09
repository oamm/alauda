// Run with PLAYWRIGHT_PACKAGE_ROOT pointing to an installed Playwright package root.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(
  path.join(process.env.PLAYWRIGHT_PACKAGE_ROOT || root, "package.json"),
);
const { chromium } = require("playwright");
const out = path.join(root, ".artifacts/network-policy-review/ux");
const fixture = path.join(root, "web/.network-review.tsx");
const html = path.join(root, "web/.network-review.html");
const origin = "http://127.0.0.1:4187";
await fs.mkdir(out, { recursive: true });
await fs.writeFile(
  fixture,
  "import React from 'react';\n" +
    "import {createRoot} from 'react-dom/client';\n" +
    "import './src/index.css';\nimport './src/App.css';\nimport './src/components/ui/console.css';\nimport './src/components/ui/ui.css';\nimport './src/components/ui/status-indicator.css';\n" +
    "import {NetworkRuleDialog,PolicyEvaluatorDialog} from './src/components/NetworkSecurity';\n" +
    "import {Dialog,DialogContent,DialogHeader,DialogTitle,DialogBody,DialogFooter,FormField,SelectList,MultiSelect} from './src/components/ui';\n" +
    "const selection = <Dialog open><DialogContent><DialogHeader><DialogTitle>Shared selection fixture</DialogTitle></DialogHeader><DialogBody>" +
    "<FormField label='Long selection'><SelectList value='0' options={Array.from({length:60},(_,i)=>({value:String(i),content:'Option '+i}))} onChange={()=>{}}/></FormField>" +
    "<MultiSelect aria-label='Many choices' options={Array.from({length:60},(_,i)=>({value:String(i),label:'Choice '+i}))} value={[]} onValueChange={()=>{}}/>" +
    "</DialogBody><DialogFooter>Fixture actions</DialogFooter></DialogContent></Dialog>;\n" +
    "const catalog={environments:[{id:'stg',key:'stg',name:'Staging',enabled:true}],services:[{id:'redis',name:'Redis',displayName:'Redis'}]};\n" +
    "const connection={host:'redis.example.test',port:6379,protocol:'redis',environmentId:'stg',serviceId:'redis',executionSource:'Core'};\n" +
    "const rule={id:'redis-rule',version:4,name:'Allow Staging Redis',action:'Allow',destinationType:'Hostname',destination:connection.host,ports:'6379',protocol:'redis',environmentId:'stg',serviceId:'*',executionSource:'Core',enabled:true,justification:'Monitor the Staging Redis service.',legacyPublicOnly:true};\n" +
    "const view = new URLSearchParams(location.search).get('view');\n" +
    "if (view === 'dark') document.documentElement.dataset.theme = 'dark';\n" +
    "createRoot(document.getElementById('root')!).render(view === 'selection' ? selection : view === 'evaluator' ? <PolicyEvaluatorDialog catalog={catalog} initial={connection} onClose={()=>{}}/> : <NetworkRuleDialog mode={view === 'create' ? 'create' : 'edit'} catalog={catalog} initial={view === 'create' ? undefined : rule} onClose={()=>{}} onSaved={()=>{}}/>);\n",
);
await fs.writeFile(
  html,
  '<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="root"></div><script type="module" src="/.network-review.tsx"></script></body></html>',
);
const server = spawn(
  process.platform === "win32" ? "cmd.exe" : "npm",
  process.platform === "win32"
    ? [
        "/d",
        "/s",
        "/c",
        "npm run dev -- --host 127.0.0.1 --port 4187 --strictPort",
      ]
    : [
        "run",
        "dev",
        "--",
        "--host",
        "127.0.0.1",
        "--port",
        "4187",
        "--strictPort",
      ],
  { cwd: path.join(root, "web"), windowsHide: true, stdio: "ignore" },
);
const errors = [];
let browser;
try {
  for (let attempt = 0; attempt < 50; attempt++) {
    if (
      await fetch(origin).then(
        (response) => response.ok,
        () => false,
      )
    )
      break;
    if (attempt === 49) throw Error("Browser fixture did not start");
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
  browser = await chromium.launch({
    headless: true,
    ...(process.env.PLAYWRIGHT_EXECUTABLE_PATH
      ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH }
      : {}),
  });
  const outcomes = {
    allow: [
      "MatchingAllow",
      "Draft Allow policy matches",
      "Indeterminate",
      "ResolutionRequired",
    ],
    deny: ["ExplicitDeny", "Explicitly denied", "Denied", "ExplicitDenyRule"],
    missing: [
      "NoMatchingAllow",
      "No matching authorization",
      "Denied",
      "NoMatchingAllowRule",
    ],
    dns: [
      "AddressEvidenceRequired",
      "Runtime validation required",
      "Indeterminate",
      "ResolutionRequired",
    ],
  };
  let evaluated;
  let outcome = "allow";
  async function prepare(page) {
    page.on("pageerror", (error) => errors.push(error.message));
    await page.route("**/api/**", async (route) => {
      const request = route.request();
      if (request.url().endsWith("/evaluate")) {
        evaluated = request.postDataJSON();
        const [staticOutcome, , decision, reasonCode] = outcomes[outcome];
        return route.fulfill({
          json: {
            staticOutcome,
            decision,
            reasonCode,
            hypothetical: Boolean(evaluated.candidateRule),
            draftMatched:
              outcome === "allow" && Boolean(evaluated.candidateRule),
            message:
              outcome === "missing"
                ? "No active policy allows this destination."
                : "Policy snapshot evaluated.",
            evaluatedAtUtc: "2026-12-08T19:32:00Z",
            policyVersion: "42",
            evaluationPhase: "Static",
            executionSource: "Core",
            networkConnectivity: "NotTested",
            destination: {
              host: evaluated.host,
              port: evaluated.port,
              protocol: evaluated.protocol,
            },
            candidateRuleName: outcome === "allow" ? "Règle Redis" : undefined,
            matchedRuleName: outcome === "deny" ? "Block Redis" : undefined,
            trace: [
              {
                layer: "Protected destinations",
                status: "Indeterminate",
                message: "Validate resolved addresses",
                origin: "System",
              },
            ],
          },
        });
      }
      assert(["GET", "POST"].includes(request.method()));
      assert(
        !request.url().endsWith("/redis-rule"),
        "evaluate changed the persisted rule",
      );
      return route.fulfill({ json: { warnings: [], items: [], total: 0 } });
    });
  }

  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    permissions: ["clipboard-read", "clipboard-write"],
  });
  const page = await context.newPage();
  await prepare(page);
  const screenshot = (name) =>
    page.screenshot({
      path: path.join(out, name + ".png"),
      animations: "disabled",
    });
  async function open(view = "editor") {
    await page.goto(origin + "/.network-review.html?view=" + view);
    await page.getByRole("dialog").waitFor();
  }
  const evaluateButton = () =>
    page.getByRole("button", { name: "Evaluate", exact: true });
  async function chooseRepresentativeService() {
    await page
      .getByRole("group", { name: "Representative connection" })
      .getByRole("combobox", { name: "Service", exact: true })
      .selectOption("redis");
  }
  async function assertModalLayout(stacked, width, height) {
    const box = await page.getByRole("dialog").boundingBox();
    const form = await page
      .locator(".network-rule-configuration")
      .boundingBox();
    const preview = await page.locator(".network-rule-sidebar").boundingBox();
    const footer = await page.locator(".alauda-dialog-footer").boundingBox();
    const scroll = await page.locator(".alauda-dialog-scroll").boundingBox();
    assert(
      box.x >= 0 &&
        box.y >= 0 &&
        box.x + box.width <= width &&
        box.y + box.height <= height,
      "modal fits viewport",
    );
    assert(
      scroll.y + scroll.height <= footer.y + 2 &&
        footer.y + footer.height <= height,
      "footer never obscures body",
    );
    if (stacked)
      assert(
        preview.y > form.y && Math.abs(form.x - preview.x) < 2,
        "columns stack",
      );
    else {
      assert(Math.abs(form.y - preview.y) < 3, "columns align");
      assert(
        form.width / (form.width + preview.width) > 0.52 &&
          form.width / (form.width + preview.width) < 0.55,
        "balanced columns",
      );
    }
  }
  await open();
  await assertModalLayout(false, 1440, 900);
  await page.getByRole("heading", { name: "Additional settings" }).waitFor();
  assert.equal(await page.getByRole("table").count(), 0);
  assert.equal(
    await page.getByRole("button", { name: "Download TXT" }).count(),
    0,
  );
  assert.equal(
    await page.locator(".alauda-dialog-footer").getByRole("button").count(),
    2,
  );
  assert.equal(await page.locator(".network-rule-dialog details").count(), 0);
  await page
    .getByText("This migrated rule retains its public address scope.")
    .waitFor();
  await screenshot("editor-1440-empty-light");

  await chooseRepresentativeService();
  for (const kind of Object.keys(outcomes)) {
    outcome = kind;
    await page
      .getByRole("textbox", { name: "Rule name" })
      .fill("Unsaved rule " + kind);
    await evaluateButton().click();
    const title = outcomes[kind][1];
    await page.getByRole("heading", { name: title, exact: true }).waitFor();
    assert.equal(evaluated.replaceRuleId, "redis-rule");
    assert.equal(evaluated.candidateRule.name, "Unsaved rule " + kind);
    assert.equal(evaluated.serviceId, "redis");
    assert.equal(
      await page
        .getByRole("heading", { name: "Connection authorized", exact: true })
        .count(),
      0,
    );
    if (kind === "deny" || kind === "missing")
      assert.equal(await page.getByText("Pending", { exact: true }).count(), 0);
    const actionsBox = await page
      .locator(".network-diagnostic-actions")
      .boundingBox();
    const footerBox = await page.locator(".alauda-dialog-footer").boundingBox();
    assert(
      actionsBox.y + actionsBox.height <= footerBox.y + 1,
      "desktop diagnostic actions fit above the footer",
    );
    await screenshot("editor-1440-" + kind + "-light");
  }
  await page.getByRole("button", { name: "Copy summary" }).click();
  await page.getByText("Evaluation summary copied.").waitFor();
  const copied = await page.evaluate(() => navigator.clipboard.readText());
  assert.match(copied, /Destination: redis.example.test/);
  assert.match(copied, /Policy revision: 42/);
  const downloadPromise = page.waitForEvent("download");
  await page.getByRole("button", { name: "Download TXT" }).click();
  const download = await downloadPromise;
  assert.equal(
    download.suggestedFilename(),
    "alauda-network-evaluation-20261208T193200Z.txt",
  );
  const report = await fs.readFile(await download.path(), "utf8");
  assert.match(report, /Draft evaluation — unsaved changes/);
  assert.match(report, /Unsaved rule dns/);
  assert.match(report, /Policy revision: 42/);
  assert.match(report, /No DNS lookup or network connection was attempted/);
  assert.match(report, /Protected destinations/);
  await page.getByRole("button", { name: "View details" }).click();
  await page
    .getByRole("heading", { name: "Technical diagnostic report" })
    .waitFor();
  assert.equal(await page.getByRole("dialog").count(), 1);
  assert.equal(
    await page
      .getByRole("heading", { name: "Technical diagnostic report" })
      .evaluate((node) => node === document.activeElement),
    true,
  );
  await screenshot("editor-1440-technical-report-light");
  await page.getByLabel("Policy evaluation trace").scrollIntoViewIfNeeded();
  await screenshot("editor-1440-technical-trace-light");
  await page.getByRole("button", { name: "Back to result" }).click();
  assert.equal(
    await page
      .getByRole("button", { name: "View details" })
      .evaluate((node) => node === document.activeElement),
    true,
  );
  await page.getByRole("textbox", { name: "Rule name" }).fill("Newer draft");
  assert.equal(
    await page.getByRole("button", { name: "Download TXT" }).count(),
    0,
  );
  console.log(
    "PASS editor draft snapshots, four outcomes, copy, TXT, report focus and invalidation",
  );

  await open("evaluator");
  const connection = await page
    .getByRole("region", { name: "Connection configuration" })
    .boundingBox();
  const result = await page
    .getByRole("region", { name: "Evaluation result" })
    .boundingBox();
  assert(result.y > connection.y && Math.abs(result.x - connection.x) < 2);
  outcome = "allow";
  await page.getByRole("button", { name: "Evaluate policy" }).click();
  await page
    .getByRole("heading", { name: "Matching Allow policy found" })
    .waitFor();
  assert.equal("candidateRule" in evaluated, false);
  await screenshot("standalone-1440-allow-light");

  await page.setViewportSize({ width: 1366, height: 768 });
  await open("dark");
  await assertModalLayout(false, 1366, 768);
  await chooseRepresentativeService();
  outcome = "deny";
  await evaluateButton().click();
  await page.getByRole("heading", { name: "Explicitly denied" }).waitFor();
  await screenshot("editor-1366-deny-dark");
  await page.setViewportSize({ width: 1024, height: 768 });
  await open();
  await assertModalLayout(false, 1024, 768);
  await screenshot("editor-1024-empty-light");
  await page.setViewportSize({ width: 390, height: 844 });
  await open("dark");
  await assertModalLayout(true, 390, 844);
  await screenshot("editor-390-configuration-dark");
  await chooseRepresentativeService();
  outcome = "allow";
  await evaluateButton().click();
  await page
    .getByRole("heading", { name: "Draft Allow policy matches" })
    .waitFor();
  await page
    .getByRole("button", { name: "Download TXT" })
    .scrollIntoViewIfNeeded();
  for (const action of await page
    .locator(".network-diagnostic-actions button")
    .all()) {
    assert(
      (await action.boundingBox()).height >= 44,
      "narrow diagnostic actions fit their label and icon",
    );
  }
  await screenshot("editor-390-allow-dark");
  await page.setViewportSize({ width: 1366, height: 768 });
  await open("create");
  await screenshot("editor-1366-create-light");
  const zoomContext = await browser.newContext({
    viewport: { width: 1093, height: 614 },
    deviceScaleFactor: 1.25,
  });
  const zoom = await zoomContext.newPage();
  await prepare(zoom);
  await zoom.goto(origin + "/.network-review.html");
  await zoom.getByRole("dialog").waitFor();
  const zoomFooter = await zoom.locator(".alauda-dialog-footer").boundingBox();
  assert(zoomFooter.y + zoomFooter.height <= 614);
  await zoom.screenshot({
    path: path.join(out, "editor-125-percent-light.png"),
    animations: "disabled",
  });
  await zoomContext.close();
  console.log(
    "PASS 1440×900, 1366×768, 1024×768, 390×844 and 125% zoom-equivalent viewport",
  );

  await open();
  const protocol = page.getByRole("combobox", {
    name: "Protocol",
    exact: true,
  });
  const pickerStyle = await page.addStyleTag({
    content: ".alauda-select::picker(select) { max-height: 100px }",
  });
  await protocol.click();
  const firstOption = protocol.locator("option").first();
  const pickerPoint = await protocol.evaluate((select) => {
    for (const option of select.options) {
      const bounds = option.getBoundingClientRect();
      const x = bounds.left + bounds.width / 2;
      const y = bounds.top + bounds.height / 2;
      if (document.elementFromPoint(x, y) === option) return { x, y };
    }
    throw Error("Protocol picker did not expose a visible option");
  });
  await page.mouse.move(pickerPoint.x, pickerPoint.y);
  await page.mouse.wheel(0, -600);
  await page.waitForTimeout(160);
  const initialTop = await firstOption.evaluate(
    (option) => option.getBoundingClientRect().top,
  );
  for (let i = 0; i < 8; i++) await page.mouse.wheel(0, 6.5);
  await page.waitForFunction(
    ({ id, top }) =>
      document.getElementById(id).options[0].getBoundingClientRect().top < top,
    { id: await protocol.getAttribute("id"), top: initialTop },
    { timeout: 2500 },
  );
  await page.keyboard.press("Escape");
  await pickerStyle.evaluate((sheet) => sheet.remove());
  assert.equal(await protocol.inputValue(), "redis");
  await page.getByRole("button", { name: "Open calendar" }).click();
  await page.getByRole("grid").waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("grid").waitFor({ state: "hidden" });
  await open("selection");
  for (const label of ["Long selection", "Many choices"]) {
    const trigger = page
      .getByRole("button", { name: label, exact: true })
      .or(page.getByRole("combobox", { name: label, exact: true }));
    await trigger.click();
    const menu = page.locator(".alauda-picker-viewport");
    await menu.hover();
    await page.mouse.wheel(0, 500);
    await page.waitForFunction(
      () => document.querySelector(".alauda-picker-viewport").scrollTop > 0,
    );
    await page.keyboard.press("Escape");
    await menu.waitFor({ state: "hidden" });
    await page.waitForFunction(
      (element) => element === document.activeElement,
      await trigger.elementHandle(),
    );
  }
  const selectionTrigger = page.getByRole("combobox", {
    name: "Long selection",
  });
  await selectionTrigger.press("ArrowDown");
  await page.getByRole("listbox").waitFor();
  await selectionTrigger.press("End");
  assert.equal(
    await page
      .getByRole("option", { name: "Option 59", exact: true })
      .getAttribute("data-highlighted"),
    "",
  );
  await page.keyboard.press("Enter");
  await page.locator(".alauda-options").waitFor({ state: "hidden" });
  console.log(
    "PASS mouse wheel, keyboard, Escape and focus in native and shared selectors",
  );

  const navigation = await browser.newPage({
    viewport: { width: 1440, height: 900 },
  });
  await navigation.addInitScript(() => {
    const original = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const url = new URL(
        input instanceof Request ? input.url : input,
        location.href,
      );
      if (
        url.origin === location.origin &&
        (url.pathname.startsWith("/api/") ||
          url.pathname.startsWith("/registry.v1."))
      ) {
        const { mockResponse } = await import("/src/test/fixtures.ts");
        return Response.json(mockResponse(url.pathname + url.search, init));
      }
      return original(input, init);
    };
  });
  await navigation.goto(origin + "/security?tab=evaluator");
  await navigation.waitForURL("**/network/policy-evaluator");
  await navigation
    .getByRole("heading", { name: "Connection configuration" })
    .waitFor();
  await navigation.screenshot({
    path: path.join(out, "dedicated-evaluator-1440-light.png"),
    animations: "disabled",
  });
  const sections = navigation.getByRole("navigation", {
    name: "Network sections",
  });
  await sections.getByRole("link", { name: "Network policies" }).click();
  await navigation
    .getByRole("button", { name: "Create rule", exact: true })
    .waitFor();
  await navigation
    .getByRole("button", { name: "Evaluate policy", exact: true })
    .click();
  await navigation
    .getByRole("dialog", { name: "Evaluate network policy" })
    .waitFor();
  await navigation.keyboard.press("Escape");
  console.log(
    "PASS dedicated evaluator deep link and existing modal entry point",
  );
  assert.deepEqual(errors, []);
} finally {
  await browser?.close();
  if (process.platform === "win32" && server.pid) {
    spawnSync("taskkill", ["/pid", String(server.pid), "/t", "/f"], {
      windowsHide: true,
      stdio: "ignore",
    });
  } else server.kill();
  await fs.rm(fixture, { force: true });
  await fs.rm(html, { force: true });
}
