import { useEffect, useMemo, useRef, useState } from "react";
import {
  fit,
  groupColor,
  layout,
  radius,
  type Node,
  type View,
} from "./layout";
import type { Model } from "./model";

// A graph of wiki pages drawn in SVG. The layout is computed once per set of
// pages (layout.ts); panning, zooming and dragging only move what is drawn.
// Listeners and the size observer go with the component.
export function Graph({
  model,
  ids,
  selected,
  matches,
  labels = true,
  compact = false,
  onSelect,
  onOpen,
}: {
  model: Model;
  ids: Iterable<string>;
  // The page shown or picked: outlined, its neighbours lit.
  selected?: string;
  // Pages a search found; the others fade. Undefined: no search.
  matches?: Set<string>;
  labels?: boolean;
  // The side panel's small graph of one page's neighbours.
  compact?: boolean;
  onSelect: (path: string) => void;
  onOpen: (path: string) => void;
}) {
  const key = useMemo(() => [...ids].sort().join("\n"), [ids]);
  const graph = useMemo(
    () => layout(model, key ? key.split("\n") : [], compact),
    [model, key, compact],
  );
  const neighbours = useMemo(() => {
    const m = new Map<string, Set<string>>();
    for (const e of graph.edges) {
      if (!m.has(e.source.id)) m.set(e.source.id, new Set());
      if (!m.has(e.target.id)) m.set(e.target.id, new Set());
      m.get(e.source.id)!.add(e.target.id);
      m.get(e.target.id)!.add(e.source.id);
    }
    return m;
  }, [graph]);
  const groupIndex = useMemo(
    () => new Map(model.groups.map((g, i) => [g, i])),
    [model],
  );

  const svg = useRef<SVGSVGElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 });
  const [hover, setHover] = useState<string>();
  // Bumped when a dragged node moves, to draw it there.
  const [, setMoved] = useState(0);

  useEffect(() => {
    const el = svg.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) =>
      setSize({ w: e.contentRect.width, h: e.contentRect.height }),
    );
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  // A new layout, or the first size: show all of it.
  useEffect(() => {
    if (size.w && size.h) setView(fit(graph.nodes, size.w, size.h));
  }, [graph, size.w > 0 && size.h > 0]);

  // Zoom around the pointer. Not a React handler: it must not be passive.
  useEffect(() => {
    const el = svg.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = el.getBoundingClientRect();
      const px = e.clientX - r.left;
      const py = e.clientY - r.top;
      setView((v) => {
        const k = Math.max(
          0.2,
          Math.min(4, v.k * Math.exp(-e.deltaY * 0.0015)),
        );
        return {
          k,
          x: px - ((px - v.x) * k) / v.k,
          y: py - ((py - v.y) * k) / v.k,
        };
      });
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, []);

  // A press on the background pans; on a node, drags it. One that barely
  // moves is a click.
  const press = useRef<{
    node?: Node;
    x: number;
    y: number;
    vx: number;
    vy: number;
    moved: boolean;
  } | null>(null);
  const down = (e: React.PointerEvent, node?: Node) => {
    if (e.button !== 0) return;
    (e.currentTarget as Element).setPointerCapture?.(e.pointerId);
    press.current = {
      node,
      x: e.clientX,
      y: e.clientY,
      vx: view.x,
      vy: view.y,
      moved: false,
    };
    e.stopPropagation();
  };
  const move = (e: React.PointerEvent) => {
    const p = press.current;
    if (!p) return;
    const dx = e.clientX - p.x;
    const dy = e.clientY - p.y;
    if (!p.moved && Math.hypot(dx, dy) < 4) return;
    p.moved = true;
    if (p.node) {
      p.node.x! += e.movementX / view.k;
      p.node.y! += e.movementY / view.k;
      setMoved((n) => n + 1);
    } else setView((v) => ({ ...v, x: p.vx + dx, y: p.vy + dy }));
  };
  const up = () => {
    const p = press.current;
    press.current = null;
    if (p && !p.moved && p.node) onSelect(p.node.id);
  };

  const focus = hover ?? selected;
  const near = (id: string) =>
    !focus || id === focus || !!neighbours.get(focus)?.has(id);
  const lit = (id: string) => near(id) && (!matches || matches.has(id));
  const color = (id: string) =>
    groupColor(groupIndex.get(model.byPath.get(id)?.group ?? "") ?? 0);
  const title = (id: string) => {
    const t = model.byPath.get(id)?.title ?? id;
    return compact && t.length > 16 ? t.slice(0, 15) + "…" : t;
  };

  return (
    <svg
      ref={svg}
      className={"wiki-graph" + (compact ? " compact" : "")}
      role="img"
      aria-label={
        compact ? "Pages linked with this one" : "Graph of the wiki's pages"
      }
      onPointerDown={(e) => down(e)}
      onPointerMove={move}
      onPointerUp={up}
      onPointerCancel={() => (press.current = null)}
    >
      <g transform={`translate(${view.x},${view.y}) scale(${view.k})`}>
        <g className="wiki-graph-edges">
          {graph.edges.map((e) => {
            const on =
              !!focus && (e.source.id === focus || e.target.id === focus);
            return (
              <line
                key={e.source.id + "\n" + e.target.id}
                x1={e.source.x}
                y1={e.source.y}
                x2={e.target.x}
                y2={e.target.y}
                className={on ? "on" : focus ? "off" : undefined}
                strokeWidth={1 / view.k}
              />
            );
          })}
        </g>
        {graph.nodes.map((n) => {
          const r = radius(n, compact);
          const showLabel = compact || n.id === focus || (labels && lit(n.id));
          return (
            <g
              key={n.id}
              className={"wiki-graph-node" + (lit(n.id) ? "" : " faded")}
              transform={`translate(${n.x},${n.y})`}
              onPointerDown={(e) => down(e, n)}
              onPointerEnter={() => setHover(n.id)}
              onPointerLeave={() => setHover(undefined)}
              onDoubleClick={() => onOpen(n.id)}
            >
              <circle
                r={r}
                fill={color(n.id)}
                className={n.id === selected ? "selected" : undefined}
              />
              {showLabel && (
                <text
                  y={-r - 4}
                  fontSize={(compact ? 10 : 11) / Math.max(view.k, 0.75)}
                >
                  {title(n.id)}
                </text>
              )}
              <title>{model.byPath.get(n.id)?.title ?? n.id}</title>
            </g>
          );
        })}
      </g>
    </svg>
  );
}
