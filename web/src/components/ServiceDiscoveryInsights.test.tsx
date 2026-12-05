import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import {
  listConsumerRelationships,
  type ConsumerInsights,
  type ConsumerRelationshipPage,
} from "../api";
import { identificationCoverage } from "./ConsumerRelationships";
import { ServiceRelationshipsPanel } from "./ServiceRelationshipsPanel";
import type { RelationshipDirection } from "./RelationshipIdentity";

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

function Panel({
  onNavigate,
  environment,
}: {
  onNavigate: (id: string) => void;
  environment?: string;
}) {
  const [direction, setDirection] =
    useState<RelationshipDirection>("consumers");
  return (
    <ServiceRelationshipsPanel
      service="gateway"
      insights={discovery}
      now={now}
      refreshVersion={0}
      environment={environment}
      onNavigate={onNavigate}
      direction={direction}
      onDirection={setDirection}
      onTopology={vi.fn()}
    />
  );
}

describe("Service relationships", () => {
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
    vi.mocked(listConsumerRelationships).mockImplementation(
      async (_service, direction) =>
        direction === "consumers"
          ? incoming
          : {
              ...incoming,
              items: [],
              pagination: { ...incoming.pagination, total: 0 },
            },
    );
    render(<Panel environment="production" onNavigate={onNavigate} />);
    expect(
      screen.getByRole("status", { name: /loading discovery/i }),
    ).toBeVisible();
    const table = await screen.findByRole("table", { name: "Consumers" });
    expect(within(table).getByText("production")).toBeVisible();
    expect(within(table).getByText("Registered")).toBeVisible();
    fireEvent.click(within(table).getByRole("link", { name: "order-service" }));
    expect(onNavigate).toHaveBeenCalledWith("order-id");
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();

    fireEvent.keyDown(screen.getByRole("tab", { name: /^Consumers/ }), {
      key: "ArrowRight",
    });
    expect(
      await screen.findByText("No observed discoveries by this service."),
    ).toBeVisible();
    const [, direction, parameters] = vi
      .mocked(listConsumerRelationships)
      .mock.calls.find(
        ([, direction, params]) =>
          direction === "dependencies" && params.get("pageSize") === "25",
      )!;
    expect(direction).toBe("dependencies");
    expect(parameters.get("environment")).toBe("production");
    expect(parameters.get("pageSize")).toBe("25");
  });

  it("shows errors with retry and keeps historical counts when tracking is disabled", async () => {
    let requests = 0;
    vi.mocked(listConsumerRelationships).mockImplementation(
      async (_service, direction) => {
        if (direction === "consumers" && ++requests === 1)
          throw new Error("Request unavailable");
        return {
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
        };
      },
    );
    render(<Panel onNavigate={vi.fn()} />);
    expect(
      await screen.findByText("Unable to load discovery relationships"),
    ).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(
      await screen.findByText(/Consumer tracking is disabled/),
    ).toBeVisible();
    expect(
      screen.getByText("No historical consumer relationships are available."),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "View topology" })).toBeEnabled();
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  });

  it("requests the next server page and resets to page one when changing classification", async () => {
    vi.mocked(listConsumerRelationships).mockImplementation(async (_service, direction, query) => {
      const page = Number(query.get("page"));
      const type = query.get("consumerType");
      const total = direction === "dependencies" ? 0 : type ? 1 : 29;
      return {
        ...incoming,
        items: total ? incoming.items : [],
        pagination: { page, pageSize: Number(query.get("pageSize")), total },
      };
    });
    render(<Panel onNavigate={vi.fn()} />);
    fireEvent.click(await screen.findByRole("button", { name: "Next page" }));
    await screen.findByText("Page 2");
    fireEvent.change(screen.getByRole("combobox", { name: "Filter consumer classification" }), {
      target: { value: "REGISTERED" },
    });
    await screen.findByText("Showing 1 of 1");
    const lastRequest = vi.mocked(listConsumerRelationships).mock.lastCall;
    expect(lastRequest?.[2].get("page")).toBe("1");
    expect(lastRequest?.[2].get("consumerType")).toBe("REGISTERED");
  });

  it("sends temporal bounds as last observation filters and preserves cumulative discoveries", async () => {
    vi.mocked(listConsumerRelationships).mockResolvedValue(incoming);
    render(<Panel onNavigate={vi.fn()} />);
    await screen.findByRole("table", { name: "Consumers" });
    fireEvent.click(screen.getByRole("button", { name: /All time/ }));
    fireEvent.click(
      await screen.findByRole("button", { name: "Last 24 hours" }),
    );
    await waitFor(() =>
      expect(
        vi
          .mocked(listConsumerRelationships)
          .mock.calls.some(
            ([, direction, query]) =>
              direction === "consumers" &&
              query.get("observedFrom") &&
              query.get("observedTo"),
          ),
      ).toBe(true),
    );
    expect(screen.getByText(/Discovery counts are cumulative/)).toBeVisible();
  });
});
