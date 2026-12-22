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

// Theme colors for groups: the terminal palette every theme defines, so the
// graph follows the theme without colors of its own.
const SWATCHES = [4, 2, 3, 5, 6, 1, 12, 10, 11, 13, 14, 9];
export const groupColor = (i: number) =>
  `var(--ansi-${SWATCHES[i % SWATCHES.length]})`;

export type View = { x: number; y: number; k: number };

// The view that shows every node (and room for its title) in a w × h box.
export function fit(nodes: Node[], w: number, h: number, pad = 40): View {
  if (!nodes.length || !w || !h) return { x: w / 2, y: h / 2, k: 1 };
  let x0 = Infinity,
    x1 = -Infinity,
    y0 = Infinity,
    y1 = -Infinity;
  for (const n of nodes) {
    x0 = Math.min(x0, n.x!);
    x1 = Math.max(x1, n.x!);
    y0 = Math.min(y0, n.y!);
    y1 = Math.max(y1, n.y!);
  }
  // Titles reach sideways and above.
  x0 -= 60;
  x1 += 60;
  y0 -= 24;
  y1 += 12;
  const k = Math.max(
    0.2,
    Math.min(2, (w - pad) / (x1 - x0), (h - pad) / (y1 - y0)),
  );
  return { x: w / 2 - (k * (x0 + x1)) / 2, y: h / 2 - (k * (y0 + y1)) / 2, k };
}
