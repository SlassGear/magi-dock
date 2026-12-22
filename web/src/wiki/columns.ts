// The widths of the wiki's side columns: the page list, what is about the
// page, and the page read beside the graph. Set by the user, kept in this
// browser, and fitted into the room the wiki has, which leaves out the main
// sidebar.
import { storageKey } from "../lib/base";

export type Column = "tree" | "rail" | "graph";
export type Widths = Record<Column, number>;

export const DEFAULTS: Widths = { tree: 240, rail: 300, graph: 340 };
export const LIMITS: Record<Column, [number, number]> = {
  tree: [180, 480],
  rail: [240, 640],
  graph: [240, 800],
};
export const MIN_PAGE = 420;
export const MIN_GRAPH = 320;
const KEY = "workbench-wiki-widths";

const limit = (c: Column, v: number) =>
  Math.min(LIMITS[c][1], Math.max(LIMITS[c][0], Math.round(v)));

export type Fitted = Widths & {
  // No room for what is about the page: it opens over the page instead.
  over: boolean;
  // No room beside the graph: the page read there goes under it.
  stacked: boolean;
};

// Fits the widths the user chose into `room`. The page keeps MIN_PAGE: what
// is about it gives way first, then the list, then what is about it goes.
export function fitColumns(w: Widths, room: number): Fitted {
  let tree = limit("tree", w.tree);
  const spare = room - MIN_PAGE;
  const over = spare < LIMITS.tree[0] + LIMITS.rail[0];
  tree = Math.min(
    tree,
    Math.max(LIMITS.tree[0], over ? spare : spare - LIMITS.rail[0]),
  );
  const beside = room - MIN_GRAPH;
  return {
    tree,
    rail: over ? DEFAULTS.rail : Math.min(limit("rail", w.rail), spare - tree),
    graph: Math.min(limit("graph", w.graph), Math.max(LIMITS.graph[0], beside)),
    over,
    stacked: beside < LIMITS.graph[0],
  };
}

// The widths to keep once a column was set to `asked`: what that came to, so
// the next drag starts from what is seen. Where the room lets nothing change,
// what the user chose before stays.
export function chooseColumn(
  w: Widths,
  c: Column,
  asked: number,
  room: number,
): Widths {
  const got = fitColumns({ ...w, [c]: asked }, room)[c];
  return got === fitColumns(w, room)[c] ? w : { ...w, [c]: got };
}

export function loadColumns(): Widths {
  let v: Partial<Record<Column, unknown>> = {};
  try {
    v = JSON.parse(localStorage.getItem(storageKey(KEY)) || "{}") ?? {};
  } catch {}
  const of = (c: Column) => limit(c, Number(v[c]) || DEFAULTS[c]);
  return { tree: of("tree"), rail: of("rail"), graph: of("graph") };
}

export function saveColumns(w: Widths) {
  try {
    localStorage.setItem(storageKey(KEY), JSON.stringify(w));
  } catch {}
}
