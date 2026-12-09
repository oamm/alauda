import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import {
  PolicyEvaluator,
  type Connection,
  type Decision,
} from "./NetworkSecurity";
import { evaluationReport } from "./NetworkEvaluation";
import { restRequest, queryHealthChecks, runHealthCheck } from "../api";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  queryHealthChecks: vi.fn(),
  restRequest: vi.fn(),
  runHealthCheck: vi.fn(),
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

it.each([
  [
    "MatchingAllow",
    "Indeterminate",
    "Matching Allow policy found",
    "Matched (Allow)",
    "Pending",
  ],
  [
    "ExplicitDeny",
    "Denied",
    "Explicitly denied",
    "Matched (Deny)",
    "Not applicable",
  ],
  [
    "NoMatchingAllow",
    "Denied",
    "No matching authorization",
    "Not matched",
    "Not applicable",
  ],
  [
    "ProtectedDestination",
    "Denied",
    "Blocked by system protection",
    "Not applicable",
    "Not applicable",
  ],
  [
    "AddressEvidenceRequired",
    "Indeterminate",
    "Runtime validation required",
    "Requires DNS evidence",
    "Pending",
  ],
])(
  "renders evidence for %s",
  async (staticOutcome, decision, title, match, runtime) => {
    vi.mocked(restRequest).mockResolvedValue({
      ...baseResult,
      staticOutcome,
      decision,
    });
    render(<PolicyEvaluator catalog={catalog} initial={input} />);
    expect(screen.queryByRole("table")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Evaluate policy" }));
    expect(await screen.findByText(title)).toBeVisible();
    const stage = (name: string) =>
      within(screen.getByRole("row", { name: new RegExp(name) })).getByRole(
        "cell",
      );
    expect(stage("Policy matching")).toHaveTextContent(match);
    expect(stage("Runtime security validation")).toHaveTextContent(runtime);
    expect(stage("Network connectivity")).toHaveTextContent("Not tested");
    expect(screen.queryByText("Connection authorized")).toBeNull();
    expect(screen.getByText("42")).toBeVisible();
  },
);

it("opens a structured trace with keyboard focus and copies the evaluated context", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  vi.mocked(restRequest).mockResolvedValue({
    ...baseResult,
    staticOutcome: "MatchingAllow",
    candidateRuleName: "Règle Redis",
    trace: [
      {
        layer: "Hostname evaluation",
        status: "Candidate",
        message: "Runtime validation required",
      },
    ],
  });
  render(<PolicyEvaluator catalog={catalog} initial={input} />);
  fireEvent.click(screen.getByRole("button", { name: "Evaluate policy" }));
  const details = await screen.findByRole("button", { name: "View details" });
  fireEvent.click(details);
  expect(
    screen.getByRole("heading", { name: "Technical diagnostic report" }),
  ).toHaveFocus();
  expect(screen.getByLabelText("Policy evaluation trace")).toHaveTextContent(
    "Hostname evaluation",
  );
  expect(screen.getByText("Règle Redis")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Back to result" }));
  expect(screen.getByRole("button", { name: "View details" })).toHaveFocus();
  fireEvent.click(screen.getByRole("button", { name: "Copy summary" }));
  expect(await screen.findByText("Evaluation summary copied.")).toBeVisible();
  expect(writeText).toHaveBeenCalledWith(
    expect.stringContaining("Policy revision: 42"),
  );
  expect(writeText).toHaveBeenCalledWith(
    expect.stringContaining("Destination: redis.example.test"),
  );
  expect(writeText).toHaveBeenCalledWith(
    expect.stringContaining("DNS lookup: Not tested"),
  );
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
    "No DNS lookup or network connection was attempted.",
  );
  expect(report).toContain("Protected destinations");
  expect(report).not.toMatch(/never-export-this|hidden-value/);
});

it("keeps an explicitly selected saved check and its port override separate from manual input", async () => {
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
  });
  const manual: Connection = { ...input, host: "manual-redis.example.test" };
  render(<PolicyEvaluator catalog={catalog} initial={manual} />);
  fireEvent.change(
    await screen.findByRole("combobox", { name: "Saved health check" }),
    { target: { value: "check" } },
  );
  expect(restRequest).not.toHaveBeenCalled();
  fireEvent.click(
    screen.getByRole("button", { name: "Evaluate saved settings" }),
  );
  await screen.findByText("Matching Allow policy found");
  expect(restRequest).toHaveBeenCalledWith(
    expect.stringContaining("/evaluate"),
    expect.objectContaining({
      body: JSON.stringify({ healthCheckId: "check" }),
    }),
  );
  expect(screen.getByLabelText("Destination")).toHaveValue(
    "manual-redis.example.test",
  );
  expect(screen.getByLabelText("Port")).toHaveValue(6379);
  fireEvent.click(screen.getByRole("button", { name: "View details" }));
  expect(screen.getByText("saved-redis.example.test")).toBeVisible();
  expect(screen.getByText("6380")).toBeVisible();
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
  fireEvent.change(screen.getByLabelText("Port"), {
    target: { value: "6381" },
  });
  expect(
    screen.queryByRole("button", { name: "Run saved health check" }),
  ).not.toBeInTheDocument();
});
