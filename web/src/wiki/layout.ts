import {
  forceCenter,
  forceCollide,
  forceLink,
  forceManyBody,
  forceSimulation,
  forceX,
  forceY,
  type SimulationNodeDatum,
} from "d3-force";
import type { Model } from "./model";

export type Node = SimulationNodeDatum & { id: string; degree: number };
export type Edge = { source: Node; target: Node };
export type Layout = { nodes: Node[]; edges: Edge[] };

// Places the pages in `ids` and the links between them. The simulation runs
// to rest here, at once, and is thrown away: nothing keeps ticking while the
// graph is shown (docs/architecture.md#wiki-browser).
export function layout(
  model: Model,
  ids: Iterable<string>,
  compact = false,
): Layout {
  const keep = new Set(ids);
  const nodes: Node[] = [];
  const byId = new Map<string, Node>();
  for (const id of keep) {
    if (!model.byPath.has(id)) continue;
    const n: Node = { id, degree: 0 };
    nodes.push(n);
    byId.set(id, n);
  }
  const edges: Edge[] = [];
  for (const n of nodes)
    for (const t of model.byPath.get(n.id)!.links) {
      const m = byId.get(t);
      if (!m) continue;
      edges.push({ source: n, target: m });
      n.degree++;
      m.degree++;
    }
  // Seeded positions on a spiral, so the same wiki lays out the same way.
  nodes.forEach((n, i) => {
    const a = i * 2.39996;
    const r = 10 * Math.sqrt(i + 1);
    n.x = r * Math.cos(a);
    n.y = r * Math.sin(a);
  });
  const sim = forceSimulation(nodes)
    .force("link", forceLink<Node, Edge>(edges).distance(compact ? 50 : 70))
    .force("charge", forceManyBody().strength(compact ? -150 : -260))
    .force("center", forceCenter(0, 0))
    .force("x", forceX(0).strength(0.05))
    .force("y", forceY(0).strength(0.07))
    .force("collide", forceCollide(compact ? 12 : 16))
    .stop();
  const ticks = Math.ceil(
    Math.log(sim.alphaMin()) / Math.log(1 - sim.alphaDecay()),
  );
  sim.tick(ticks);
  sim.stop();
  return { nodes, edges };
}

export const radius = (n: Node, compact = false) =>
  (compact ? 4 : 4.5) + Math.sqrt(n.degree) * (compact ? 1.6 : 2.4);

// The size a dot is drawn at: zoomed out it stops shrinking with the graph,
// so that it can still be seen and told from a smaller one.
export const drawnRadius = (n: Node, k: number, compact = false) =>
  radius(n, compact) * Math.max(1, 0.7 / k);

// Theme colors for groups: the terminal palette every theme defines, so the
// graph follows the theme without colors of its own.
const SWATCHES = [4, 2, 3, 5, 6, 1, 12, 10, 11, 13, 14, 9];
export const groupColor = (i: number) =>
  `var(--ansi-${SWATCHES[i % SWATCHES.length]})`;

export type View = { x: number; y: number; k: number };

// About how wide a title is, in ems: CJK characters are square.
const ems = (text: string) => {
  let w = 0;
  for (const c of text) w += c >= "\u2e80" ? 1 : 0.52;
  return w;
};

// How far a title `size` pixels high reaches to each side of its dot.
export const titleReach = (text: string, size: number) =>
  (ems(text) * size) / 2 + 2;

// The view that shows every node in a w × h box, and room for its title:
// `reach` screen pixels to each side, whatever the zoom.
export function fit(
  nodes: Node[],
  w: number,
  h: number,
  reach: (n: Node) => number,
  pad = 24,
): View {
  if (!nodes.length || !w || !h) return { x: w / 2, y: h / 2, k: 1 };
  // A long title does not take the room from the graph.
  const sides = nodes.map((n) => Math.min(reach(n), w / 5));
  const box = (k: number) => {
    let x0 = Infinity,
      x1 = -Infinity,
      y0 = Infinity,
      y1 = -Infinity;
    nodes.forEach((n, i) => {
      x0 = Math.min(x0, n.x! * k - sides[i]);
      x1 = Math.max(x1, n.x! * k + sides[i]);
      y0 = Math.min(y0, n.y! * k - 28);
      y1 = Math.max(y1, n.y! * k + 12);
    });
    return { x0, x1, y0, y1 };
  };
  let lo = 0.2;
  let hi = 2;
  for (let i = 0; i < 20; i++) {
    const k = (lo + hi) / 2;
    const b = box(k);
    if (b.x1 - b.x0 <= w - pad && b.y1 - b.y0 <= h - pad) lo = k;
    else hi = k;
  }
  const b = box(lo);
  return { x: (w - b.x0 - b.x1) / 2, y: (h - b.y0 - b.y1) / 2, k: lo };
}

const ZOOM: [number, number] = [0.2, 4];

// Zooms by a factor around a point of the box, which stays where it is.
export function zoomAt(v: View, factor: number, px: number, py: number): View {
  const k = Math.max(ZOOM[0], Math.min(ZOOM[1], v.k * factor));
  return { k, x: px - ((px - v.x) * k) / v.k, y: py - ((py - v.y) * k) / v.k };
}

// The node meant by a press at a point of the box: the one whose dot is
// there, else the closest one within `reach` screen pixels.
export function nearest(
  nodes: Node[],
  v: View,
  px: number,
  py: number,
  reach: number,
  compact = false,
): Node | undefined {
  let best: Node | undefined;
  let least = Infinity;
  let onDot = false;
  for (const n of nodes) {
    const d = Math.hypot(v.x + n.x! * v.k - px, v.y + n.y! * v.k - py);
    const on = d <= drawnRadius(n, v.k, compact) * v.k;
    if (!on && (onDot || d > reach)) continue;
    if (d < least || (on && !onDot)) {
      best = n;
      least = d;
      onDot = on;
    }
  }
  return best;
}

// Which titles to draw at zoom `k`, `size` screen pixels high, so that none
// covers another: the first ones in the list win.
export function placeTitles(
  titles: { node: Node; text: string }[],
  k: number,
  size: number,
  compact = false,
): Set<string> {
  const placed = new Set<string>();
  // Taken spans by line of the screen, so each title meets few others.
  const lines = new Map<number, { y: number; x0: number; x1: number }[]>();
  const high = size * 1.2;
  for (const { node, text } of titles) {
    const x = node.x! * k;
    const y = (node.y! - drawnRadius(node, k, compact)) * k;
    const half = titleReach(text, size);
    const line = Math.floor(y / high);
    const free = [line - 1, line, line + 1].every((l) =>
      (lines.get(l) ?? []).every(
        (t) =>
          Math.abs(t.y - y) >= high || t.x1 <= x - half || t.x0 >= x + half,
      ),
    );
    if (!free) continue;
    placed.add(node.id);
    const taken = lines.get(line) ?? [];
    taken.push({ y, x0: x - half, x1: x + half });
    lines.set(line, taken);
  }
  return placed;
}
