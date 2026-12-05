import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  listConsumerRelationships,
  type ConsumerInsights,
  type ConsumerRelationshipPage,
} from "../api";
import { identificationCoverage } from "./ConsumerRelationships";
import { ServiceDiscoveryInsights } from "./ServiceDiscoveryInsights";

vi.mock("../api", () => ({ listConsumerRelationships: vi.fn() }));

const now = new Date("2026-12-04T20:00:00Z").getTime();
const tracked: ConsumerInsights = {
  trackingEnabled: true,
  knownConsumerCount: 1,
  identifiedDiscoveryCount: "3",
  unidentifiedDiscoveryCount: "1",
  unattributedDiscoveryCount: "0",
  historicalUnclassifiedDiscoveryCount: "100",
};
const discovery = {
  trackingEnabled: true,
  lastDiscoveredAt: "2026-12-04T19:58:00Z",
  discoveryCount: "104",
  activityStatus: "RECENT" as const,
};
const incoming: ConsumerRelationshipPage = {
  items: [
    {
      consumerName: "order-service",
      consumerNamespace: "production",
      consumerType: "REGISTERED",
      registeredServiceId: "order-id",
      identityTrust: "SELF_REPORTED",
      firstDiscoveredAt: "2026-12-03T18:00:00Z",
      lastDiscoveredAt: discovery.lastDiscoveredAt,
      discoveryCount: "3",
    },
  ],
  pagination: { page: 1, pageSize: 10, total: 1 },
  discoveryInsights: { ...discovery, consumerInsights: tracked },
};

describe("Consumer Insights in Service Overview", () => {
  beforeEach(() => {
    vi.mocked(listConsumerRelationships).mockReset();
  });

  it("calculates coverage with exact counts and excludes historical activity", () => {
    expect(identificationCoverage(tracked)).toBe(75);
    expect(
      identificationCoverage({
        ...tracked,
        identifiedDiscoveryCount: "9223372036854775806",
        unidentifiedDiscoveryCount: "0",
        unattributedDiscoveryCount: "0",
      }),
    ).toBe(100);
    expect(
      identificationCoverage({
        ...tracked,
        identifiedDiscoveryCount: "0",
        unidentifiedDiscoveryCount: "0",
      }),
    ).toBeUndefined();
  });

  it("preserves scope, switches direction and navigates to authorized services", async () => {
    const onNavigate = vi.fn();
    vi.mocked(listConsumerRelationships)
      .mockResolvedValueOnce(incoming)
      .mockResolvedValueOnce({
        ...incoming,
        items: [],
        pagination: { ...incoming.pagination, total: 0 },
      });
    render(
      <ServiceDiscoveryInsights
        insights={discovery}
        now={now}
        service="gateway"
        environment="production"
        onNavigate={onNavigate}
      />,
    );
    expect(
      screen.getByRole("status", { name: /loading discovery/i }),
    ).toBeVisible();
    const table = await screen.findByRole("table", { name: "Consumers" });
    expect(within(table).getByText("production · Registered")).toBeVisible();
    fireEvent.click(within(table).getByRole("link", { name: "order-service" }));
    expect(onNavigate).toHaveBeenCalledWith("order-id");
    expect(screen.getByRole("progressbar")).toHaveAttribute("value", "75");

    fireEvent.keyDown(screen.getByRole("tab", { name: "Consumers" }), {
      key: "ArrowRight",
    });
    expect(
      await screen.findByText("No observed discoveries by this service."),
    ).toBeVisible();
    const [, direction, parameters] = vi.mocked(listConsumerRelationships).mock
      .calls[1];
    expect(direction).toBe("dependencies");
    expect(parameters.get("environment")).toBe("production");
    expect(parameters.get("pageSize")).toBe("10");
  });

  it("shows errors with retry and keeps historical counts when tracking is disabled", async () => {
    vi.mocked(listConsumerRelationships)
      .mockRejectedValueOnce(new Error("Request unavailable"))
      .mockResolvedValueOnce({
        ...incoming,
        items: [],
        pagination: { ...incoming.pagination, total: 0 },
        discoveryInsights: {
          ...discovery,
          consumerInsights: {
            ...tracked,
            trackingEnabled: false,
            knownConsumerCount: 0,
            identifiedDiscoveryCount: "0",
            unidentifiedDiscoveryCount: "0",
            historicalUnclassifiedDiscoveryCount: "104",
          },
        },
      });
    render(
      <ServiceDiscoveryInsights
        insights={discovery}
        now={now}
        service="gateway"
        onNavigate={vi.fn()}
      />,
    );
    expect(
      await screen.findByText("Unable to load discovery relationships"),
    ).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(
      await screen.findByText(/Consumer tracking is disabled/),
    ).toBeVisible();
    expect(screen.getByText("104 historical unclassified")).toBeVisible();
    expect(
      screen.getByText("No historical consumer relationships are available."),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "View topology" })).toBeEnabled();
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  });
});
