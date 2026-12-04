import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import {
  ExecutionStatus,
  HealthStatus,
  StatusIndicator,
} from "./status-indicator";

describe("semantic status", () => {
  it.each([
    ["HEALTH_STATE_HEALTHY", "Healthy", "success", "circle-check"],
    ["Degraded", "Degraded", "warning", "triangle-alert"],
    ["Unhealthy", "Unhealthy", "danger", "circle-x"],
    ["Unknown", "Unknown", "neutral", "circle-help"],
    ["Disabled", "Disabled", "neutral", "circle-minus"],
    ["PendingTelemetry", "PendingTelemetry", "neutral", "circle-help"],
    ["constructor", "constructor", "neutral", "circle-help"],
    [undefined, "Unknown", "neutral", "circle-help"],
  ])(
    "renders %s with the same symbol across variants",
    (status, label, role, icon) => {
      const { container } = render(
        <>
          <HealthStatus status={status} variant="icon" />
          <HealthStatus status={status} variant="inline" />
          <HealthStatus status={status} variant="badge" />
        </>,
      );
      const indicator = screen.getByRole("img", { name: label });
      expect(indicator).not.toHaveAttribute("tabindex");
      expect(screen.getAllByText(label)).toHaveLength(2);
      const variants = container.querySelectorAll("[data-semantic-role]");
      expect(variants).toHaveLength(3);
      variants.forEach((element) => {
        expect(element).toHaveAttribute("data-semantic-role", role);
        expect(element.querySelector("svg")).toHaveClass(`lucide-${icon}`);
      });
    },
  );

  it("keeps execution results, configuration and incident lifecycle distinct from health", () => {
    render(
      <>
        <ExecutionStatus success />
        <ExecutionStatus success={false} />
        <StatusIndicator domain="execution" status="unknown" />
        <StatusIndicator domain="incident" status="INCIDENT_STATE_RESOLVED" />
        <StatusIndicator domain="severity" status="critical" />
        <StatusIndicator domain="configuration" status="enabled" />
        <StatusIndicator domain="monitoring" status="not configured" />
        <StatusIndicator domain="security" status="active" />
      </>,
    );
    for (const [label, role] of [
      ["Succeeded", "success"],
      ["Failed", "danger"],
      ["No result", "neutral"],
      ["Resolved", "information"],
      ["Critical", "danger"],
      ["Enabled", "information"],
      ["Not configured", "neutral"],
      ["Active", "information"],
    ]) {
      expect(screen.getByText(label).parentElement).toHaveAttribute(
        "data-semantic-role",
        role,
      );
    }
  });
});
