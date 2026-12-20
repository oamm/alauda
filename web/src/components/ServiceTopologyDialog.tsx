import {
  Background,
  BackgroundVariant,
  Handle,
  MarkerType,
  MiniMap,
  Position,
  ReactFlow,
  ReactFlowProvider,
  getViewportForBounds,
  useReactFlow,
  type Node,
  type NodeProps,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import {
  ArrowRight,
  Focus,
  Maximize,
  Minimize,
  Minus,
  Network,
  Pause,
  Play,
  Plus,
  RotateCcw,
  SquareArrowOutUpRight,
  X,
} from "lucide-react";
import { ServiceCategoryIcon } from "./ServiceCategoryIcon";
import { useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from "react";
import {
  AnimatedTopologyEdge,
  ObserveTopologyEdge,
  useTopologyEdgeVisibility,
  type TopologyFlowEdge,
} from "./AnimatedTopologyEdge";
import { getServiceTopology, type Endpoint } from "../api";
import { formatEndpointLabel } from "../lib/endpoint-form";
import {
  layoutTopology,
  nodeHeight,
  nodeWidth,
  type ServiceTopology,
  type TopologyDirection,
  type TopologyEdge,
  type TopologyNode,
} from "../lib/service-topology";
import { formatTimestamp } from "../utils/format";
import {
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  HealthStatus,
  IconButton,
  SearchInput,
  Select,
  Switch,
} from "./ui";
import "./service-topology.css";
import { RelativeTimeRangeSelect } from "./ui/relative-time-range-select";

const minZoom = 0.25;
const maxZoom = 2.5;
const scopeExplanation =
  "Topology based on observed service discovery, not actual network traffic.";
const noEdges: TopologyEdge[] = [];
const animationPreference = "alauda.topology.animations-paused";
const reducedMotionQuery = "(prefers-reduced-motion: reduce)";

function subscribeToReducedMotion(onChange: () => void) {
  const media = window.matchMedia?.(reducedMotionQuery);
  media?.addEventListener("change", onChange);
  return () => media?.removeEventListener("change", onChange);
}

function subscribeToVisibility(onChange: () => void) {
  document.addEventListener("visibilitychange", onChange);
  return () => document.removeEventListener("visibilitychange", onChange);
}
const directions = [
  ["both", "Both directions"],
  ["incoming", "Consumers"],
  ["outgoing", "Discovered services"],
];
type Selection = { kind: "node" | "edge"; id: string };

type FlowNode = Node<{
  resource: TopologyNode;
  root: boolean;
  emphasized: boolean;
  inspect: (id: string) => void;
}>;

function ResourceNode({ data, selected }: NodeProps<FlowNode>) {
  const { resource, root, emphasized } = data;
  const external = resource.type === "EXTERNAL";
  return (
    <div
      className="discovery-topology-node"
      data-root={root}
      data-external={external}
      data-emphasized={emphasized}
    >
      {[
        ["left", Position.Left],
        ["right", Position.Right],
        ["top", Position.Top],
      ].map(([side, position]) => (
        <span key={side} aria-hidden="true">
          <Handle id={side} type="source" position={position as Position} />
          <Handle id={side} type="target" position={position as Position} />
        </span>
      ))}
      <button
        type="button"
        className="nodrag nopan"
        aria-pressed={selected ?? false}
        onClick={() => data.inspect(resource.id)}
        title={resource.name}
        aria-label={
          resource.name +
          (resource.namespace ? ", " + resource.namespace : "") +
          (root ? ", focused service" : "") +
          (external ? ", external consumer" : "")
        }
      >
        {external ? <SquareArrowOutUpRight size={16} aria-hidden="true" /> : <ServiceCategoryIcon category={resource.category} />}
        <span className="discovery-topology-node-text">
          <strong>{resource.displayName || resource.name}</strong>
          <span className="discovery-topology-node-meta">
            {external
              ? "External consumer"
              : resource.healthStatus && (
                  <HealthStatus
                    status={resource.healthStatus}
                    variant="inline"
                  />
                )}
            {resource.instanceCount !== undefined && (
              <span>
                {resource.healthStatus && <span aria-hidden="true">· </span>}
                {resource.instanceCount}{" "}
                {resource.instanceCount === 1 ? "instance" : "instances"}
              </span>
            )}
          </span>
          {resource.namespace && <small>{resource.namespace}</small>}
        </span>
      </button>
    </div>
  );
}

const nodeTypes = { resource: ResourceNode };
const edgeTypes = { observation: AnimatedTopologyEdge };

type Props = {
  service: string;
  environment?: string;
  onNavigate: (id: string) => void;
  inline?: boolean;
  endpoints?: Endpoint[];
};

export default function ServiceTopologyDialog(props: Props) {
  return (
    <ReactFlowProvider>
      <TopologyContent {...props} />
    </ReactFlowProvider>
  );
}

export function ServiceTopologyView(props: Props) {
  return <ServiceTopologyDialog {...props} inline />;
}

function TopologyContent({ service, environment, onNavigate, inline, endpoints }: Props) {
  const flow = useReactFlow<FlowNode, TopologyFlowEdge>();
  const [root, setRoot] = useState(service);
  const [depth, setDepth] = useState<number>();
  const [direction, setDirection] = useState<TopologyDirection>("both");
  const [recency, setRecency] = useState("");
  const [external, setExternal] = useState(true);
  const [expanded, setExpanded] = useState<string[]>([]);
  const [selection, setSelection] = useState<Selection>();
  const [hovered, setHovered] = useState<string>();
  const [search, setSearch] = useState("");
  const [full, setFull] = useState(false);
  const surface = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!inline) return;
    const onFullscreenChange = () => setFull(document.fullscreenElement === surface.current);
    document.addEventListener("fullscreenchange", onFullscreenChange);
    return () => document.removeEventListener("fullscreenchange", onFullscreenChange);
  }, [inline]);
  useEffect(() => {
    if (!inline || !full) return;
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !document.fullscreenElement) setFull(false);
    };
    document.addEventListener("keydown", escape);
    return () => document.removeEventListener("keydown", escape);
  }, [inline, full]);

  async function toggleFullscreen() {
    if (inline && document.fullscreenElement === surface.current && full) {
      await document.exitFullscreen();
    } else if (inline && !full && surface.current?.requestFullscreen) {
      try {
        await surface.current.requestFullscreen();
      } catch {
        setFull(true);
      }
    } else setFull(!full);
  }
  const [requestEpoch, setRequestEpoch] = useState(0);
  const [cameraEpoch, setCameraEpoch] = useState(0);
  const [zoom, setZoom] = useState(1);
  const [initialized, setInitialized] = useState(false);
  const [animationsPaused, setAnimationsPaused] = useState(
    () => localStorage.getItem(animationPreference) === "true",
  );
  const reducedMotion = useSyncExternalStore(
    subscribeToReducedMotion,
    () => window.matchMedia?.(reducedMotionQuery)?.matches ?? false,
  );
  const pageVisible = useSyncExternalStore(
    subscribeToVisibility,
    () => document.visibilityState !== "hidden",
  );
  const motionDescription = useId();
  const animationsEnabled = !animationsPaused && !reducedMotion && pageVisible;
  const fitting = useRef("");
  const searchCenter = useRef("");
  const [graphRegion, setGraphRegion] = useState<HTMLDivElement | null>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const [response, setResponse] = useState<{
    key: string;
    scope: string;
    graph?: ServiceTopology;
    error?: string;
  }>();

  const params = new URLSearchParams({
    direction,
    includeExternal: String(external),
  });
  if (depth) params.set("depth", String(depth));
  if (environment) params.set("environment", environment);
  if (recency) params.set("lastObservedWithin", recency);
  if (expanded.length) params.set("expand", expanded.join(","));
  const query = params.toString();
  const scope = JSON.stringify([root, environment]);
  const key = JSON.stringify([scope, query, requestEpoch]);

  useEffect(() => {
    const controller = new AbortController();
    getServiceTopology(root, new URLSearchParams(query), controller.signal)
      .then((graph) => {
        if (!controller.signal.aborted) setResponse({ scope, key, graph });
      })
      .catch((failure: unknown) => {
        if (!controller.signal.aborted) {
          setResponse((previous) => ({
            scope,
            key,
            graph: previous?.scope === scope ? previous.graph : undefined,
            error:
              failure instanceof Error
                ? failure.message
                : "Unable to load service topology.",
          }));
        }
      });
    return () => controller.abort();
  }, [key, root, scope, query]);

  const graph = response?.scope === scope ? response.graph : undefined;
  const loading = response?.key !== key;
  const error = !loading && response?.error;
  const byID = useMemo(
    () => new Map(graph?.nodes.map((node) => [node.id, node])),
    [graph],
  );
  const positions = useMemo(
    () =>
      graph
        ? layoutTopology(graph)
        : new Map<string, { x: number; y: number }>(),
    [graph],
  );
  const rootNode = graph ? byID.get(graph.rootNodeId) : undefined;
  const activeEdge = graph?.edges.find(
    (edge) => edge.id === (selection?.kind === "edge" ? selection.id : hovered),
  );
  const inspectedEdge = selection?.kind === "edge" ? activeEdge : undefined;
  const observedEndpoint = endpoints?.find(
    ({ id }) => id === inspectedEdge?.reportedHealth?.targetEndpointId,
  );
  const [, refreshEvidenceExpiry] = useState(0);
  const observationExpiry = inspectedEdge?.reportedHealth?.expiresAt;
  useEffect(() => {
    if (!observationExpiry) return;
    const delay = Date.parse(observationExpiry) - Date.now();
    if (delay <= 0) return;
    const timer = setTimeout(() => refreshEvidenceExpiry(value => value + 1), delay);
    return () => clearTimeout(timer);
  }, [observationExpiry]);
  const staleObservation = !!observationExpiry && Date.parse(observationExpiry) <= Date.now();
  const selectedNode =
    selection?.kind === "node" ? byID.get(selection.id) : undefined;
  const visibleEdges = graph?.edges ?? noEdges;
  const hasPanel = Boolean(selectedNode || inspectedEdge);
  const { observe, limited: animationsLimited } = useTopologyEdgeVisibility(graphRegion, visibleEdges.length);

  const fit = useCallback(
    (centerRoot: boolean) => {
      const canvas = graphRegion;
      const points = [...positions.values()];
      if (!canvas || !points.length) return;
      let left = Math.min(...points.map((point) => point.x));
      let top = Math.min(...points.map((point) => point.y));
      let right = Math.max(...points.map((point) => point.x + nodeWidth));
      let bottom = Math.max(...points.map((point) => point.y + nodeHeight));
      if (centerRoot) {
        right = Math.max(right, -left);
        bottom = Math.max(bottom, -top);
        left = -right;
        top = -bottom;
      }
      const viewport = getViewportForBounds(
        { x: left, y: top, width: right - left, height: bottom - top },
        canvas.clientWidth,
        canvas.clientHeight,
        minZoom,
        1,
        "48px",
      );
      void flow.setViewport(viewport);
    },
    [flow, positions, graphRegion],
  );

  useEffect(() => {
    if (!initialized || !graph || loading || error) return;
    const fitKey = JSON.stringify([scope, cameraEpoch]);
    if (fitting.current === fitKey) return;
    const frame = requestAnimationFrame(() => {
      fitting.current = fitKey;
      fit(true);
    });
    return () => cancelAnimationFrame(frame);
  }, [initialized, graph, scope, cameraEpoch, fit, loading, error]);

  useEffect(() => {
    if (selection?.kind !== "node" || selection.id !== searchCenter.current)
      return;
    const position = positions.get(selection.id);
    if (!position) return;
    const frame = requestAnimationFrame(() => {
      const canvas = graphRegion;
      if (!canvas) return;
      searchCenter.current = "";
      const level = Math.max(flow.getZoom(), 0.7);
      void flow.setViewport({
        x: canvas.clientWidth / 2 - (position.x + nodeWidth / 2) * level,
        y: canvas.clientHeight / 2 - (position.y + nodeHeight / 2) * level,
        zoom: level,
      });
      canvas.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, [selection, flow, positions, graphRegion]);

  const selectNode = useCallback(
    (id: string) => setSelection({ kind: "node", id }),
    [],
  );
  const nodes = useMemo<FlowNode[]>(
    () =>
      (graph?.nodes ?? []).map((resource) => ({
        id: resource.id,
        position: positions.get(resource.id)!,
        type: "resource",
        width: nodeWidth,
        height: nodeHeight,
        selected: selectedNode?.id === resource.id,
        data: {
          resource,
          root: resource.id === graph?.rootNodeId,
          emphasized:
            activeEdge?.source === resource.id ||
            activeEdge?.target === resource.id,
          inspect: selectNode,
        },
      })),
    [graph, positions, selectedNode, activeEdge, selectNode],
  );

  const edges = useMemo<TopologyFlowEdge[]>(() => {
    const pairs = new Map<string, TopologyEdge[]>();
    for (const edge of visibleEdges) {
      const pair = JSON.stringify([edge.source, edge.target].sort());
      const values = pairs.get(pair) ?? [];
      values.push(edge);
      pairs.set(pair, values);
    }
    const edges: TopologyFlowEdge[] = [];
    const focusId = selectedNode?.id ?? graph?.rootNodeId;
    for (const group of pairs.values()) {
      group.forEach((edge, index) => {
        const forward =
          positions.get(edge.source)!.x < positions.get(edge.target)!.x;
        const same =
          positions.get(edge.source)!.x === positions.get(edge.target)!.x;
        const loop = edge.source === edge.target;
        const focused = edge.source === focusId || edge.target === focusId;
        let appearance: NonNullable<TopologyFlowEdge["data"]>["appearance"] = "default";
        if (inspectedEdge?.id === edge.id) appearance = "selected";
        else if (selectedNode && !focused) appearance = "dimmed";
        else if (hovered === edge.id) appearance = "hover";
        else if (selectedNode && focused) appearance = "adjacent";
        const color = appearance === "hover" || appearance === "selected" || appearance === "adjacent"
          ? "var(--accent)" : "var(--topology-edge)";
        edges.push({
          id: edge.id,
          source: edge.source,
          target: edge.target,
          type: "observation",
          sourceHandle: forward || loop ? "right" : "left",
          targetHandle: loop ? "top" : forward || same ? "left" : "right",
          ariaLabel: `${byID.get(edge.source)?.name} to ${byID.get(edge.target)?.name}, ${edge.environment}`,
          markerEnd: {
            type: MarkerType.ArrowClosed,
            width: 7,
            height: 7,
            color,
          },
          data: {
            route: loop ? "loop" : same ? "side" : "across",
            lane: same ? index * 16 : (index - (group.length - 1) / 2) * 30,
            appearance,
            external: byID.get(edge.source)?.type === "EXTERNAL",
            focused,
          },
        });
      });
    }
    return edges;
  }, [visibleEdges, positions, inspectedEdge, hovered, selectedNode, graph?.rootNodeId, byID]);

  const reset = () => {
    setRoot(service);
    setDepth(undefined);
    setDirection("both");
    setRecency("");
    setExternal(true);
    setExpanded([]);
    setSelection(undefined);
    setHovered(undefined);
    setSearch("");
    setCameraEpoch((value) => value + 1);
    setRequestEpoch((value) => value + 1);
  };

  const focusService = (name: string) => {
    setRoot(name);
    setExpanded([]);
    setSearch("");
    setSelection(undefined);
    setHovered(undefined);
  };

  const highlightedSearch = search.trim().toLowerCase();
  const matches = highlightedSearch
    ? (graph?.nodes ?? []).filter((node) =>
        [node.name, node.displayName, node.namespace].some((value) =>
          value?.toLowerCase().includes(highlightedSearch),
        ),
      )
    : [];
  const inspectSearchResult = (node: TopologyNode) => {
    searchCenter.current = node.id;
    selectNode(node.id);
    setSearch("");
  };
  const canResetRoot = root !== service;
  const filteredEmpty = recency !== "" || !external;
  const noConsumers = !visibleEdges.some(
    (edge) => edge.target === graph?.rootNodeId,
  );
  const noTargets = !visibleEdges.some(
    (edge) => edge.source === graph?.rootNodeId,
  );
  const showMissingSide = Boolean(
    visibleEdges.length && !graph?.metadata.truncated,
  );
  const contents = (
    <>
      <header className="topology-header">
        <Network size={20} aria-hidden="true" />
        <div>
          {inline ? <h2 ref={title}>Service topology</h2> : <DialogTitle tabIndex={-1} ref={title}>Service topology</DialogTitle>}
          <p title={rootNode?.name ?? root}>
            {rootNode?.displayName || root} ·{" "}
            {graph?.metadata.scopeLabel ?? (environment || "All environments")}
          </p>
          {!inline && <DialogDescription className="sr-only">{scopeExplanation}</DialogDescription>}
        </div>
        {canResetRoot && (
          <Button
            className="topology-return"
            size="sm"
            onClick={() => focusService(service)}
          >
            Return to original service
          </Button>
        )}
        {!inline && <IconButton
          className="topology-maximize"
          label={full ? "Restore modal size" : "Maximize topology"}
          onClick={() => void toggleFullscreen()}
          variant="ghost"
        >
          {full ? <Minimize /> : <Maximize />}
        </IconButton>}
      </header>
      <div className="topology-toolbar">
        <Select
          aria-label="Direction"
          value={direction}
          onChange={(event) => {
            setDirection(event.target.value as TopologyDirection);
            setExpanded([]);
          }}
        >
          {directions.map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
        <Select
          aria-label="Depth"
          disabled={!graph}
          value={depth ?? graph?.metadata.defaultDepth ?? 1}
          onChange={(event) => {
            setDepth(Number(event.target.value));
            setExpanded([]);
          }}
        >
          {Array.from(
            { length: graph?.metadata.maxDepth ?? 3 },
            (_, index) => index + 1,
          ).map((level) => (
            <option key={level} value={level}>
              {level} {level === 1 ? "level" : "levels"}
            </option>
          ))}
        </Select>
        <RelativeTimeRangeSelect
          label="Last observed"
          value={recency}
          presets={["24h", "7d", "30d"]}
          onChange={(value) => {
            setRecency(value);
            setExpanded([]);
          }}
        />
        <label className="topology-external">
          <Switch
            aria-label="External consumers"
            checked={external}
            onCheckedChange={(value) => {
              setExternal(value);
              setExpanded([]);
            }}
          />
          External consumers
        </label>
        <div className="topology-search">
          <SearchInput
            aria-label="Search topology nodes"
            placeholder="Search nodes…"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && matches[0]) {
                event.preventDefault();
                inspectSearchResult(matches[0]);
              }
              if (event.key === "Escape" && search) {
                event.preventDefault();
                setSearch("");
              }
            }}
          />
          {highlightedSearch && (
            <ul aria-label="Matching nodes">
              {matches.length ? (
                matches.map((node) => (
                  <li key={node.id}>
                    <button
                      type="button"
                      onClick={() => inspectSearchResult(node)}
                    >
                      <span className="service-category-label">
                        {node.category && <ServiceCategoryIcon category={node.category} size={14} />}
                        {node.displayName || node.name}
                      </span>
                      <small>
                        {[
                          node.name !== node.displayName ? node.name : "",
                          node.namespace,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </small>
                    </button>
                  </li>
                ))
              ) : (
                <li className="topology-no-matches">No matching nodes</li>
              )}
            </ul>
          )}
        </div>
        <div
          className="topology-camera"
          role="group"
          aria-label="Viewport controls"
        >
          <IconButton
            label="Zoom out"
            variant="ghost"
            disabled={!graph || zoom <= minZoom}
            onClick={() => void flow.zoomOut()}
          >
            <Minus />
          </IconButton>
          <span aria-label="Current zoom">{Math.round(zoom * 100)}%</span>
          <IconButton
            label="Zoom in"
            variant="ghost"
            disabled={!graph || zoom >= maxZoom}
            onClick={() => void flow.zoomIn()}
          >
            <Plus />
          </IconButton>
          <IconButton
            label="Fit to view"
            variant="ghost"
            disabled={!graph}
            onClick={() => fit(false)}
          >
            <Focus />
          </IconButton>
          <IconButton
            label={animationsPaused || reducedMotion ? "Resume animations" : "Pause animations"}
            variant="ghost"
            aria-disabled={reducedMotion}
            aria-describedby={reducedMotion ? motionDescription : undefined}
            onClick={() => {
              if (reducedMotion) return;
              const next = !animationsPaused;
              localStorage.setItem(animationPreference, String(next));
              setAnimationsPaused(next);
            }}
          >
            {animationsPaused || reducedMotion ? <Play /> : <Pause />}
          </IconButton>
          {reducedMotion && <span id={motionDescription} className="sr-only">Animations are disabled by your reduced motion preference.</span>}
          <IconButton label="Reset topology" variant="ghost" onClick={reset}>
            <RotateCcw />
          </IconButton>
          {inline && <IconButton label={full ? "Exit fullscreen" : "Fullscreen"} variant="ghost" onClick={() => void toggleFullscreen()}>{full ? <Minimize /> : <Maximize />}</IconButton>}
        </div>
      </div>
      <div className="topology-workspace" data-inspect={hasPanel}>
        <div
          className="topology-canvas"
          ref={setGraphRegion}
          tabIndex={-1}
          aria-label="Service discovery graph"
          role="region"
          aria-busy={loading}
          data-animations={animationsEnabled}
          data-animation-limit={animationsLimited}
        >
          <ObserveTopologyEdge.Provider value={observe}>
            <ReactFlow<FlowNode, TopologyFlowEdge>
              nodes={nodes}
              edges={edges}
              nodeTypes={nodeTypes}
              edgeTypes={edgeTypes}
              minZoom={minZoom}
              maxZoom={maxZoom}
              nodesDraggable={false}
              nodesConnectable={false}
              nodesFocusable={false}
              edgesFocusable={false}
              edgesReconnectable={false}
              elementsSelectable={false}
              deleteKeyCode={null}
              onInit={() => setInitialized(true)}
              onMove={(_, viewport) => setZoom(viewport.zoom)}
              onEdgeMouseEnter={(_, edge) => setHovered(edge.id)}
              onEdgeMouseLeave={() => setHovered(undefined)}
              onEdgeClick={(_, edge) =>
                setSelection({ kind: "edge", id: edge.id })
              }
              onPaneClick={() => setSelection(undefined)}
              proOptions={{ hideAttribution: true }}
            >
              {inline && nodes.length >= 12 && (
                <MiniMap
                  className="service-topology-minimap"
                  position="bottom-right"
                  style={{ width: 132, height: 90 }}
                  ariaLabel="Topology overview"
                  nodeColor="var(--accent)"
                  maskColor="color-mix(in srgb, var(--surface) 74%, transparent)"
                />
              )}
              <Background
                variant={BackgroundVariant.Dots}
                gap={18}
                size={1.3}
                color="var(--topology-grid)"
              />
            </ReactFlow>
          </ObserveTopologyEdge.Provider>
          {!loading && !error && graph && (
            <div className="topology-directions">
              {direction !== "outgoing" ? (
                <span>
                  Consumers
                  {showMissingSide && noConsumers && (
                    <small>
                      {filteredEmpty
                        ? "No matching consumers"
                        : "No consumers recorded"}
                    </small>
                  )}
                </span>
              ) : (
                <span />
              )}
              <span>Focused service</span>
              {direction !== "incoming" ? (
                <span>
                  Discovered services
                  {showMissingSide && noTargets && (
                    <small>
                      {filteredEmpty
                        ? "No matching discovered services"
                        : "No discovered services recorded"}
                    </small>
                  )}
                </span>
              ) : (
                <span />
              )}
            </div>
          )}
          {loading && (
            <p className="topology-overlay" role="status">
              Loading topology…
            </p>
          )}
          {error && (
            <div className="topology-overlay" role="alert">
              <strong>Unable to load topology</strong>
              <span>{error}</span>
              <Button
                size="sm"
                onClick={() => setRequestEpoch((value) => value + 1)}
              >
                Retry
              </Button>
            </div>
          )}
          {!loading && !error && graph && !visibleEdges.length && (
            <div className="topology-overlay topology-empty">
              {filteredEmpty
                ? "No relationships match the selected filters."
                : direction === "incoming"
                  ? "No consumers recorded"
                  : direction === "outgoing"
                    ? "No discovered services recorded"
                    : "No consumers recorded · No discovered services recorded"}
            </div>
          )}
        </div>
        {hasPanel && (
          <aside
            className="topology-inspector"
            aria-label="Topology inspection"
          >
            <div className="topology-inspector-heading">
              <h3>
                {selectedNode
                  ? selectedNode.displayName || selectedNode.name
                  : "Discovery relationship"}
              </h3>
              <IconButton
                label="Close inspection"
                variant="ghost"
                onClick={() => {
                  setSelection(undefined);
                  graphRegion?.focus();
                }}
              >
                <X />
              </IconButton>
            </div>
            {selectedNode && (
              <>
                <p>
                  {selectedNode.type === "EXTERNAL"
                    ? "External consumer"
                    : "Registered service"}
                </p>
                <dl>
                  <dt>Canonical name</dt>
                  <dd>{selectedNode.name}</dd>
                  {selectedNode.healthStatus && (
                    <>
                      <dt>Operational health</dt>
                      <dd>
                        <HealthStatus
                          status={selectedNode.healthStatus}
                          variant="inline"
                        />
                      </dd>
                    </>
                  )}
                  {selectedNode.namespace && (
                    <>
                      <dt>Namespace</dt>
                      <dd>{selectedNode.namespace}</dd>
                    </>
                  )}
                  <dt>Environment scope</dt>
                  <dd>{graph?.metadata.scopeLabel}</dd>
                  {selectedNode.instanceCount !== undefined && (
                    <>
                      <dt>Instances</dt>
                      <dd>{selectedNode.instanceCount}</dd>
                    </>
                  )}
                </dl>
                {selectedNode.serviceId && (
                  <div className="topology-inspector-actions">
                    {rootNode?.id !== selectedNode.id && (
                      <Button
                        size="sm"
                        onClick={() => focusService(selectedNode.name)}
                      >
                        Focus on this service
                      </Button>
                    )}
                    {selectedNode.canExpand && (
                      <Button
                        size="sm"
                        disabled={loading || expanded.length >= 50}
                        onClick={() =>
                          setExpanded((values) => [...values, selectedNode.id])
                        }
                      >
                        Expand relationships
                      </Button>
                    )}
                    <Button
                      size="sm"
                      onClick={() => onNavigate(selectedNode.serviceId!)}
                    >
                      Open service details
                    </Button>
                  </div>
                )}
                <h4>Discovery relationships</h4>
                <ul className="topology-edge-list">
                  {visibleEdges
                    .filter(
                      (edge) =>
                        edge.source === selectedNode.id ||
                        edge.target === selectedNode.id,
                    )
                    .map((edge) => (
                      <li key={edge.id}>
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() =>
                            setSelection({ kind: "edge", id: edge.id })
                          }
                        >
                          <span>
                            {byID.get(edge.source)?.name} →{" "}
                            {byID.get(edge.target)?.name}
                          </span>
                          <small>{edge.environment}</small>
                        </Button>
                      </li>
                    ))}
                </ul>
              </>
            )}
            {inspectedEdge && (
              <dl>
                <dt>Source</dt>
                <dd>{byID.get(inspectedEdge.source)?.name}</dd>
                <dt>Target</dt>
                <dd>{byID.get(inspectedEdge.target)?.name}</dd>
                <dt>Environment</dt>
                <dd>{inspectedEdge.environment}</dd>
                <dt>First discovered</dt>
                <dd>
                  <time dateTime={inspectedEdge.firstDiscoveredAt}>
                    {formatTimestamp(inspectedEdge.firstDiscoveredAt)}
                  </time>
                </dd>
                <dt>Last discovered</dt>
                <dd>
                  <time dateTime={inspectedEdge.lastDiscoveredAt}>
                    {formatTimestamp(inspectedEdge.lastDiscoveredAt)}
                  </time>
                </dd>
                <dt>Cumulative discoveries</dt>
                <dd>{BigInt(inspectedEdge.discoveryCount).toLocaleString()}</dd>
                <dt>Discovery identity trust</dt>
                <dd>Self-reported</dd>
                {inspectedEdge.reportedHealth && (
                  <>
                    <dt>Application health observation</dt>
                    <dd>
                      {!staleObservation && inspectedEdge.reportedHealth.conflicting && "Conflicting reports · "}
                      {staleObservation ? "Stale" : inspectedEdge.reportedHealth.status}
                    </dd>
                    <dt>Reporter</dt>
                    <dd>{inspectedEdge.reportedHealth.reporterInstance} · {inspectedEdge.reportedHealth.check}</dd>
                    {inspectedEdge.reportedHealth.targetInstanceId && <>
                      <dt>Target instance</dt><dd>{inspectedEdge.reportedHealth.targetInstanceId}</dd>
                    </>}
                    {inspectedEdge.reportedHealth.targetEndpointId && <>
                      <dt>Target endpoint</dt><dd>{observedEndpoint ? formatEndpointLabel(observedEndpoint) : inspectedEdge.reportedHealth.targetEndpointId}</dd>
                    </>}
                    <dt>Observed at</dt>
                    <dd>{formatTimestamp(inspectedEdge.reportedHealth.observedAt)}</dd>
                    <dt>Expires</dt>
                    <dd>{formatTimestamp(inspectedEdge.reportedHealth.expiresAt)}</dd>
                    <dt>Observation latency</dt>
                    <dd>{inspectedEdge.reportedHealth.durationMs} ms</dd>
                  </>
                )}
              </dl>
            )}
          </aside>
        )}
      </div>
      <footer className="topology-footer">
        <div className="topology-legend">
          <span>Node color {"\u00b7"} Operational health</span>
          <span>
            <i className="topology-root-swatch" />
            Focused service
          </span>
          <span>
            <i className="topology-external-swatch" />
            External consumer
          </span>
          <span>
            <i className="topology-relationship-swatch" aria-hidden="true"><ArrowRight size={16} /></i>
            Discovery relationship
          </span>
        </div>
        {graph && (
          <span>
            {graph.metadata.nodeCount}{" "}
            {graph.metadata.nodeCount === 1 ? "node" : "nodes"} ·{" "}
            {graph.metadata.edgeCount}{" "}
            {graph.metadata.edgeCount === 1 ? "relationship" : "relationships"}
          </span>
        )}
        <p>{scopeExplanation}</p>
        {graph?.metadata.truncated && (
          <p role="status">
            Topology limited to {graph.metadata.maxNodes} nodes and{" "}
            {graph.metadata.maxEdges} relationships. Refine the filters to
            explore additional relationships.
          </p>
        )}
        {graph?.metadata.trackingEnabled === false && (
          <p>
            Consumer tracking is disabled. Historical relationships may remain
            visible.
          </p>
        )}
      </footer>
    </>
  );
  if (inline) return <section ref={surface} className="topology-inline topology-dialog" aria-label="Service topology" data-state="open" data-full={full}>{contents}</section>;
  return (
    <DialogContent size="lg" className="topology-dialog" data-full={full} onOpenAutoFocus={(event) => { event.preventDefault(); title.current?.focus(); }}>
      {contents}
    </DialogContent>
  );
}
