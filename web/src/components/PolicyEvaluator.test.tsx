import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { PolicyEvaluator } from "./NetworkSecurity";
import { restRequest, queryHealthChecks, runHealthCheck } from "../api";
vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  queryHealthChecks: vi.fn(),
  restRequest: vi.fn(),
  runHealthCheck: vi.fn(),
}));

it.each(["Allowed", "Indeterminate"])("keeps a static %s match separate from runtime authorization", async (decision) => {
  vi.mocked(queryHealthChecks).mockResolvedValue({items:[],total:0,page:1,pageSize:100});
  vi.mocked(restRequest).mockResolvedValue({decision, staticPolicyMatch:"Matched", reasonCode:"ResolutionRequired", message:"Runtime validation required", destination:{host:"redis.example.test"}, policyVersion:"42", executionSource:"Core", networkConnectivity:"NotTested"});
  render(<PolicyEvaluator catalog={{environments:[],services:[]}} initial={{host:"redis.example.test",port:6379,protocol:"redis",environmentId:"staging",serviceId:"redis",executionSource:"Core"}} />);
  fireEvent.submit(screen.getByRole("button", {name:"Evaluate policy"}).closest("form")!);
  expect(await screen.findByText("Matching Allow policy found")).toBeVisible();
  expect(screen.queryByText("Connection authorized")).not.toBeInTheDocument();
  expect(screen.getByText("Pending")).toBeVisible();
  expect(screen.getAllByText("Not tested")).toHaveLength(3);
  expect(screen.getByText("42")).not.toBeVisible();
  fireEvent.click(screen.getByText("Technical details"));
  expect(screen.getByText("42")).toBeVisible();
});
it("loads an unambiguous saved Redis TLS check with its port override", async () => {
  vi.mocked(queryHealthChecks).mockResolvedValue({
    items: [
      {
        id: "check",
        instanceId: "instance",
        address: "redis.example.test",
        serviceId: "redis",
        environmentId: "prod",
        port: 6379,
      } as never,
    ],
    total: 1,
    page: 1,
    pageSize: 100,
  });
  vi.mocked(restRequest).mockResolvedValue({
    destination: { host: "redis.example.test", port: 6380, protocol: "redis" },
    serviceId: "redis",
    environmentId: "prod",
    executionSource: "Core",
    decision: "Indeterminate",
    message: "Pending DNS",
    networkConnectivity: "NotTested",
  });
  render(
    <PolicyEvaluator
      catalog={{
        environments: [
          { id: "prod", key: "prod", name: "Production", enabled: true },
        ],
        services: [{ id: "redis", name: "Redis", displayName: "Redis" }],
      }}
      initial={{
        host: "",
        port: 0,
        protocol: "",
        serviceId: "redis",
        environmentId: "prod",
        executionSource: "Core",
      }}
    />,
  );
  await waitFor(() =>
    expect(screen.getByLabelText("Destination")).toHaveValue(
      "redis.example.test",
    ),
  );
  expect(restRequest).toHaveBeenCalledWith(
    expect.stringContaining("/evaluate"),
    expect.objectContaining({
      body: JSON.stringify({ healthCheckId: "check" }),
    }),
  );
  expect(screen.getByLabelText("Protocol")).toHaveValue("redis");
  expect(screen.getByLabelText("Port")).toHaveValue(6380);
  expect(screen.getByLabelText("Execution source")).toHaveValue("Core");
  expect(runHealthCheck).not.toHaveBeenCalled();
  vi.mocked(runHealthCheck).mockRejectedValueOnce(new Error("Check is disabled"));
  fireEvent.click(screen.getByRole("button", {name:"Run saved health check"}));
  expect(await screen.findByRole("alert")).toHaveTextContent("Check is disabled");
  expect(runHealthCheck).toHaveBeenCalledWith("check");
  vi.mocked(runHealthCheck).mockResolvedValueOnce({result:{id:"observation", healthCheckId:"check", instanceId:"instance", success:true, metadata:{status:"Healthy"}}});
  fireEvent.click(screen.getByRole("button", {name:"Run saved health check"}));
  expect(await screen.findByRole("heading", {name:"Saved check result"})).toBeVisible();
  fireEvent.change(screen.getByLabelText("Port"), {target:{value:"6379"}});
  expect(screen.queryByRole("button", {name:"Run saved health check"})).not.toBeInTheDocument();
});

it("keeps a blocked destination when its service also has a different saved check", async () => {
  vi.mocked(queryHealthChecks).mockResolvedValue({items:[{id:"unrelated",name:"Different host"} as never],total:1,page:1,pageSize:100});
  render(<PolicyEvaluator catalog={{environments:[],services:[]}} initial={{host:"blocked.example.test",port:5432,protocol:"postgres",environmentId:"staging",serviceId:"db",executionSource:"Core"}} />);
  expect(await screen.findByLabelText("Saved health check")).toHaveValue("");
  expect(screen.getByLabelText("Destination")).toHaveValue("blocked.example.test");
  expect(screen.queryByRole("button", {name:"Run saved health check"})).not.toBeInTheDocument();
});

it.each([
  ["Custom", "deny-rule", "Connection denied by an explicit rule", "Failed"],
  ["System", "system:protected", "Destination blocked by system protection", "Not tested"],
])("reports the actual policy matching stage for a %s denial", async (policyOrigin, matchedRuleId, title, status) => {
  vi.mocked(queryHealthChecks).mockResolvedValue({items:[],total:0,page:1,pageSize:100});
  vi.mocked(restRequest).mockResolvedValue({decision:"Denied", staticPolicyMatch:"Matched", reasonCode:"ExplicitDenyRule", policyOrigin, matchedRuleId, destination:{host:"db.example.test"}});
  render(<PolicyEvaluator catalog={{environments:[],services:[]}} initial={{host:"db.example.test",port:6379,protocol:"redis",environmentId:"staging",serviceId:"redis",executionSource:"Core"}} />);
  fireEvent.submit(screen.getByRole("button", {name:"Evaluate policy"}).closest("form")!);
  expect(await screen.findByRole("heading", {name:title})).toBeVisible();
  expect(screen.getByText("Policy matching").nextElementSibling).toHaveTextContent(status);
  expect(screen.queryByText("Passed")).not.toBeInTheDocument();
});
