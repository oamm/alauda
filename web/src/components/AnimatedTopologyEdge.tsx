import { BaseEdge, type Edge, type EdgeProps } from "@xyflow/react";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";

const animationThreshold = 100;
export const ObserveTopologyEdge = createContext<
  (edge: SVGGElement) => () => void
>(() => () => {});

export type TopologyFlowEdge = Edge<{
  lane: number;
  route: "across" | "side" | "loop";
  appearance: "default" | "adjacent" | "hover" | "selected" | "dimmed";
  external: boolean;
  focused: boolean;
}>;

export function useTopologyEdgeVisibility(
  root: HTMLDivElement | null,
  edgeCount: number,
) {
  const edges = useRef(new Set<SVGGElement>());
  const visible = useRef(new Set<Element>());
  const observer = useRef<IntersectionObserver>();
  const [overLimit, setOverLimit] = useState(false);

  const observe = useCallback((edge: SVGGElement) => {
    edges.current.add(edge);
    if (observer.current) {
      edge.dataset.inView = "false";
      observer.current.observe(edge);
    }
    return () => {
      observer.current?.unobserve(edge);
      edges.current.delete(edge);
      if (visible.current.delete(edge))
        setOverLimit(visible.current.size > animationThreshold);
    };
  }, []);

  useEffect(() => {
    if (!root || typeof IntersectionObserver === "undefined") return;
    const renderedEdges = edges.current;
    const visibleEdges = visible.current;
    const intersection = new IntersectionObserver(
      (entries) => {
        if (observer.current !== intersection) return;
        for (const { target, isIntersecting } of entries) {
          const edge = target as SVGGElement;
          if (!renderedEdges.has(edge)) continue;
          edge.dataset.inView = String(isIntersecting);
          if (isIntersecting) visibleEdges.add(edge);
          else visibleEdges.delete(edge);
        }
        setOverLimit(visibleEdges.size > animationThreshold);
      },
      { root },
    );
    observer.current = intersection;
    for (const edge of renderedEdges) {
      edge.dataset.inView = "false";
      intersection.observe(edge);
    }
    return () => {
      intersection.disconnect();
      observer.current = undefined;
      visibleEdges.clear();
    };
  }, [root]);

  return {
    observe,
    limited:
      typeof IntersectionObserver === "undefined"
        ? edgeCount > animationThreshold
        : overLimit,
  };
}

export function AnimatedTopologyEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  data,
  markerEnd,
}: EdgeProps<TopologyFlowEdge>) {
  const observe = useContext(ObserveTopologyEdge);
  const region = useRef<SVGGElement>(null);
  useEffect(() => {
    if (region.current) return observe(region.current);
    return undefined;
  }, [observe]);

  const lane = data?.lane ?? 0;
  let path: string;
  if (data?.route === "loop") {
    const turn = 36 + Math.abs(lane);
    path = `M ${sourceX} ${sourceY} C ${sourceX + turn} ${sourceY}, ${sourceX + turn} ${targetY - turn}, ${targetX + turn / 2} ${targetY - turn} Q ${targetX} ${targetY - turn}, ${targetX} ${targetY}`;
  } else if (data?.route === "side") {
    const elbow = sourceX - 38 - Math.abs(lane);
    path = `M ${sourceX} ${sourceY} C ${elbow} ${sourceY}, ${elbow} ${targetY}, ${targetX} ${targetY}`;
  } else {
    const offset = (targetX - sourceX) * 0.45;
    path = `M ${sourceX} ${sourceY} C ${sourceX + offset} ${sourceY + lane}, ${targetX - offset} ${targetY + lane}, ${targetX} ${targetY}`;
  }
  return (
    <g
      ref={region}
      className="topology-relationship"
      data-appearance={data?.appearance}
      data-external={data?.external}
      data-focused={data?.focused}
      data-in-view={
        typeof IntersectionObserver === "undefined" ? "true" : "false"
      }
    >
      <BaseEdge
        id={id}
        path={path}
        markerEnd={markerEnd}
        interactionWidth={16}
      />
      <path
        d={path}
        className="topology-relationship-motion"
        aria-hidden="true"
      />
    </g>
  );
}
