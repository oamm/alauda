import type { ServiceCategoryIdentity } from "../api";

export type TopologyDirection = "both" | "incoming" | "outgoing";
export type TopologyNode = {
  category?: ServiceCategoryIdentity;
  id: string;
  serviceId?: string;
  name: string;
  displayName?: string;
  namespace?: string;
  type: "REGISTERED" | "EXTERNAL";
  healthStatus?: string;
  instanceCount?: number;
  layer: number;
  canExpand: boolean;
};
export type TopologyEdge = {
  id: string;
  source: string;
  target: string;
  environment: string;
  firstDiscoveredAt: string;
  lastDiscoveredAt: string;
  discoveryCount: string;
  identityTrust: "SELF_REPORTED";
  reportedHealth?: {
    evidenceSource?: string;
    targetInstanceId?: string;
    targetEndpointId?: string;
    status: string;
    check: string;
    reporterInstance: string;
    observedAt: string;
    expiresAt: string;
    durationMs: number;
    conflicting: boolean;
  };
};
export type ServiceTopology = {
  rootNodeId: string;
  nodes: TopologyNode[];
  edges: TopologyEdge[];
  metadata: {
    depth: number;
    defaultDepth: number;
    maxDepth: number;
    maxNodes: number;
    maxEdges: number;
    nodeCount: number;
    edgeCount: number;
    direction: TopologyDirection;
    environment?: string;
    scopeLabel: string;
    truncated: boolean;
    trackingEnabled: boolean;
  };
};

export const nodeWidth = 220;
export const nodeHeight = 72;
const horizontalStep = nodeWidth + 112;
const verticalStep = nodeHeight + 28;

export function layoutTopology(graph: ServiceTopology) {
  const positions = new Map<string, { x: number; y: number }>();
  const layers = new Map<number, TopologyNode[]>();
  for (const node of graph.nodes) {
    const level = layers.get(node.layer) ?? [];
    level.push(node);
    layers.set(node.layer, level);
  }
  const adjacency = new Map<string, string[]>();
  for (const { source, target } of graph.edges) {
    adjacency.set(source, [...(adjacency.get(source) ?? []), target]);
    adjacency.set(target, [...(adjacency.get(target) ?? []), source]);
  }
  const centerOfNeighbors = (id: string) => {
    const neighbors = (adjacency.get(id) ?? []).filter((neighbor) =>
      positions.has(neighbor),
    );
    return neighbors.length
      ? neighbors.reduce(
          (sum, neighbor) => sum + positions.get(neighbor)!.y,
          0,
        ) / neighbors.length
      : 0;
  };
  const orderedLayers = [...layers.keys()].sort(
    (a, b) => Math.abs(a) - Math.abs(b) || a - b,
  );
  for (const layer of orderedLayers) {
    const level = layers.get(layer)!;
    const order = level.map((node) => ({
      node,
      center: centerOfNeighbors(node.id),
    }));
    order.sort(
      (a, b) =>
        a.center - b.center ||
        a.node.name.localeCompare(b.node.name) ||
        a.node.id.localeCompare(b.node.id),
    );
    order.forEach(({ node }, index) =>
      positions.set(node.id, {
        x: layer * horizontalStep - nodeWidth / 2,
        y: (index - (order.length - 1) / 2) * verticalStep - nodeHeight / 2,
      }),
    );
  }
  return positions;
}
