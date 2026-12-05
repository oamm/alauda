import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { TestDiagnostics, HealthExecutionStatus } from "./HealthDiagnostics";
import type { HealthDiagnostic, HealthEvidence } from "../api";

const evidence: HealthEvidence = {
  verificationObjective: "ProtocolAvailability",
  verificationLevel: "Protocol",
  verifiedCapabilities: ["TCP", "Protocol"],
  reachability: "Reachable",
  protocolAvailability: "Detected",
  operationalHealth: "Unknown",
  checkOutcome: "Passed",
  diagnosticCode: "AuthenticationRequired",
  authenticationRequired: true,
  tlsValidation: "NotApplicable",
};
const diagnostic: HealthDiagnostic = {
  evidence,
  healthStatus: "Unknown",
  executionStatus: "Passed",
  reasonCode: "AuthenticationRequired",
  message: "Authentication is required to verify operational health.",
  networkReachability: "Reachable",
  verificationLevel: "Protocol",
  durationMs: 149,
  networkLatencyMs: 33,
  target: { host: "example.invalid", port: 6379, protocol: "redis" },
  executionSource: { type: "Core", name: "Alauda Core" },
  executionId: "redis-test",
  checkedAt: "2026-09-30T14:00:00Z",
  stages: [
    { name: "TcpConnectivity", status: "Passed", durationMs: 33 },
    { name: "TlsValidation", status: "NotApplicable" },
    { name: "ProtocolValidation", status: "Passed", durationMs: 100 },
    {
      name: "OperationalValidation",
      status: "NotExecuted",
      reasonCode: "AuthenticationRequired",
    },
  ],
};

describe("evidence-based diagnostics", () => {
  it("shows a passed check alongside unknown operational health and unmeasured DNS", () => {
    render(
      <TestDiagnostics
        preview={{
          status: "Unknown",
          reasonCode: "AuthenticationRequired",
          message: "",
          executionSource: "Core",
          verificationLevel: "Protocol",
          durationMs: 149,
          diagnostics: diagnostic,
        }}
        target="example.invalid:6379"
        running={false}
        stale={false}
        timeout={5}
        error=""
        onCancel={() => {}}
      />,
    );
    const panel = screen.getByRole("region", { name: "Test diagnostics" });
    expect(within(panel).getAllByText("Passed").length).toBeGreaterThan(0);
    expect(within(panel).getByText("Detected")).toBeVisible();
    expect(within(panel).getByText("Unknown")).toBeVisible();
    expect(within(panel).getByText("Not measured")).toBeVisible();
    expect(
      within(panel).getByText(
        /The service is reachable and responds using the expected protocol/,
      ),
    ).toBeVisible();
    expect(
      within(panel).queryByText(/Use Protocol availability to monitor/),
    ).not.toBeInTheDocument();
    expect(
      within(panel).getByText("Technical details").closest("details"),
    ).not.toHaveAttribute("open");
  });
  it("keeps outcome as the shared history status even when operational health is unknown", () => {
    render(
      <HealthExecutionStatus
        result={{
          success: true,
          metadata: {
            status: "Unknown",
            diagnostics: JSON.stringify(diagnostic),
          },
        }}
      />,
    );
    expect(screen.getByText("Passed")).toBeVisible();
    expect(screen.queryByText("Unknown")).not.toBeInTheDocument();
  });
});
