import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { ComponentType, ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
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
    edges,
    edgeTypes,
    onEdgeMouseEnter,
    onEdgeMouseLeave,
    onEdgeClick,
  }: {
    nodes: Array<{
      id: string;
      data: { resource: { name: string }; inspect: (id: string) => void };
    }>;
    edges: Array<{ id: string; data: unknown }>;
    edgeTypes: { observation: ComponentType<Record<string, unknown>> };
    onEdgeMouseEnter: (event: unknown, edge: { id: string }) => void;
    onEdgeMouseLeave: () => void;
    onEdgeClick: (event: unknown, edge: { id: string }) => void;
  }) => (
    <div>
      {nodes.map((node) => (
        <button key={node.id} onClick={() => node.data.inspect(node.id)}>
          {node.data.resource.name}
        </button>
      ))}
      <svg>
        {edges.map((edge) => (
          <g
            key={edge.id}
            data-testid={edge.id}
            onMouseEnter={() => onEdgeMouseEnter(null, edge)}
            onMouseLeave={onEdgeMouseLeave}
            onClick={() => onEdgeClick(null, edge)}
          >
            <edgeTypes.observation
              {...edge}
              sourceX={0}
              sourceY={100}
              targetX={100}
              targetY={100}
            />
          </g>
        ))}
      </svg>
    </div>
  ),
  useReactFlow: () => view,
  MarkerType: { ArrowClosed: "arrowclosed" },
  BackgroundVariant: { Dots: "dots" },
  Background: () => null,
  BaseEdge: ({ path }: { path: string }) => (
    <path className="react-flow__edge-path" d={path} />
  ),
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
  const preference = "alauda.topology.animations-paused";
  beforeEach(() => {
    vi.mocked(getServiceTopology).mockReset();
    localStorage.removeItem(preference);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    localStorage.removeItem(preference);
  });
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

  const canvas = () =>
    screen.getByRole("region", { name: "Service discovery graph" });
  const relationship = (id: string) =>
    screen.getByTestId(id).querySelector(".topology-relationship")!;

  it("pauses, remembers the preference across modal opens, and resumes without refetching", async () => {
    vi.mocked(getServiceTopology).mockResolvedValue(graph);
    const content = () => (
      <ServiceTopologyDialog service="api" onNavigate={vi.fn()} />
    );
    const { rerender } = render(<Dialog open>{content()}</Dialog>);
    await screen.findByTestId("edge-id");
    expect(canvas()).toHaveAttribute("data-animations", "true");
    fireEvent.click(screen.getByRole("button", { name: "Pause animations" }));
    expect(canvas()).toHaveAttribute("data-animations", "false");
    expect(getServiceTopology).toHaveBeenCalledTimes(1);
    rerender(<Dialog open={false} />);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    rerender(<Dialog open>{content()}</Dialog>);
    expect(canvas()).toHaveAttribute("data-animations", "false");
    fireEvent.click(screen.getByRole("button", { name: "Resume animations" }));
    expect(canvas()).toHaveAttribute("data-animations", "true");
    expect(localStorage.getItem(preference)).toBe("false");
  });

  it("honors reduced motion from the first render and stops while the document is hidden", () => {
    vi.mocked(getServiceTopology).mockResolvedValue(graph);
    const media = Object.assign(new EventTarget(), { matches: true });
    vi.stubGlobal(
      "matchMedia",
      vi.fn(() => media),
    );
    const visible = vi
      .spyOn(document, "visibilityState", "get")
      .mockReturnValue("visible");
    open();
    expect(canvas()).toHaveAttribute("data-animations", "false");
    const button = screen.getByRole("button", { name: "Resume animations" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(button);
    expect(localStorage.getItem(preference)).toBeNull();
    act(() => {
      media.matches = false;
      media.dispatchEvent(new Event("change"));
    });
    expect(canvas()).toHaveAttribute("data-animations", "true");
    visible.mockReturnValue("hidden");
    fireEvent(document, new Event("visibilitychange"));
    expect(canvas()).toHaveAttribute("data-animations", "false");
    visible.mockReturnValue("visible");
    fireEvent(document, new Event("visibilitychange"));
    expect(canvas()).toHaveAttribute("data-animations", "true");
  });

  it("styles hovered, selected, external, adjacent and dimmed relationships on the existing path", async () => {
    const incoming = graph.edges[0];
    vi.mocked(getServiceTopology).mockResolvedValue({
      ...graph,
      nodes: [
        ...graph.nodes,
        {
          id: "external-id",
          name: "external",
          type: "EXTERNAL",
          layer: -1,
          canExpand: false,
        },
      ],
      edges: [
        incoming,
        { ...incoming, id: "outgoing", source: "api-id", target: "queue-id" },
        {
          ...incoming,
          id: "external-edge",
          source: "external-id",
          target: "queue-id",
        },
      ],
    });
    open();
    const edge = await screen.findByTestId("edge-id");
    const staticPath = edge.querySelector(".react-flow__edge-path");
    expect(edge.querySelector(".topology-relationship-motion")).toHaveAttribute(
      "d",
      staticPath?.getAttribute("d"),
    );
    expect(relationship("edge-id")).toHaveAttribute(
      "data-appearance",
      "default",
    );
    expect(relationship("external-edge")).toHaveAttribute(
      "data-external",
      "true",
    );
    fireEvent.mouseEnter(edge);
    expect(relationship("edge-id")).toHaveAttribute("data-appearance", "hover");
    fireEvent.click(edge);
    expect(relationship("edge-id")).toHaveAttribute(
      "data-appearance",
      "selected",
    );
    fireEvent.mouseLeave(edge);
    fireEvent.click(screen.getByRole("button", { name: "api" }));
    expect(relationship("edge-id")).toHaveAttribute(
      "data-appearance",
      "adjacent",
    );
    expect(relationship("outgoing")).toHaveAttribute(
      "data-appearance",
      "adjacent",
    );
    expect(relationship("external-edge")).toHaveAttribute(
      "data-appearance",
      "dimmed",
    );
  });

  it("restricts motion to the focused or selected node when over 100 relationships are in view", async () => {
    const observed = new Set<Element>();
    const disconnect = vi.fn();
    let report: IntersectionObserverCallback;
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(callback: IntersectionObserverCallback) {
          report = callback;
        }
        observe(element: Element) {
          observed.add(element);
        }
        unobserve(element: Element) {
          observed.delete(element);
        }
        disconnect = disconnect;
      },
    );
    const rootEdge = graph.edges[0];
    const edges = [
      rootEdge,
      ...Array.from({ length: 100 }, (_, index) => ({
        ...rootEdge,
        id: `worker-${index}`,
        source: "worker-id",
        target: "queue-id",
      })),
    ];
    vi.mocked(getServiceTopology).mockResolvedValue({ ...graph, edges });
    const { unmount } = render(
      <Dialog open>
        <ServiceTopologyDialog service="api" onNavigate={vi.fn()} />
      </Dialog>,
    );
    await screen.findByTestId("worker-99");
    expect(observed.size).toBe(101);
    const notifyVisibility = (targets: Element[], isIntersecting: boolean) =>
      act(() => {
        report(
          targets.map(
            (target) =>
              ({ target, isIntersecting }) as IntersectionObserverEntry,
          ),
          {} as IntersectionObserver,
        );
      });
    notifyVisibility([...observed], true);
    expect(canvas()).toHaveAttribute("data-animation-limit", "true");
    expect(relationship("edge-id")).toHaveAttribute("data-focused", "true");
    expect(relationship("worker-99")).toHaveAttribute("data-focused", "false");
    fireEvent.click(screen.getByRole("button", { name: "queue" }));
    expect(relationship("edge-id")).toHaveAttribute(
      "data-appearance",
      "dimmed",
    );
    expect(relationship("worker-99")).toHaveAttribute("data-focused", "true");
    notifyVisibility([relationship("worker-99")], false);
    expect(relationship("worker-99")).toHaveAttribute("data-in-view", "false");
    expect(canvas()).toHaveAttribute("data-animation-limit", "false");
    unmount();
    expect(disconnect).toHaveBeenCalledOnce();
  });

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
