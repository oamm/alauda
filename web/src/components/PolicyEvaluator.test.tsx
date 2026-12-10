import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import {
  PolicyEvaluator,
  type Connection,
  type Decision,
} from "./NetworkSecurity";
import { evaluationReport } from "./NetworkEvaluation";
import { restRequest, queryHealthChecks, runHealthCheck, testHealthCheck } from "../api";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  queryHealthChecks: vi.fn(),
  restRequest: vi.fn(),
  runHealthCheck: vi.fn(),
  testHealthCheck: vi.fn(),
}));

const catalog = {
  environments: [
    { id: "staging", key: "staging", name: "Staging", enabled: true },
  ],
  services: [{ id: "redis", name: "Redis", displayName: "Redis" }],
};
const input = {
  host: "redis.example.test",
  port: 6379,
  protocol: "redis",
  environmentId: "staging",
  serviceId: "redis",
  executionSource: "Core",
};
const baseResult = {
  destination: input,
  decision: "Indeterminate",
  reasonCode: "ResolutionRequired",
  message: "Runtime validation is required.",
  policyVersion: "42",
  evaluatedAtUtc: "2026-12-08T19:32:00Z",
  executionSource: "Core",
  networkConnectivity: "NotTested",
};
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(queryHealthChecks).mockResolvedValue({
    items: [],
    total: 0,
    page: 1,
    pageSize: 100,
  });
});

it("runs an assigned Agent hostname check and reports its DNS evidence", async () => {
  vi.mocked(queryHealthChecks).mockResolvedValue({
    items: [{ id: "check", name: "Saved TCP check" } as never],
    total: 1, page: 1, pageSize: 100,
  });
  vi.mocked(restRequest).mockImplementation(async (path) => {
    if (path.endsWith("/test")) return { id: "job" };
    if (path.endsWith("/history")) return [{
      id: "job", configurationId: "check", agentId: "runner", evidenceSource: "Agent",
      state: "Completed", finished: Date.now(), objective: "NetworkReachability",
      centralPolicyRevision: "42",
      evidence: {
        checkOutcome: "Passed", diagnosticCode: "Verified", durationMs: 1,
        dnsStatus: "Passed", addressValidation: "Passed",
      },
    }];
    return {
      ...baseResult,
      destination: { ...input, host: "redis.cluster.test", protocol: "tcp", executionSource: "Agent" },
      executionSource: "Agent", canRunSavedCheck: true,
      assignedAgent: { id: "runner", name: "Lynx", connectivity: "Online", readiness: "Ready", hostname: "worker" },
    };
  });
  render(<PolicyEvaluator catalog={catalog} />);
  fireEvent.click(screen.getByRole("radio", { name: "Saved health check" }));
  const select = screen.getByRole("combobox", { name: "Saved health check" });
  await within(select).findByRole("option", { name: "Saved TCP check" });
  fireEvent.change(select, { target: { value: "check" } });
  expect(await screen.findByLabelText("Assigned Agent")).toHaveValue("Lynx");
  expect(screen.getByRole("radio", { name: "Validate destination" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "Run on assigned Agent" }));
  expect(await screen.findByText(/Agent Lynx \(runner\)/, {}, { timeout: 4000 })).toBeVisible();
  expect(screen.getByText("DNS from Agent (system resolver) · Passed")).toBeVisible();
  expect(screen.getByText("Resolved address policy · Passed")).toBeVisible();
  expect(restRequest).toHaveBeenCalledWith(expect.stringContaining("/runner/test"),
    expect.objectContaining({ body: JSON.stringify({ healthCheckId: "check" }) }));
  expect(runHealthCheck).not.toHaveBeenCalled();
});

it("keeps an explicitly selected Agent when the protocol becomes unsupported", () => {
  render(<PolicyEvaluator catalog={catalog} initial={{...input, protocol: "tcp", executionSource: "Agent"}} />);
  fireEvent.change(screen.getByLabelText("Protocol"), { target: { value: "redis" } });
  expect(screen.getByLabelText("Execution source")).toHaveValue("Agent");
  expect(screen.getByRole("button", { name: "Evaluate" })).toBeDisabled();
  expect(restRequest).not.toHaveBeenCalled();
});

it.each([
  [
    "MatchingAllow",
    "Indeterminate",
    "ResolutionRequired",
    "Matching Allow policy found",
    "Matched (Allow)",
  ],
  [
    "ExplicitDeny",
    "Denied",
    "ExplicitDenyRule",
    "Explicitly denied",
    "Matched (Deny)",
  ],
  [
    "NoMatchingAllow",
    "Denied",
    "NoMatchingAllowRule",
    "No matching authorization",
    "Not matched",
  ],
  [
    "ProtectedDestination",
    "Denied",
    "AddressRangeDenied",
    "Blocked by system protection",
    "Not applicable",
  ],
  [
    "AddressEvidenceRequired",
    "Indeterminate",
    "ResolutionRequired",
    "Requires DNS evidence",
    "Requires DNS evidence",
  ],
])(
  "renders a completed static %s without Pending stages",
  async (staticOutcome, decision, reasonCode, title, match) => {
    vi.mocked(restRequest).mockResolvedValue({
      ...baseResult,
      staticOutcome,
      decision,
      reasonCode,
      dnsStatus: "Not performed",
      destinationSecurity: "Not evaluated",
    });
    render(<PolicyEvaluator catalog={catalog} initial={input} />);
    expect(screen.getByText("Ready to evaluate")).toBeVisible();
    expect(screen.queryByRole("table")).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: "Policy only" }));
    fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
    expect(await screen.findByRole("heading", { name: title })).toBeVisible();
    const stage = (name: string) =>
      within(screen.getByRole("row", { name: new RegExp(name) })).getByRole(
        "cell",
      );
    expect(stage("Policy matching")).toHaveTextContent(match);
    expect(stage("DNS resolution")).toHaveTextContent("Not performed");
    expect(stage("Destination security")).toHaveTextContent("Not evaluated");
    expect(stage("Network connectivity")).toHaveTextContent("Not tested");
    expect(screen.queryByText("Pending")).toBeNull();
    expect(screen.getByText("42")).toBeVisible();
    expect(restRequest).toHaveBeenCalledWith(
      expect.stringContaining("/evaluate"),
      expect.objectContaining({ body: JSON.stringify(input) }),
    );
  },
);

it("shows bounded diagnostics and copies or downloads the same evaluated report", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  const objectURL = vi.fn().mockReturnValue("blob:fixture");
  vi.stubGlobal(
    "URL",
    Object.assign(class extends URL {}, {
      createObjectURL: objectURL,
      revokeObjectURL: vi.fn(),
    }),
  );
  const click = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(() => {});
  vi.mocked(restRequest).mockResolvedValue({
    ...baseResult,
    evaluationMode: "validate-destination",
    staticOutcome: "MatchingAllow",
    decision: "Allowed",
    reasonCode: "DestinationAllowed",
    dnsStatus: "Passed",
    destinationSecurity: "Passed",
    matchedRuleName: "Règle Redis",
    addresses: [
      {
        address: "44.213.29.96",
        decision: "Allowed",
        reasonCode: "DestinationAllowed",
        message: "Authorized address.",
      },
    ],
    trace: [
      {
        layer: "Trusted resolver",
        status: "Passed",
        message: "DNS answers validated.",
      },
    ],
  });
  render(<PolicyEvaluator catalog={catalog} initial={input} />);
  expect(
    screen.getByRole("radio", { name: "Validate destination" }),
  ).toBeChecked();
  fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
  expect(
    await screen.findByText("Destination validation passed"),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("tab", { name: "Diagnostics" }));
  const report = screen.getByLabelText("Technical diagnostic report");
  expect(report).toHaveTextContent("Trusted resolver");
  expect(report).toHaveTextContent("44.213.29.96");
  fireEvent.click(screen.getByRole("button", { name: "Copy diagnostics" }));
  await screen.findByText("Evaluation diagnostics copied.");
  expect(writeText).toHaveBeenLastCalledWith(report.textContent);
  fireEvent.click(screen.getByRole("button", { name: "Download TXT" }));
  expect(click.mock.instances[0]).toHaveAttribute(
    "download",
    "alauda-network-evaluation-20261208T193200Z.txt",
  );
  const blob = objectURL.mock.calls[0][0] as Blob;
  const text = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = reject;
    reader.readAsText(blob, "utf-8");
  });
  expect(text).toEqual(report.textContent);
  fireEvent.click(screen.getByRole("button", { name: "Copy summary" }));
  await screen.findByText("Evaluation summary copied.");
  expect(writeText).toHaveBeenLastCalledWith(
    expect.stringContaining("DNS resolution: Passed"),
  );
  expect(writeText).toHaveBeenLastCalledWith(
    expect.stringContaining("Network connectivity: Not tested"),
  );
  click.mockRestore();
  vi.unstubAllGlobals();
});

it("exports only the evaluated snapshot and approved diagnostic fields", () => {
  const result: Decision & { password: string; authorizationHeader: string } = {
    ...baseResult,
    candidateRuleName: "Règle Redis",
    staticOutcome: "MatchingAllow",
    hypothetical: true,
    draftMatched: true,
    password: "never-export-this",
    authorizationHeader: "Bearer hidden-value",
    trace: [
      {
        layer: "Protected destinations",
        status: "Indeterminate",
        message: "Validate resolved addresses",
        origin: "System",
      },
    ],
  };
  const report = evaluationReport({
    core: { version: "0.16.0", commit: "abc1234" },
    context: {
      connection: input,
      protocol: "Redis",
      environment: "Staging",
      service: "Redis",
      draft: {
        name: "Proposed Redis",
        enabled: true,
        action: "Allow",
        revision: 3,
        scope: "Redis in Staging",
        destination: "redis.example.test · 6379",
        protocol: "redis",
        source: "Core",
      },
    },
    timestamp: "2026-12-08T19:32:00Z",
    result,
  });
  expect(report).toContain("Evaluated (UTC): 2026-12-08T19:32:00Z");
  expect(report).toContain("Build revision: abc1234");
  expect(report).toContain("Draft evaluation — unsaved changes");
  expect(report).toContain("Replacement of rule version 3");
  expect(report).toContain("Policy revision: 42");
  expect(report).toContain("Matching rule: Règle Redis");
  expect(report).toContain(
    "No connection to the destination service was attempted.",
  );
  expect(report).toContain("Protected destinations");
  expect(report).not.toMatch(/never-export-this|hidden-value/);
});

it("loads saved settings independently, validates on demand and keeps execution separate", async () => {
  vi.mocked(queryHealthChecks).mockResolvedValue({
    items: [{ id: "check", name: "Saved Redis check" } as never],
    total: 1,
    page: 1,
    pageSize: 100,
  });
  vi.mocked(restRequest).mockResolvedValue({
    ...baseResult,
    destination: { ...input, host: "saved-redis.example.test", port: 6380 },
    staticOutcome: "MatchingAllow",
    serviceId: "redis",
    environmentId: "staging",
    canRunSavedCheck: true,
  });
  const manual: Connection = { ...input, host: "manual-redis.example.test" };
  render(<PolicyEvaluator catalog={catalog} initial={manual} />);
  fireEvent.click(screen.getByRole("radio", { name: "Saved health check" }));
  const select = screen.getByRole("combobox", { name: "Saved health check" });
  await within(select).findByRole("option", { name: "Saved Redis check" });
  fireEvent.change(select, { target: { value: "check" } });
  expect(
    await screen.findByDisplayValue("saved-redis.example.test"),
  ).toHaveAttribute("readonly");
  expect(screen.getByLabelText("Port")).toHaveValue("6380");
  expect(restRequest).toHaveBeenCalledTimes(1);
  expect(restRequest).toHaveBeenLastCalledWith(
    expect.stringContaining("/evaluate"),
    expect.objectContaining({
      body: JSON.stringify({ healthCheckId: "check" }),
    }),
  );
  expect(screen.queryByRole("table")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
  await screen.findByText("Matching Allow policy found");
  expect(restRequest).toHaveBeenLastCalledWith(
    expect.stringContaining("/evaluate"),
    expect.objectContaining({
      body: JSON.stringify({
        healthCheckId: "check",
        mode: "validate-destination",
      }),
    }),
  );
  expect(runHealthCheck).not.toHaveBeenCalled();
  vi.mocked(runHealthCheck).mockRejectedValueOnce(
    new Error("Check is disabled"),
  );
  fireEvent.click(
    screen.getByRole("button", { name: "Run saved health check" }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Check is disabled",
  );
  expect(runHealthCheck).toHaveBeenCalledWith("check");
  fireEvent.click(screen.getByRole("radio", { name: "Manual configuration" }));
  expect(screen.getByLabelText("Destination")).toHaveValue(manual.host);
  expect(
    screen.queryByRole("button", { name: "Run saved health check" }),
  ).not.toBeInTheDocument();
});

it("keeps Agent evaluation policy-only and expires a delayed response on edit", async () => {
  let complete!: (value: unknown) => void;
  vi.mocked(restRequest).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        complete = resolve;
      }),
  );
  render(
    <PolicyEvaluator
      catalog={catalog}
      initial={{
        ...input,
        host: "10.1.2.3",
        protocol: "tcp",
        executionSource: "Agent",
      }}
    />,
  );
  expect(
    screen.getByRole("radio", { name: "Validate destination" }),
  ).toBeDisabled();
  expect(screen.getByRole("radio", { name: "Policy only" })).toBeChecked();
  fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
  expect(screen.getByText("Evaluation running")).toBeVisible();
  fireEvent.change(screen.getByLabelText("Destination"), {
    target: { value: "10.1.2.4" },
  });
  const signal = vi.mocked(restRequest).mock.calls[0][1]?.signal;
  expect(signal?.aborted).toBe(true);
  await act(async () =>
    complete({
      ...baseResult,
      decision: "Denied",
      reasonCode: "ExplicitDenyRule",
    }),
  );
  expect(screen.getByText("Ready to evaluate")).toBeVisible();
  expect(screen.queryByText("Explicitly denied")).not.toBeInTheDocument();
});

it("distinguishes a DNS failure from policy denial", async () => {
  vi.mocked(restRequest).mockResolvedValue({
    ...baseResult,
    evaluationMode: "validate-destination",
    dnsStatus: "Failed",
    destinationSecurity: "Not evaluated",
    reasonCode: "DnsTimeout",
    message: "DNS resolution did not complete before the deadline.",
  });
  render(<PolicyEvaluator catalog={catalog} initial={input} />);
  fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
  expect(await screen.findByText("DNS resolution failed")).toBeVisible();
  expect(
    screen.getByRole("row", { name: "DNS resolution Failed" }),
  ).toBeVisible();
  expect(
    screen.getByRole("row", { name: "Destination security Not evaluated" }),
  ).toBeVisible();
});

it("dispatches an environment-scoped HTTP diagnostic through its selected Agent without a saved check", async () => {
  vi.mocked(restRequest).mockImplementation(async (url) => {
    if (url.includes("/options/checks?")) return {canAssign: true, agents: [{
      id: "lynx", name: "Lynx", environmentIds: ["staging"], administrativeStatus: "Enabled", enrollment: "Consumed", connectivity: "Online",
      readiness: "Ready", httpSupported: true, assignedChecks: ["existing-tcp"],
    }]};
    return {providers: [{id: "http", type: "HEALTH_CHECK_TYPE_HTTP", defaultOperation: "http-request",
      operationDetails: [{id: "http-request", agentSupported: true, agentCapability: "http"}]}]};
  });
  vi.mocked(testHealthCheck).mockResolvedValue({
    status: "Unknown", reasonCode: "Verified", message: "", executionSource: "Agent", verificationLevel: "Protocol", durationMs: 4,
  });
  render(<PolicyEvaluator catalog={catalog} initial={{...input, host: "sentinel.fixture", port: 80,
    protocol: "http", serviceId: "*", executionSource: "Agent"}} />);
  await screen.findByRole("option", {name: "Lynx / Online / Ready"});
  fireEvent.change(screen.getByLabelText("Agent"), {target: {value: "lynx"}});
  fireEvent.change(screen.getByLabelText("HTTP path"), {target: {value: "/ready"}});
  fireEvent.click(screen.getByRole("button", {name: "Test through Agent"}));
  expect(testHealthCheck).toHaveBeenCalledWith({
    executionSource: "Agent", agentId: "lynx", instanceId: "", endpointId: "",
    directTarget: {address: "sentinel.fixture", environmentId: "staging", path: "/ready", port: 80},
    type: "HEALTH_CHECK_TYPE_HTTP", timeoutSeconds: 5, metadata: {operation: "http-request"},
  }, expect.any(AbortSignal));
  expect(await screen.findByRole("region", {name: "Test diagnostics"})).toBeInTheDocument();
  expect(runHealthCheck).not.toHaveBeenCalled();
});
