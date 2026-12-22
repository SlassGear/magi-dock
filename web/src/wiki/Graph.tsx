import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Maximize, Minus, Plus } from "lucide-react";
import {
  drawnRadius,
  fit,
  groupColor,
  layout,
  nearest,
  placeTitles,
  titleReach,
  zoomAt,
  type Node,
  type View,
} from "./layout";
import type { Model } from "./model";

// How far from a dot's centre a press still means it, in screen pixels.
const REACH = { touch: 22, mouse: 8 };
// How far a press moves before it is a drag.
const SLOP = { touch: 8, mouse: 4 };
const kind = (e: { pointerType: string }) =>
  e.pointerType === "touch" ? "touch" : "mouse";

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

  const title = (id: string) => {
    const t = model.byPath.get(id)?.title ?? id;
    return compact && t.length > 16 ? t.slice(0, 15) + "…" : t;
  };

  const svg = useRef<SVGSVGElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 });
  const [hover, setHover] = useState<string>();
  // Bumped when a dragged node moves, to draw it there.
  const [moved, setMoved] = useState(0);
  // Whether the user has moved the view: until then it shows everything.
  const touched = useRef(false);

  useEffect(() => {
    const el = svg.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) =>
      setSize({ w: e.contentRect.width, h: e.contentRect.height }),
    );
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const fontSize = compact ? 10 : 11;
  const showAll = () =>
    fit(graph.nodes, size.w, size.h, (n) => titleReach(title(n.id), fontSize));
  // A new layout, or a new size before the user moved the view: show all of
  // it. After that, a new size keeps what is in the middle there.
  const last = useRef({ graph, w: 0, h: 0 });
  useLayoutEffect(() => {
    const was = last.current;
    if (!size.w || !size.h) return;
    last.current = { graph, ...size };
    if (was.graph !== graph || !was.w) touched.current = false;
    if (!touched.current) setView(showAll());
    else
      setView((v) => ({
        ...v,
        x: v.x + (size.w - was.w) / 2,
        y: v.y + (size.h - was.h) / 2,
      }));
  }, [graph, size]);

  const at = (e: { clientX: number; clientY: number }) => {
    const r = svg.current!.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };
  const zoom = (factor: number, x = size.w / 2, y = size.h / 2) => {
    touched.current = true;
    setView((v) => zoomAt(v, factor, x, y));
  };
  // Zoom around the pointer. Not a React handler: it must not be passive.
  const onWheel = useRef<(e: WheelEvent) => void>(() => {});
  onWheel.current = (e) => {
    e.preventDefault();
    const p = at(e);
    zoom(Math.exp(-e.deltaY * 0.0015), p.x, p.y);
  };
  useEffect(() => {
    const el = svg.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => onWheel.current(e);
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, []);

  // One pointer pans, or drags the node a mouse pressed (a finger covers too
  // much of the graph to aim at one). Two zoom and pan around their middle.
  // A press that barely moves is a click on the closest node.
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const press = useRef<{
    node?: Node;
    x: number;
    y: number;
    moved: boolean;
  } | null>(null);
  // When a click last picked a node.
  const picked = useRef(-Infinity);
  const down = (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture?.(e.pointerId);
    const p = at(e);
    pointers.current.set(e.pointerId, p);
    if (press.current && pointers.current.size > 1) {
      press.current.moved = true;
      press.current.node = undefined;
      return;
    }
    const node =
      kind(e) === "mouse"
        ? nearest(graph.nodes, view, p.x, p.y, REACH.mouse, compact)
        : undefined;
    press.current = { ...p, moved: false, node };
    if (node) setHover(node.id);
  };
  const move = (e: React.PointerEvent) => {
    const p = press.current;
    // Lit is what a click here would pick.
    if (!p && kind(e) === "mouse") {
      const { x, y } = at(e);
      setHover(nearest(graph.nodes, view, x, y, REACH.mouse, compact)?.id);
    }
    let from = pointers.current.get(e.pointerId);
    if (!p || !from) return;
    const now = at(e);
    if (pointers.current.size > 1) {
      const [a0, b0] = [...pointers.current.values()];
      pointers.current.set(e.pointerId, now);
      const [a, b] = [...pointers.current.values()];
      const spread = (s: typeof a, t: typeof a) =>
        Math.max(1, Math.hypot(s.x - t.x, s.y - t.y));
      const factor = spread(a, b) / spread(a0, b0);
      const mx = (a0.x + b0.x) / 2;
      const my = (a0.y + b0.y) / 2;
      const dx = (a.x + b.x) / 2 - mx;
      const dy = (a.y + b.y) / 2 - my;
      touched.current = true;
      setView((v) => {
        const z = zoomAt(v, factor, mx, my);
        return { ...z, x: z.x + dx, y: z.y + dy };
      });
      return;
    }
    pointers.current.set(e.pointerId, now);
    if (!p.moved) {
      if (Math.hypot(now.x - p.x, now.y - p.y) < SLOP[kind(e)]) return;
      p.moved = true;
      from = p;
    }
    const dx = now.x - from.x;
    const dy = now.y - from.y;
    touched.current = true;
    if (p.node) {
      p.node.x! += dx / view.k;
      p.node.y! += dy / view.k;
      setMoved((n) => n + 1);
    } else setView((v) => ({ ...v, x: v.x + dx, y: v.y + dy }));
  };
  const release = (e: React.PointerEvent, click: boolean) => {
    if (!pointers.current.delete(e.pointerId) || pointers.current.size) return;
    const p = press.current;
    press.current = null;
    if (kind(e) === "mouse") {
      // Let go outside, or over what covers the graph, it is on no node.
      const now = at(e);
      const over = svg.current?.contains(
        document.elementFromPoint(e.clientX, e.clientY),
      );
      setHover(
        over
          ? nearest(graph.nodes, view, now.x, now.y, REACH.mouse, compact)?.id
          : undefined,
      );
    }
    if (!click || !p || p.moved) return;
    const n =
      p.node ?? nearest(graph.nodes, view, p.x, p.y, REACH[kind(e)], compact);
    if (!n) return;
    // A click in the small graph opens a page and draws its graph instead: the
    // second one of a double-click was not meant for what is there now.
    if (compact && e.timeStamp - picked.current < 400) return;
    picked.current = e.timeStamp;
    onSelect(n.id);
  };

  const focus = hover ?? selected;
  const near = (id: string) =>
    !focus || id === focus || !!neighbours.get(focus)?.has(id);
  const lit = (id: string) => near(id) && (!matches || matches.has(id));
  const color = (id: string) =>
    groupColor(groupIndex.get(model.byPath.get(id)?.group ?? "") ?? 0);

  const k = view.k;
  // The page in focus first, then the most linked.
  const titles = useMemo(
    () =>
      placeTitles(
        graph.nodes
          .filter((n) => compact || n.id === focus || (labels && lit(n.id)))
          .sort(
            (a, b) =>
              +(b.id === focus) - +(a.id === focus) || b.degree - a.degree,
          )
          .map((node) => ({ node, text: title(node.id) })),
        k,
        fontSize,
        compact,
      ),
    [graph, model, k, focus, matches, labels, compact, moved],
  );
  // Panning moves the drawing without drawing it again.
  const drawing = useMemo(
    () => (
      <>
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
                strokeWidth={1 / k}
              />
            );
          })}
        </g>
        {graph.nodes.map((n) => {
          const r = drawnRadius(n, k, compact);
          return (
            <g
              key={n.id}
              className={"wiki-graph-node" + (lit(n.id) ? "" : " faded")}
              transform={`translate(${n.x},${n.y})`}
            >
              <circle
                r={r}
                fill={color(n.id)}
                className={n.id === selected ? "selected" : undefined}
              />
              {titles.has(n.id) && (
                <text y={-r - 4 / k} fontSize={fontSize / k}>
                  {title(n.id)}
                </text>
              )}
              <title>{model.byPath.get(n.id)?.title ?? n.id}</title>
            </g>
          );
        })}
      </>
    ),
    [graph, model, k, focus, selected, matches, titles, compact, moved],
  );

  return (
    <>
      <svg
        ref={svg}
        className={"wiki-graph" + (compact ? " compact" : "")}
        role="img"
        aria-label={
          compact ? "Pages linked with this one" : "Graph of the wiki's pages"
        }
        onPointerDown={down}
        onPointerMove={move}
        onPointerLeave={() => !press.current && setHover(undefined)}
        onPointerUp={(e) => release(e, true)}
        onPointerCancel={(e) => release(e, false)}
        onDoubleClick={(e) => {
          if (compact) return;
          const p = at(e);
          const n = nearest(graph.nodes, view, p.x, p.y, REACH.mouse, compact);
          if (n) onOpen(n.id);
        }}
      >
        <g transform={`translate(${view.x},${view.y}) scale(${k})`}>
          {drawing}
        </g>
      </svg>
      {!compact && (
        <div className="wiki-graph-zoom" role="group" aria-label="Zoom">
          <button
            type="button"
            aria-label="Zoom in"
            title="Zoom in"
            onClick={() => zoom(1.4)}
          >
            <Plus size={16} />
          </button>
          <button
            type="button"
            aria-label="Zoom out"
            title="Zoom out"
            onClick={() => zoom(1 / 1.4)}
          >
            <Minus size={16} />
          </button>
          <button
            type="button"
            aria-label="Show the whole graph"
            title="Show the whole graph"
            onClick={() => {
              touched.current = false;
              setView(showAll());
            }}
          >
            <Maximize size={15} />
          </button>
        </div>
      )}
    </>
  );
}
