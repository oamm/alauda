// Run with PLAYWRIGHT_PACKAGE_ROOT pointing to an installed Playwright package root.
import { createRequire } from "node:module";
import { spawn, spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(
  path.join(process.env.PLAYWRIGHT_PACKAGE_ROOT || root, "package.json"),
);
const { chromium } = require("playwright");
import fs from "node:fs/promises";
const out = path.join(root, ".artifacts/network-policy-review");
await fs.mkdir(out, { recursive: true });
const fixture = path.join(root, "web/.network-review.tsx");
const html = path.join(root, "web/.network-review.html");
await fs.writeFile(
  fixture,
  "import React from 'react';\nimport {createRoot} from 'react-dom/client';\nimport './src/index.css';\nimport './src/App.css';\nimport './src/components/ui/console.css';\nimport './src/components/ui/ui.css';\nimport {NetworkRuleDialog,PolicyEvaluatorDialog} from './src/components/NetworkSecurity';\nimport {Dialog,DialogContent,DialogHeader,DialogTitle,DialogBody,DialogFooter,FormField,SelectList,MultiSelect} from './src/components/ui';\nconst selection=()=> <Dialog open><DialogContent><DialogHeader><DialogTitle>Shared selection fixture</DialogTitle></DialogHeader><DialogBody><FormField label=\"Long selection\"><SelectList value=\"0\" options={Array.from({length:60},(_,i)=>({value:String(i),content:'Option '+i}))} onChange={()=>{}}/></FormField><MultiSelect aria-label=\"Many choices\" options={Array.from({length:60},(_,i)=>({value:String(i),label:'Choice '+i}))} value={[]} onValueChange={()=>{}}/></DialogBody><DialogFooter>Fixture actions</DialogFooter></DialogContent></Dialog>;\nconst catalog={environments:[{id:'prod',key:'prod',name:'Production',enabled:true},{id:'dev',key:'dev',name:'dev',enabled:true}],services:[{id:'redis',name:'Redis'}]};\nconst connection={host:'creative-sunfish-19514.upstash.io',port:6379,protocol:'https',environmentId:'prod',serviceId:'redis',executionSource:'Core'};\nconst rule={id:'redis-rule',name:'Redis',action:'Allow',destinationType:'Hostname',destination:connection.host,ports:'6379',protocol:'redis',environmentId:'*',serviceId:'redis',executionSource:'Core',enabled:true,expiresAtUtc:'2027-05-03T14:35:00Z'};\ncreateRoot(document.getElementById('root')!).render(location.search.includes('selection')?selection():location.search.includes('redis-preview')?<NetworkRuleDialog mode=\"edit\" catalog={catalog} initial={{...rule, environmentId:'dev', serviceId:'*', expiresAtUtc:undefined}} onClose={()=>{}} onSaved={()=>{}}/>:location.search.includes('editor')?<NetworkRuleDialog mode=\"edit\" catalog={catalog} initial={rule} onClose={()=>{}} onSaved={()=>{}}/>:<PolicyEvaluatorDialog catalog={catalog} initial={connection} onClose={()=>{}}/>);\n\n",
);
await fs.writeFile(
  html,
  '<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="root"></div><script type="module" src="/.network-review.tsx"></script></body></html>\n',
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
let browser;
try {
  for (let i = 0; i < 50; i++) {
    try {
      if ((await fetch("http://127.0.0.1:4187")).ok) break;
    } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }

  browser = await chromium.launch({
    headless: true,
    ...(process.env.PLAYWRIGHT_EXECUTABLE_PATH
      ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH }
      : {}),
  });
  const page = await browser.newPage({
    viewport: { width: 1440, height: 980 },
  });
  page.on("pageerror", (e) => console.error(e.message));
  await page.route("**/api/**", (route) =>
    route.fulfill({
      json: route.request().url().endsWith("/evaluate")
        ? {
            decision: "Indeterminate",
            evaluationPhase: "Static",
            recommendedResolution:
              "Review candidate redis: Protocol expects redis; requested https. Runtime DNS evidence is still required.",
            staticPolicyMatch: "Not matched",
            effectiveAuthorization: "Pending runtime validation",
            reasonCode: "ResolutionRequired",
            message:
              "Runtime DNS validation is required. Review the protocol mismatch before running the check.",
            policyVersion: "42",
            executionSource: "Core",
            networkConnectivity: "NotTested",
            destination: { host: "creative-sunfish-19514.upstash.io" },
            ruleDiagnostics: [
              {
                ruleId: "redis",
                ruleName: "redis",
                action: "Allow",
                matched: false,
                attributes: [
                  {
                    attribute: "Destination",
                    status: "Matched",
                    expected: "creative-sunfish-19514.upstash.io",
                    requested: "creative-sunfish-19514.upstash.io",
                  },
                  {
                    attribute: "Protocol",
                    status: "Mismatch",
                    expected: "redis",
                    requested: "https",
                  },
                ],
              },
            ],
            pendingRuntimeValidations: [
              "Resolve and validate every address",
              "Validate current policy, connected peer and TLS",
            ],
            trace: Array.from({ length: 11 }, (_, i) => ({
              layer: [
                "Execution source constraints",
                "Protected destinations",
                "External deployment restrictions",
                "Explicit Deny rules",
                "Managed network eligibility",
                "Public hostname eligibility",
                "Explicit Allow rules",
                "Inherited grants",
                "Default policy",
                "DNS evidence",
                "Executor restrictions",
              ][i],
              status: "Indeterminate",
              message:
                "Runtime evidence is required. Every returned address must pass mandatory restrictions before a pinned connection is established.",
            })),
          }
        : route.request().url().includes("/health/checks?")
          ? {
              items: [
                {
                  id: "one",
                  name: "Redis TLS",
                  instance: "redis-1",
                  environment: "Production",
                },
                {
                  id: "two",
                  name: "Redis TLS",
                  instance: "redis-2",
                  environment: "Production",
                },
              ],
              total: 2,
            }
          : { items: [], warnings: [] },
    }),
  );
  for (const theme of ["light", "dark"]) {
    for (const mode of ["editor", "evaluator"]) {
      await page.goto("http://127.0.0.1:4187/.network-review.html?" + mode);
      await page.evaluate(
        (theme) => document.documentElement.setAttribute("data-theme", theme),
        theme,
      );
      await page.getByRole("dialog").waitFor();
      if (mode === "evaluator")
        await page.getByLabel("Saved health check").waitFor({ timeout: 3000 });
      if (mode === "evaluator")
        await page
          .getByRole("button", { name: "Evaluate policy", exact: true })
          .click();

      await page.waitForTimeout(350);
      await page.screenshot({ path: out + "/" + mode + "-" + theme + ".png" });
      console.log(
        theme,
        mode,
        await page.evaluate(() => ({
          dialog: document
            .querySelector("[role=dialog]")
            .getBoundingClientRect()
            .toJSON(),
          scrolls: [...document.querySelectorAll("[role=dialog] *")]
            .filter(
              (e) =>
                getComputedStyle(e).overflowY.match(/auto|scroll/) &&
                e.scrollHeight > e.clientHeight + 2,
            )
            .map((e) => ({
              class: e.className,
              h: e.clientHeight,
              total: e.scrollHeight,
            })),
          overflow: document.documentElement.scrollWidth > innerWidth,
        })),
      );
    }
  }

  for (const size of [
    { width: 1440, height: 900 },
    { width: 1366, height: 768 },
    { width: 720, height: 450 }, // Effective CSS viewport of a 1440 x 900 desktop at 200% zoom.
    { width: 390, height: 844 },
  ]) {
    await page.setViewportSize(size);
    for (const mode of ["editor", "evaluator"]) {
      await page.goto("http://127.0.0.1:4187/.network-review.html?" + mode);
      if (mode === "evaluator")
        await page
          .getByRole("button", { name: "Evaluate policy", exact: true })
          .click();
      await page.waitForTimeout(150);
      const metrics = await page.evaluate(() => ({
        overflow: document.documentElement.scrollWidth > innerWidth,
        scrolls: [...document.querySelectorAll("[role=dialog] *")].filter(
          (e) =>
            getComputedStyle(e).overflowY.match(/auto|scroll/) &&
            e.scrollHeight > e.clientHeight + 2,
        ).length,
        footer:
          document
            .querySelector(".alauda-dialog-footer")
            .getBoundingClientRect().bottom <= innerHeight,
        form: document
          .querySelector(".admin-evaluator > section")
          ?.getBoundingClientRect().top,
      }));
      if (mode === "evaluator" && size.width >= 960 && size.height >= 720) {
        const fits = await page
          .getByRole("button", { name: "Evaluate policy", exact: true })
          .evaluate(
            (e) =>
              e.getBoundingClientRect().bottom <
              document
                .querySelector(".alauda-dialog-footer")
                .getBoundingClientRect().top,
          );
        if (!fits) throw Error("Evaluation form clipped");
      }
      if (metrics.overflow || !metrics.footer || metrics.scrolls > 1)
        throw Error(JSON.stringify({ size, mode, metrics }));
      if (mode === "evaluator" && size.width >= 960 && size.height >= 720) {
        await page
          .locator(".network-evaluation-scroll .alauda-scroll-viewport")
          .evaluate((e) => (e.scrollTop = 500));
        const top = await page
          .locator(".admin-evaluator > section")
          .evaluate((e) => e.getBoundingClientRect().top);
        if (top !== metrics.form)
          throw Error("Configuration moved with results");
      }
      console.log("PASS responsive layout", size, mode, metrics);
    }
  }
  await page.setViewportSize({ width: 1440, height: 980 });
  await page.goto("http://127.0.0.1:4187/.network-review.html?editor");
  // Exercise the editor's native, top-layer picker as well as the portalled lists.
  const protocol = page.getByRole("combobox", {name: "Protocol", exact: true});
  const compactPicker = await page.addStyleTag({content: ".alauda-select::picker(select) { max-height: 100px }"});
  await protocol.click();
  const firstOption = protocol.locator("option").first();
  const pickerPoint = await protocol.evaluate(select => {
    for (const option of select.options) {
      const rect = option.getBoundingClientRect();
      const x = rect.left + rect.width / 2, y = rect.top + rect.height / 2;
      if (document.elementFromPoint(x, y) === option) return {x, y};
    }
    throw Error("Protocol picker did not expose a visible option");
  });
  await page.mouse.move(pickerPoint.x, pickerPoint.y);
  await page.mouse.wheel(0, -600);
  await page.waitForTimeout(200);
  const initialTop = await firstOption.evaluate(o => o.getBoundingClientRect().top);
  for (let i = 0; i < 8; i++) await page.mouse.wheel(0, 6.5);
  await page.waitForFunction(({id, top}) => document.getElementById(id).options[0].getBoundingClientRect().top < top, {id: await protocol.getAttribute("id"), top: initialTop}, {timeout: 2500});
  await page.keyboard.press("Escape");
  await compactPicker.evaluate(style => style.remove());
  console.log("PASS editor protocol dropdown wheel and Escape");
  await page.getByRole("button", { name: "Open calendar" }).click();
  await page.getByRole("grid").waitFor();
  await page.screenshot({ path: out + "/expiration-calendar.png" });
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Clear expiration" }).click();
  if (await page.getByRole("button", { name: "Clear expiration" }).count())
    throw Error("Expiration did not clear");
  console.log("PASS calendar open, Escape, clear");
  await page.goto("http://127.0.0.1:4187/.network-review.html?selection");
  for (const label of ["Long selection", "Many choices"]) {
    const trigger = page.getByRole("button", {name: label, exact: true}).or(page.getByRole("combobox", {name: label, exact: true}));
    await trigger.click();
    const menu = page.locator(".alauda-options");
    await menu.waitFor();
    await menu.hover();
    await page.mouse.wheel(0, 500);
    await page.waitForTimeout(150);
    if (await menu.evaluate(e => e.scrollTop) <= 0) throw Error(label+" wheel scrolling failed inside modal");
    await page.keyboard.press("Escape");
    await menu.waitFor({state:"hidden"});
    await page.waitForFunction(element => element === document.activeElement, await trigger.elementHandle());
    console.log("PASS shared dropdown wheel and Escape", label);
  }
  const selectionTrigger = page.getByRole("combobox", {name:"Long selection"});
  await selectionTrigger.press("ArrowDown");
  await page.getByRole("listbox").waitFor();
  await selectionTrigger.press("End");
  if (await page.getByRole("option", {name:"Option 59",exact:true}).getAttribute("data-highlighted") !== "") throw Error("Keyboard navigation failed");
  await page.keyboard.press("Enter");
  await page.locator(".alauda-options").waitFor({state:"hidden"});
  console.log("PASS shared dropdown keyboard selection");

  await page.goto("http://127.0.0.1:4187/.network-review.html?redis-preview");
  await page.getByText("Service scope: All services in dev.", {exact:true}).waitFor();
  await page.getByText("Core health checks in dev may attempt Redis connections to creative-sunfish-19514.upstash.io:6379, subject to mandatory runtime security validation.", {exact:true}).waitFor();
  if (await page.getByText(/deployment has not authorized any destination networks|This rule covers all services/i).count()) throw Error("Retired warning remains in the Redis editor");
  console.log("PASS Redis scope and neutral preview");

  const navigation = await browser.newPage({viewport:{width:1440,height:900}});
  await navigation.addInitScript(() => {
    const original = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const url = new URL(input instanceof Request ? input.url : input, location.href);
      if (url.origin === location.origin && (url.pathname.startsWith("/api/") || url.pathname.startsWith("/registry.v1."))) {
        const {mockResponse} = await import("/src/test/fixtures.ts");
        return Response.json(mockResponse(url.pathname + url.search, init));
      }
      return original(input, init);
    };
  });
  await navigation.goto("http://127.0.0.1:4187/security?tab=evaluator");
  await navigation.waitForURL("**/network/policy-evaluator");
  const sections = navigation.getByRole("navigation", {name:"Network sections"});
  await sections.getByRole("link",{name:"Network policies"}).click();
  await navigation.getByRole("button",{name:"Create rule",exact:true}).waitFor();
  await navigation.getByRole("button",{name:"Evaluate policy",exact:true}).click();
  await navigation.getByRole("dialog",{name:"Evaluate network policy"}).waitFor();
  await navigation.keyboard.press("Escape");
  await navigation.getByRole("button",{name:"Security",exact:true}).click();
  const security = navigation.getByRole("navigation",{name:"Security sections"});
  await security.getByRole("link",{name:"Users",exact:true}).waitFor();
  if (await security.getByRole("link",{name:"Network policies"}).count()) throw Error("Network still appears under Security");
  console.log("PASS Network deep link, navigation, evaluator action and Security separation");
  await navigation.close();

} finally {
  await browser?.close();
  if (process.platform === "win32")
    spawnSync("taskkill", ["/pid", String(server.pid), "/t", "/f"], {
      windowsHide: true,
      stdio: "ignore",
    });
  else server.kill();
  await fs.rm(fixture, { force: true });
  await fs.rm(html, { force: true });
}
