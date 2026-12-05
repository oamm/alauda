import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { getServiceTopology } from "../api";
import { layoutTopology, type ServiceTopology } from "../lib/service-topology";
import ServiceTopologyDialog from "./ServiceTopologyDialog";
import { Dialog } from "./ui";

const view = vi.hoisted(() => ({
  getZoom: vi.fn(() => 1),
  setViewport: vi.fn(),
  zoomIn: vi.fn(),
  zoomOut: vi.fn(),
}));
vi.mock("../api", () => ({ getServiceTopology: vi.fn() }));
vi.mock("@xyflow/react", () => ({
  ReactFlowProvider: ({ children }: { children: ReactNode }) => children,
  ReactFlow: ({
    nodes,
  }: {
    nodes: Array<{
      id: string;
      data: { resource: { name: string }; inspect: (id: string) => void };
    }>;
  }) => (
    <div>
      {nodes.map((node) => (
        <button key={node.id} onClick={() => node.data.inspect(node.id)}>
          {node.data.resource.name}
        </button>
      ))}
    </div>
  ),
  useReactFlow: () => view,
  MarkerType: { ArrowClosed: "arrowclosed" },
  BackgroundVariant: { Dots: "dots" },
  Background: () => null,
}));

const graph: ServiceTopology = {
  rootNodeId: "api-id",
  nodes: [
    {
      id: "api-id",
      name: "api",
      serviceId: "api-id",
      type: "REGISTERED",
      namespace: "prod",
      instanceCount: 2,
      healthStatus: "Healthy",
      layer: 0,
      canExpand: false,
    },
    {
      id: "worker-id",
      name: "worker",
      serviceId: "worker-id",
      type: "REGISTERED",
      namespace: "prod",
      layer: -1,
      canExpand: true,
    },
    {
      id: "queue-id",
      name: "queue",
      serviceId: "queue-id",
      type: "REGISTERED",
      namespace: "prod",
      layer: 1,
      canExpand: true,
    },
  ],
  edges: [
    {
      id: "edge-id",
      source: "worker-id",
      target: "api-id",
      environment: "prod",
      firstDiscoveredAt: "2026-12-01T00:00:00Z",
      lastDiscoveredAt: "2026-12-03T00:00:00Z",
      discoveryCount: "12",
      identityTrust: "SELF_REPORTED",
    },
  ],
  metadata: {
    nodeCount: 3,
    edgeCount: 1,
    direction: "both",
    depth: 1,
    defaultDepth: 1,
    maxDepth: 3,
    maxNodes: 100,
    maxEdges: 500,
    truncated: false,
    trackingEnabled: true,
    scopeLabel: "Production",
  },
};

describe("Service topology", () => {
  beforeEach(() => vi.mocked(getServiceTopology).mockReset());
  function open(onNavigate = vi.fn()) {
    render(
      <Dialog open>
        <ServiceTopologyDialog
          service="api"
          environment="prod"
          onNavigate={onNavigate}
        />
      </Dialog>,
    );
    return screen.getByRole("dialog", { name: "Service topology" });
  }

  it("lays out the root between incoming and outgoing layers deterministically", () => {
    const positions = layoutTopology(graph);
    expect(positions.get("worker-id")!.x).toBeLessThan(
      positions.get("api-id")!.x,
    );
    expect(positions.get("queue-id")!.x).toBeGreaterThan(
      positions.get("api-id")!.x,
    );
    expect(
      layoutTopology({ ...graph, nodes: [...graph.nodes].reverse() }),
    ).toEqual(positions);
  });

  it("inherits scope, inspects persisted relationships, expands, focuses and resets", async () => {
    vi.mocked(getServiceTopology).mockResolvedValue(graph);
    const dialog = open();
    expect(within(dialog).getByRole("status")).toHaveTextContent(
      "Loading topology",
    );
    await within(dialog).findByText("api · Production");
    expect(
      vi.mocked(getServiceTopology).mock.calls[0][1].get("environment"),
    ).toBe("prod");

    fireEvent.change(within(dialog).getByRole("searchbox"), {
      target: { value: "worker" },
    });
    fireEvent.keyDown(within(dialog).getByRole("searchbox"), { key: "Enter" });
    const pane = within(dialog).getByRole("complementary", {
      name: "Topology inspection",
    });
    await waitFor(() => expect(view.setViewport).toHaveBeenCalled());
    fireEvent.click(
      within(pane).getByRole("button", { name: "Expand relationships" }),
    );
    await waitFor(() =>
      expect(
        vi.mocked(getServiceTopology).mock.lastCall?.[1].get("expand"),
      ).toBe("worker-id"),
    );

    fireEvent.click(within(pane).getByRole("button", { name: /worker → api/ }));
    expect(within(pane).getByText("Self-reported")).toBeVisible();
    fireEvent.click(within(dialog).getByRole("button", { name: "worker" }));
    fireEvent.click(
      within(pane).getByRole("button", { name: "Focus on this service" }),
    );
    await waitFor(() =>
      expect(vi.mocked(getServiceTopology).mock.lastCall?.[0]).toBe("worker"),
    );

    fireEvent.click(
      within(dialog).getByRole("button", { name: "Reset topology" }),
    );
    await waitFor(() =>
      expect(vi.mocked(getServiceTopology).mock.lastCall?.[0]).toBe("api"),
    );
    expect(
      vi.mocked(getServiceTopology).mock.lastCall?.[1].get("expand"),
    ).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Zoom in" }));
    expect(view.zoomIn).toHaveBeenCalled();
  });

  it("keeps errors retryable and ignores stale responses after a filter change", async () => {
    let finishOld!: (value: ServiceTopology) => void;
    vi.mocked(getServiceTopology)
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            finishOld = resolve;
          }),
      )
      .mockRejectedValueOnce(new Error("Network error"))
      .mockResolvedValueOnce({
        ...graph,
        nodes: [graph.nodes[0]],
        edges: [],
        metadata: {
          ...graph.metadata,
          trackingEnabled: false,
          nodeCount: 1,
          edgeCount: 0,
        },
      });
    const dialog = open();
    fireEvent.change(
      within(dialog).getByRole("combobox", { name: "Direction" }),
      { target: { value: "incoming" } },
    );
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Network error",
    );
    await act(async () => finishOld(graph));
    expect(within(dialog).getByRole("alert")).toBeVisible();
    expect(vi.mocked(getServiceTopology).mock.calls[0][2].aborted).toBe(true);
    fireEvent.click(within(dialog).getByRole("button", { name: "Retry" }));
    expect(
      await within(dialog).findByText("No consumers recorded"),
    ).toBeVisible();
    expect(
      within(dialog).getByText(/Consumer tracking is disabled/),
    ).toBeVisible();
  });
});
