import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NetworkRuleDialog, PolicyEvaluator, SecurityAdministration } from "./NetworkSecurity";
import { SettingsWorkspace } from "./SettingsWorkspace";
import { restRequest } from "../api";
import { StatusAdministration } from "./StatusPublication";

vi.mock("../api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

const api = vi.mocked(restRequest);
const catalog = {
  environments: [
    {
      id: "development",
      key: "development",
      name: "Development",
      enabled: true,
    },
  ],
  services: [{ id: "postgres", name: "postgres", displayName: "Postgres" }],
};
const networkConfiguration = {
  defaultAction: "Deny",
  policyVersion: "4",
  canConfigure: true,
  protectedDestinations: "Enforced",
  deploymentBoundary: {
    status: "Enforced",
    origin: "Core deployment configuration",
    key: "health.allowedNetworks",
    networks: ["192.0.2.0/24"],
    boundaryOnly: true,
    executionSource: "Core",
  },
};
const policy = {
  datasetKey: "health-executions",
  name: "Health executions",
  retentionHours: 720,
  cleanupStrategy: "AggregateAndPurge",
  protection: "Current health is protected.",
  version: 1,
  cleanupEnabled: false,
};

beforeEach(() => {
  api.mockReset();
});
afterEach(() => window.history.replaceState({}, "", "/"));

it("paginates and filters network policies on the server", async () => {
  window.history.replaceState({}, "", "/security?tab=network");
  api.mockImplementation(
    async (path) =>
      (path.endsWith("/configuration")
        ? networkConfiguration
        : path.includes("blocked-destinations")
          ? { items: [], nextPageToken: "" }
          : {
              items: [
                {
                  id: "system",
                  name: "Protected",
                  destination: "Metadata",
                  ports: "*",
                  action: "Deny",
                  origin: "System",
                  enabled: true,
                  isSystemManaged: true,
                  environmentId: "*",
                  executionSource: "*",
                },
              ],
              allowRules: 0,
              denyRules: 1,
              blockedAttempts: 3,
              nextPageToken: "25",
            }) as never,
  );
  render(<SecurityAdministration catalog={catalog} />);
  await screen.findByRole("table", { name: "Outbound network policies" });
  expect(
    screen.getByRole("link", { name: "Network policies" }),
  ).toHaveAttribute("aria-current", "page");
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  await waitFor(() =>
    expect(
      api.mock.calls.some((args) => args[0].includes("pageToken=25")),
    ).toBe(true),
  );
  fireEvent.change(screen.getByLabelText("Search"), {
    target: { value: "metadata" },
  });
  await waitFor(() =>
    expect(
      api.mock.calls.some(
        (args) =>
          args[0].includes("search=metadata") && !args[0].includes("pageToken"),
      ),
    ).toBe(true),
  );
});

it("stages additional filters and preserves explicit all-source scope when applying and clearing chips", async () => {
  window.history.replaceState({}, "", "/security/network-policies");
  api.mockImplementation(async (path) =>
    path.endsWith("/configuration")
      ? networkConfiguration
      : { items: [], nextPageToken: "" },
  );
  render(<SecurityAdministration catalog={catalog} />);
  const getQueries = () =>
    api.mock.calls
      .map(([path]) => new URL(path, window.location.origin))
      .filter(
        (url) =>
          url.pathname.endsWith("/network-policies") &&
          url.searchParams.has("summary"),
      );
  fireEvent.click(await screen.findByRole("button", { name: "Filters" }));
  let popover = within(
    screen.getByRole("dialog", { name: "Additional rule filters" }),
  );
  fireEvent.change(popover.getByLabelText("Execution source"), {
    target: { value: "*" },
  });
  expect(getQueries().some((url) => url.searchParams.has("source"))).toBe(
    false,
  );
  fireEvent.click(popover.getByRole("button", { name: "Apply" }));
  await waitFor(() =>
    expect(getQueries().slice(-1)[0]?.searchParams.get("source")).toBe("*"),
  );
  fireEvent.click(screen.getByRole("button", { name: "Filters (1)" }));
  popover = within(
    screen.getByRole("dialog", { name: "Additional rule filters" }),
  );
  fireEvent.click(popover.getByRole("button", { name: "Reset" }));
  expect(popover.getByLabelText("Execution source")).toHaveValue("");
  fireEvent.keyDown(popover.getByLabelText("Execution source"), {
    key: "Escape",
  });
  expect(
    await screen.findByRole("button", {
      name: "Remove Execution source filter",
    }),
  ).toBeVisible();
  fireEvent.click(
    screen.getByRole("button", { name: "Remove Execution source filter" }),
  );
  await waitFor(() =>
    expect(getQueries().slice(-1)[0]?.searchParams.has("source")).toBe(false),
  );
  expect(
    screen.queryByRole("button", { name: "Clear all" }),
  ).not.toBeInTheDocument();
});

it("distinguishes unavailable configuration and activity from confirmed empty results", async () => {
  window.history.replaceState({}, "", "/security/network-policies");
  api.mockImplementation(async (path) => {
    if (
      path.endsWith("/configuration") ||
      path.includes("blocked-destinations")
    )
      throw new Error("Fixture unavailable");
    return { items: [], nextPageToken: "", policyVersion: "4" };
  });
  render(<SecurityAdministration catalog={catalog} />);
  expect(await screen.findByText("Configuration unavailable")).toBeVisible();
  expect(screen.queryByText("Security enforced")).toBeNull();
  expect(screen.queryByText("No networks authorized")).toBeNull();
  expect(screen.queryByText("No blocked destinations")).toBeNull();
  expect(screen.queryByRole("button", { name: "Configure" })).toBeNull();
});

it("invalidates an evaluated decision when the destination changes", async () => {
  api.mockResolvedValue({
    decision: "Denied",
    reasonCode: "NoMatchingAllowRule",
    message: "No active policy allows this destination.",
    executionSource: "Core",
    networkConnectivity: "NotTested",
  });
  render(
    <PolicyEvaluator
      catalog={catalog}
      initial={{
        host: "192.0.2.10",
        port: 5432,
        protocol: "postgres",
        environmentId: "development",
        serviceId: "postgres",
        executionSource: "Core",
      }}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Evaluate policy" }));
  expect(await screen.findByText("Not tested")).toBeVisible();
  fireEvent.click(screen.getByText("Technical details"));
  expect(screen.getByText("NoMatchingAllowRule")).toBeVisible();
  fireEvent.change(screen.getByRole("textbox", { name: "Destination" }), {
    target: { value: "192.0.2.11" },
  });
  expect(screen.queryByText("NoMatchingAllowRule")).not.toBeInTheDocument();
  expect(api).toHaveBeenCalledTimes(1);
});

it("opens the integrated evaluator from a legacy URL and redirects to Network policies", async () => {
  window.history.replaceState({}, "", "/security/policy-evaluator");
  api.mockImplementation(async (path) =>
    path.endsWith("/configuration")
      ? networkConfiguration
      : { items: [], nextPageToken: "" },
  );
  render(<SecurityAdministration catalog={catalog} />);
  const dialog = await screen.findByRole("dialog", {
    name: "Evaluate network policy",
  });
  expect(window.location.pathname).toBe("/security/network-policies");
  expect(
    screen.queryByRole("link", { name: "Policy evaluator" }),
  ).not.toBeInTheDocument();
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Close" }),
  );
  expect(window.location.search).toBe("");
});

it("requires explicit confirmation to save Default allow", async () => {
  window.history.replaceState({}, "", "/security/network-policies");
  let state = networkConfiguration;
  api.mockImplementation(async (path, options) => {
    if (!path.endsWith("/configuration"))
      return { items: [], nextPageToken: "" };
    if (options?.method === "PUT") {
      expect(JSON.parse(String(options.body))).toEqual({
        defaultAction: "Allow",
        policyVersion: "4",
        confirmed: true,
      });
      state = { ...state, defaultAction: "Allow", policyVersion: "5" };
    }
    return state;
  });
  render(<SecurityAdministration catalog={catalog} />);
  fireEvent.click(
    await screen.findByRole("button", { name: "Configure" }),
  );
  const dialog = within(
    screen.getByRole("dialog", { name: "Configure default network policy" }),
  );
  fireEvent.click(dialog.getByRole("radio", { name: /Default allow/ }));
  expect(dialog.getByText("More permissive authorization")).toBeVisible();
  const save = dialog.getByRole("button", { name: "Save configuration" });
  expect(save).toBeDisabled();
  fireEvent.click(dialog.getByRole("checkbox"));
  fireEvent.click(save);
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(await screen.findAllByText("Default allow")).toHaveLength(2);
});

it("reviews a historical block using only connection fields and recommends the deployment boundary", async () => {
  window.history.replaceState({}, "", "/security/blocked-destinations");
  const input = {
    host: "192.0.2.10",
    port: 5432,
    protocol: "postgres",
    environmentId: "development",
    serviceId: "postgres",
    executionSource: "Core",
  };
  const blocked = {
    ...input,
    service: "Postgres",
    environment: "Development",
    reason: "DeploymentNetworkDenied",
    attempts: 3,
    policyVersion: "1",
    lastSeenUtc: "2026-12-06T22:00:00Z",
  };
  api.mockImplementation(async (path, options) => {
    if (path.endsWith("/configuration")) return networkConfiguration;
    if (path.endsWith("/evaluate")) {
      expect(JSON.parse(String(options?.body))).toEqual(input);
      return {
        destination: { host: input.host },
        decision: "Denied",
        reasonCode: "DeploymentNetworkDenied",
        policyOrigin: "Deployment",
        setting: "health.allowedNetworks",
        executionSource: "Core",
        trace: [
          {
            layer: "Deployment network boundary",
            status: "Denied",
            origin: "Deployment",
          },
          {
            layer: "Explicit Allow rules",
            status: "Not reached",
            origin: "Network policies",
          },
        ],
      };
    }
    return {
      items: path.includes("blocked-destinations") ? [blocked] : [],
      nextPageToken: "",
    };
  });
  render(<SecurityAdministration catalog={catalog} />);
  fireEvent.keyDown(
    await screen.findByRole("button", { name: "Actions for 192.0.2.10:5432" }),
    { key: "Enter" },
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Review" }));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Evaluate network policy" }),
  );
  expect(dialog.getByLabelText("Destination")).toHaveValue(input.host);
  fireEvent.click(dialog.getByRole("button", { name: "Evaluate policy" }));
  expect(await dialog.findByText("Not reached")).toBeVisible();
  expect(
    dialog.queryByRole("button", { name: "Create Allow rule" }),
  ).not.toBeInTheDocument();
  fireEvent.click(
    dialog.getByRole("button", { name: "View deployment configuration" }),
  );
  expect(screen.getAllByRole("dialog")).toHaveLength(1);
  expect(
    screen.getByRole("dialog", { name: "Deployment network boundary" }),
  ).toBeVisible();
});

it("uses a non-destructive preview and independently confirms a retention reduction", async () => {
  api.mockImplementation(async (path, init) => {
    if (path.endsWith("/preview"))
      return {
        current: policy,
        eligibleRecords: 500,
        protectedRecords: 2,
        pendingAggregation: 500,
        cutoffUtc: "2026-11-20T00:00:00Z",
      } as never;
    if (init?.method === "PUT") return policy as never;
    if (path.endsWith("/retention")) return { items: [policy] } as never;
    if (path.endsWith("/schedule")) return { enabled: false } as never;
    return { items: [], status: "Idle" } as never;
  });
  render(<SettingsWorkspace />);
  fireEvent.click(screen.getByRole("link", { name: "Data retention" }));
  expect(
    await screen.findByRole("table", { name: "Retention policies" }),
  ).toBeInTheDocument();
  fireEvent.keyDown(
    screen.getByRole("button", { name: "Actions for Health executions" }),
    { key: "Enter" },
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Edit policy" }));
  const dialog = await screen.findByRole("dialog", {
    name: "Edit retention policy",
  });
  fireEvent.change(
    within(dialog).getByRole("spinbutton", { name: "Retention period" }),
    { target: { value: "15" } },
  );
  fireEvent.change(
    within(dialog).getByRole("textbox", { name: "Reason for change" }),
    { target: { value: "Review storage use" } },
  );
  fireEvent.click(within(dialog).getByRole("button", { name: "Save changes" }));
  const confirmation = await screen.findByRole("dialog", {
    name: "Reduce retention?",
  });
  expect(within(confirmation).getAllByText("500").length).toBeGreaterThan(0);
  expect(api.mock.calls.some(([, request]) => request?.method === "PUT")).toBe(
    false,
  );
  fireEvent.click(
    within(confirmation).getByRole("button", {
      name: "Confirm retention change",
    }),
  );
  await waitFor(() =>
    expect(
      api.mock.calls.some(
        ([, request]) =>
          request?.method === "PUT" &&
          JSON.parse(String(request.body)).confirmed,
      ),
    ).toBe(true),
  );
});

it("keeps General and public status settings on separate history-backed routes", async () => {
  window.history.replaceState({}, "", "/settings/general");
  const statusSettings = "/api/v1/settings/service-status";
  api.mockImplementation(async (path) =>
    path === statusSettings
      ? {
          enabled: false,
          title: "Saved public page",
          description: "",
          days: 30,
          groupByCategory: false,
          revision: 2,
        }
      : {
          items: [
            {
              name: "Health scheduling interval",
              value: "10s",
              origin: "Deployment configuration",
              requiresRestart: true,
            },
          ],
        },
  );
  render(
    <StatusAdministration.Provider value={true}>
      <SettingsWorkspace />
    </StatusAdministration.Provider>,
  );

  expect(await screen.findByRole("button", {name:"View diagnostics"})).toBeVisible();
  expect(
    screen.queryByRole("heading", { name: "Public access" }),
  ).not.toBeInTheDocument();
  expect(api.mock.calls.some(([path]) => path === statusSettings)).toBe(false);

  const publication = screen.getByRole("link", { name: "Public status page" });
  fireEvent.click(publication);
  expect(window.location.pathname).toBe("/settings/public-status");
  expect(publication).toHaveAttribute("aria-current", "page");
  expect(
    await screen.findByRole("region", { name: "Public access" }),
  ).toBeVisible();
  expect(
    screen.getByRole("textbox", { name: "Public page title" }),
  ).toHaveValue("Saved public page");
  expect(
    screen.queryByRole("heading", { name: "Application information" }),
  ).not.toBeInTheDocument();

  window.history.back();
  expect(
    await screen.findByRole("heading", { name: "Application information" }),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "General" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  window.history.forward();
  expect(
    await screen.findByRole("region", { name: "Public access" }),
  ).toBeVisible();
});

it("evaluates a Secret Provider purpose without asking for a registered service", async () => {
  api.mockResolvedValue({decision:"Denied", reasonCode:"DeploymentNetworkDenied", policyOrigin:"Deployment",
    setting:"health.allowedNetworks", destination:{host:"us.infisical.com",port:443,protocol:"secret-provider-https"},
    message:"The deployment has not authorized outbound destination networks.", executionSource:"Core"});
  render(<PolicyEvaluator catalog={catalog} />);
  fireEvent.change(screen.getByLabelText("Connection purpose"),{target:{value:"Secret provider"}});
  expect(screen.queryByLabelText("Service")).not.toBeInTheDocument();
  fireEvent.change(screen.getByLabelText("Destination"),{target:{value:"us.infisical.com"}});
  fireEvent.change(screen.getByLabelText("Port"),{target:{value:"443"}});
  fireEvent.change(screen.getByLabelText("Environment"),{target:{value:"development"}});
  fireEvent.click(screen.getByRole("button",{name:"Evaluate policy"}));
  await waitFor(()=>expect(api).toHaveBeenCalled());
  const body=JSON.parse(api.mock.calls[0][1]!.body as string);
  expect(body).toMatchObject({protocol:"secret-provider-https",serviceId:"",environmentId:"development",executionSource:"Core",port:443});
  expect(await screen.findByText("The deployment has not authorized outbound destination networks.")).toBeVisible();
  expect(screen.getAllByText("health.allowedNetworks").length).toBeGreaterThan(0);
});

it("keeps native rule validation beside the footer and removes errors for hidden scope fields", async () => {
  api.mockRejectedValue(new Error("The policy revision changed."));
  render(<NetworkRuleDialog mode="create" catalog={catalog} onClose={() => {}} onSaved={() => {}}
    initial={{name:"Provider", action:"Allow", destinationType:"Hostname", destination:"us.infisical.com", ports:"443",
      protocol:"secret-provider-https", environmentId:"", serviceId:"*", executionSource:"Core", enabled:true}} />);
  const dialog=screen.getByRole("dialog",{name:"Create network policy"});
  const modal=within(dialog);
  const slot=dialog.querySelector<HTMLElement>(".alauda-dialog-feedback")!;
  expect(slot).toBeEmptyDOMElement();
  expect(modal.getByLabelText("Protocol")).toHaveAttribute("readonly");
  expect(modal.getByLabelText("Execution source")).toHaveAttribute("readonly");
  fireEvent.change(modal.getByLabelText("Justification"),{target:{value:"Authorize the fixture integration"}});
  fireEvent.invalid(modal.getByLabelText("Environment"));
  expect(await within(slot).findByText("Complete the required configuration")).toBeVisible();
  expect(slot).toHaveTextContent("Environment");
  expect(modal.getByLabelText("Environment")).toHaveAttribute("aria-invalid","true");
  expect(slot.closest(".alauda-dialog-scroll")).toBeNull();
  expect(slot.nextElementSibling).toHaveClass("alauda-dialog-footer");
  fireEvent.change(modal.getByLabelText("Policy scope"),{target:{value:"Global"}});
  await waitFor(()=>expect(slot).toBeEmptyDOMElement());
  expect(modal.queryByLabelText("Environment")).not.toBeInTheDocument();
  fireEvent.submit(dialog.querySelector("form")!);
  expect(await within(slot).findByText("The policy revision changed.")).toBeVisible();
  expect(modal.getByLabelText("Justification")).toHaveValue("Authorize the fixture integration");
  expect(modal.getByRole("button",{name:"Create rule"})).toHaveAttribute("data-variant","primary");
});

it("preserves Redis application protocol and makes health purpose selection explicit", async () => {
  render(<PolicyEvaluator catalog={catalog} initial={{host:"redis.example.test",port:6379,protocol:"redis",environmentId:"development",serviceId:"postgres",executionSource:"Core"}} />);
  fireEvent.change(screen.getByLabelText("Connection purpose"), {target:{value:"Health check"}});
  expect(screen.getByLabelText("Protocol")).toHaveValue("redis");
  fireEvent.change(screen.getByLabelText("Connection purpose"), {target:{value:"Secret provider"}});
  fireEvent.change(screen.getByLabelText("Connection purpose"), {target:{value:"Health check"}});
  expect(screen.getByLabelText("Protocol")).toHaveValue("");
});

it("restores UTC expiration and clears it without a native date control", async () => {
  api.mockResolvedValue({});
  render(<NetworkRuleDialog mode="edit" catalog={catalog} initial={{id:"redis",name:"Redis",action:"Allow",destinationType:"Hostname",destination:"redis.example.test",ports:"6379",protocol:"redis",environmentId:"*",serviceId:"*",executionSource:"Core",enabled:true,expiresAtUtc:"2027-05-03T14:35:00Z"}} onClose={()=>{}} onSaved={()=>{}} />);
  expect(document.querySelector('input[type="datetime-local"]')).toHaveAttribute("tabindex", "-1");
  expect(screen.getByRole("group", {name:"Expiration (UTC)"})).toBeVisible();
  fireEvent.change(screen.getByLabelText("Justification"), {target:{value:"Review exact public Redis grant"}});
  fireEvent.submit(screen.getByRole("dialog").querySelector("form")!);
  await waitFor(()=>expect(api.mock.calls.some(([,options])=>JSON.parse(options?.body as string || "{}").expiresAtUtc==="2027-05-03T14:35:00.000Z")).toBe(true));
  fireEvent.click(screen.getByRole("button",{name:"Clear expiration"}));
  fireEvent.submit(screen.getByRole("dialog").querySelector("form")!);
  await waitFor(()=>expect(api.mock.calls.filter(([path])=>path.endsWith("/redis"))).toHaveLength(2));
  const calls=api.mock.calls.filter(([path])=>path.endsWith("/redis")); const last=calls[calls.length-1];
  expect(JSON.parse(last[1]?.body as string).expiresAtUtc).toBeUndefined();
});
