import { render, screen, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import {
  getServiceMonitoringOverview,
  listConsumerRelationships,
  listEvents,
  type ConsumerRelationshipPage,
} from "../api";
import { ServiceCockpit } from "./ServiceCockpit";

vi.mock("../api", () => ({
  getServiceMonitoringOverview: vi.fn(),
  listConsumerRelationships: vi.fn(),
  listEvents: vi.fn(),
}));
const timestamp = "2026-12-04T20:00:00Z";
const insights: ConsumerRelationshipPage["discoveryInsights"] = {
  trackingEnabled: true,
  lastDiscoveredAt: timestamp,
  discoveryCount: "499",
  activityStatus: "RECENT",
  consumerInsights: {
    trackingEnabled: true,
    knownConsumerCount: 29,
    identifiedDiscoveryCount: "459",
    unidentifiedDiscoveryCount: "40",
    historicalUnclassifiedDiscoveryCount: "0",
    unattributedDiscoveryCount: "0",
  },
};

beforeEach(() => {
  vi.mocked(listConsumerRelationships).mockReset();
  vi.mocked(listEvents).mockReset();
  vi.mocked(getServiceMonitoringOverview).mockReset();
});

it("bounds the cockpit lists and presents real identification and monitoring with separate coverage", async () => {
  vi.mocked(listConsumerRelationships).mockImplementation(
    async (_service, direction) => ({
      discoveryInsights: insights,
      totals: { registered: 20, external: 9, discoveries: "459" },
      pagination: { page: 1, pageSize: 5, total: 29 },
      items: Array.from({ length: 8 }, (_, i) => ({
        consumerName: `client-${i}`,
        consumerType: "REGISTERED",
        registeredServiceId: `client-id-${i}`,
        serviceId: `target-id-${i}`,
        serviceName: `target-${i}`,
        identityTrust: "SELF_REPORTED",
        firstDiscoveredAt: timestamp,
        lastDiscoveredAt: timestamp,
        discoveryCount: String(100 - i),
        displayName: direction === "consumers" ? `Client ${i}` : `Target ${i}`,
      })),
    }),
  );
  vi.mocked(listEvents).mockResolvedValue(
    Array.from({ length: 7 }, (_, i) => ({
      id: `event-${i}`,
      type: "service.updated",
      serviceId: "service",
      environmentId: "dev",
      resourceType: "service",
      resourceId: "service",
      actor: "operator",
      message: `Event ${i}`,
      timestamp,
    })),
  );
  vi.mocked(getServiceMonitoringOverview).mockResolvedValue({
    checks: { healthy: 1 },
    timeline: [
      {
        from: "2026-12-04T19:30:00Z",
        to: timestamp,
        healthySeconds: 900,
        degradedSeconds: 0,
        unhealthySeconds: 0,
      },
    ],
  });
  render(
    <ServiceCockpit
      service={{
        id: "service",
        name: "workflow",
        displayName: "Workflow",
        discoveryInsights: insights,
      }}
      environmentKey="development"
      environmentId="dev"
      now={Date.parse(timestamp)}
      availability={{
        availability24h: {
          windowHours: 24,
          windowStart: timestamp,
          windowEnd: timestamp,
          availabilityPercent: 100,
          observedAvailabilityPercent: 99.5,
          monitoringCoveragePercent: 60,
          downtimeSeconds: 0,
          incidentCount: 0,
        },
      }}
      onRelationships={vi.fn()}
      onTopology={vi.fn()}
      onHealth={vi.fn()}
      onEvents={vi.fn()}
      onNavigate={vi.fn()}
      refreshVersion={0}
    />,
  );
  const discovery = within(
    screen.getByRole("region", { name: "Discovery & Relationships" }),
  );
  expect(
    discovery
      .getAllByRole("region")
      .map((card) => card.getAttribute("aria-label")),
  ).toEqual([
    "Top 5 consumers",
    "Discovered services",
    "Consumer identification",
    "Recent activity",
  ]);
  const rankings = within(
    discovery.getByRole("region", { name: "Top 5 consumers" }),
  );
  expect(await rankings.findAllByRole("progressbar")).toHaveLength(5);
  expect(
    rankings.getByRole("progressbar", {
      name: "Client 0 relative discovery count",
    }),
  ).toHaveValue(10000);
  expect(
    rankings.getByRole("progressbar", {
      name: "Client 4 relative discovery count",
    }),
  ).toHaveValue(9600);
  expect(await screen.findByText("Client 4")).toBeVisible();
  expect(screen.queryByText("Client 5")).not.toBeInTheDocument();
  expect(await screen.findByText("Target 4")).toBeVisible();
  expect(screen.queryByText("Target 5")).not.toBeInTheDocument();
  expect(await screen.findByText("Event 4")).toBeVisible();
  expect(screen.queryByText("Event 5")).not.toBeInTheDocument();
  expect(screen.getByText("92%", { exact: false })).toBeVisible();
  expect(screen.getByText("All recorded activity")).toBeVisible();
  const availability = within(
    screen.getByRole("region", { name: "Availability" }),
  );
  expect(availability.getByText("99.50%")).toBeVisible();
  expect(availability.getByText("60.0% monitoring coverage")).toBeVisible();
  expect(
    availability.getByRole("img", { name: /900s without observations/ }),
  ).toBeInTheDocument();
  expect(
    vi
      .mocked(listConsumerRelationships)
      .mock.calls.map(([, direction, q]) => [
        direction,
        q.get("pageSize"),
        q.get("sort"),
        q.get("environment"),
      ]),
  ).toEqual([
    ["consumers", "5", "count", "development"],
    ["dependencies", "5", "count", "development"],
  ]);
  expect(listEvents).toHaveBeenCalledWith(
    { serviceId: "service", environmentId: "dev" },
    5,
    expect.any(AbortSignal),
  );
});

it("keeps an inactive service compact without inventing availability or attribution", async () => {
  const noActivity = {
    ...insights,
    lastDiscoveredAt: null,
    activityStatus: "NEVER_DISCOVERED" as const,
    discoveryCount: "0",
    consumerInsights: {
      ...insights.consumerInsights,
      knownConsumerCount: 0,
      identifiedDiscoveryCount: "0",
      unidentifiedDiscoveryCount: "0",
    },
  };
  vi.mocked(listConsumerRelationships).mockResolvedValue({
    discoveryInsights: noActivity,
    pagination: { page: 1, pageSize: 5, total: 0 },
    items: [],
  });
  vi.mocked(getServiceMonitoringOverview).mockResolvedValue({ checks: {} });
  const onRelationships = vi.fn();
  const onInstances = vi.fn();
  const sparselyObserved = (windowHours: number, coverage: number) => ({
    windowHours,
    availabilityPercent: 100,
    observedAvailabilityPercent: 100,
    monitoringCoveragePercent: coverage,
    downtimeSeconds: 0,
    incidentCount: 0,
  });
  render(
    <ServiceCockpit
      service={{
        id: "new",
        name: "new-service",
        displayName: "New service",
        discoveryInsights: noActivity,
      }}
      environmentId=""
      now={Date.parse(timestamp)}
      availability={{
        availability24h: sparselyObserved(24, 1),
        availability7d: sparselyObserved(168, 2),
        availability30d: sparselyObserved(720, 3),
      }}
      inventory={{ environments: 2, instances: 4, endpoints: 8 }}
      onInstances={onInstances}
      onRelationships={onRelationships}
      onTopology={vi.fn()}
      onHealth={vi.fn()}
      onEvents={vi.fn()}
      onNavigate={vi.fn()}
      refreshVersion={0}
      expanded={false}
    />,
  );
  const lastDiscovery = within(
    screen.getByRole("region", { name: "Last discovered" }),
  );
  expect(lastDiscovery.getByText("Never")).toBeVisible();
  expect(
    lastDiscovery.getByText("No discovery activity recorded"),
  ).toBeVisible();
  const outbound = within(
    screen.getByRole("region", { name: "Discovered services" }),
  );
  expect(
    await outbound.findByText("No discovered services recorded."),
  ).toBeVisible();
  expect(outbound.queryByText(/ranked by/i)).not.toBeInTheDocument();
  const relationships = outbound.getByRole("button", { name: "Relationships" });
  expect(relationships.closest("header")).not.toBeNull();
  relationships.click();
  expect(onRelationships).toHaveBeenCalledWith("dependencies");
  expect(
    screen.getByRole("img", { name: "No discovery data" }),
  ).toHaveTextContent("No data");
  expect(screen.queryByText("100.00%")).not.toBeInTheDocument();

  const infrastructure = within(
    screen.getByRole("region", { name: "Infrastructure & Health" }),
  );
  expect(
    infrastructure
      .getAllByRole("region")
      .map((card) => card.getAttribute("aria-label")),
  ).toEqual(["Service inventory", "Availability", "Monitoring"]);
  infrastructure.getByRole("button", { name: "View instances" }).click();
  expect(onInstances).toHaveBeenCalledOnce();
  expect(
    await infrastructure.findByText("No health checks configured."),
  ).toBeVisible();
  const availability = within(
    infrastructure.getByRole("region", { name: "Availability" }),
  );
  expect(
    availability.getAllByText("Insufficient monitoring data"),
  ).toHaveLength(1);
  expect(availability.getAllByText("N/A")).toHaveLength(3);
  for (const coverage of [1, 2, 3]) {
    expect(
      availability.getByText(coverage.toFixed(1) + "% monitoring coverage"),
    ).toBeVisible();
  }
  expect(listEvents).not.toHaveBeenCalled();
});
