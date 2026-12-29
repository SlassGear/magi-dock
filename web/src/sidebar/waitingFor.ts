import { needsYou } from "../attention";
import type { RunningRun } from "../routines/waiting";
import { LIST_SHOWN, limited } from "./limit";
import { activityOf, urgency, type Node } from "./tree";

// What waits for the user at an assistant (its sidebar row): its sessions
// (and their subsessions) that need the user, its routine runs waiting
// for approval, and its routines' reports not yet seen, as one count with a
// hover text that says what they are. The row shows the same bell for all.
export function waitingFor(
  nodes: Node[],
  runs: number,
  reports = 0,
): { count: number; title: string } {
  const kinds = new Map<string, number>();
  const visit = (n: Node) => {
    if (needsYou(n.session))
      kinds.set(
        n.session.attention!,
        (kinds.get(n.session.attention!) ?? 0) + 1,
      );
    n.children.forEach(visit);
  };
  nodes.forEach(visit);
  const parts = ["question", "approval", "plan"]
    .filter((k) => kinds.get(k))
    .map((k) => `${kinds.get(k)} ${k}${kinds.get(k)! > 1 ? "s" : ""}`);
  if (runs) parts.push(`${runs} routine run${runs > 1 ? "s" : ""}`);
  if (reports) parts.push(`${reports} report${reports > 1 ? "s" : ""}`);
  const count = [...kinds.values()].reduce((a, b) => a + b, 0) + runs + reports;
  return { count, title: count ? `Waiting for you: ${parts.join(", ")}` : "" };
}

// The assistants' rows as the sidebar lists them, and what the Assistants
// heading counts: exactly what their bells add up to, so its "needs you"
// always points at a row. Moss is first, then the pinned ones, then the
// rest; among each, those that need the user and those at work lead, then
// pin order or the newest activity. The list folds as every list does
// (limit.tsx); assistants turned off are last and wait behind Show more.
export function assistantRows<
  A extends {
    dir: string;
    path: string;
    name?: string;
    enabled?: boolean;
    ready?: boolean;
    error?: string;
  },
>(
  assistants: A[],
  nodes: Node[],
  runs: Record<
    string,
    { count: number; reports?: unknown[]; running?: RunningRun[] } | undefined
  >,
  opts: {
    pinned?: string[];
    limit?: number;
    // Listed past the limit: the assistant open now, and those in use in
    // the sidebar (unfolded, if it has sessions, or with an open menu).
    keep?: (dir: string, sessions: number) => boolean;
    // The search: nodes holds its matches.
    query?: string;
  } = {},
) {
  const { pinned = [], limit = LIST_SHOWN, keep, query = "" } = opts;
  const rows = assistants.map((assistant) => {
    const own = nodes.filter((n) => n.session.cwd === assistant.path);
    const count = runs[assistant.dir]?.count ?? 0;
    const reports = runs[assistant.dir]?.reports?.length ?? 0;
    const wait = waitingFor(own, count, reports);
    // Its routine runs under way: the row shows them as running.
    const running = runs[assistant.dir]?.running ?? [];
    const pin = pinned.indexOf(assistant.dir);
    const off = assistant.enabled === false && !wait.count;
    return {
      assistant,
      nodes: own,
      runs: count,
      reports,
      wait,
      running,
      off,
      pin,
      place: assistant.dir === "main" ? 0 : off ? 3 : pin >= 0 ? 1 : 2,
      urgency: wait.count
        ? 0
        : running.length || own.some((n) => urgency(n) < 2)
          ? 1
          : 2,
      latest: own.reduce((v, n) => (activityOf(n) > v ? activityOf(n) : v), ""),
    };
  });
  rows.sort(
    (a, b) =>
      a.place - b.place ||
      a.urgency - b.urgency ||
      (a.place === 1 ? a.pin - b.pin : b.latest.localeCompare(a.latest)),
  );
  const on = rows.filter((r) => !r.off);
  // How many the folded list starts with: never one that is turned off.
  const first = Math.min(on.length, LIST_SHOWN);
  const keeps = (r: (typeof rows)[number]) =>
    // Its sessions are not under Active: its work shows here alone.
    (!r.off && r.urgency < 2) ||
    !!r.assistant.error ||
    // New: its row says that it wants setting up.
    (!r.off && r.assistant.ready === false && !r.nodes.length) ||
    !!keep?.(r.assistant.dir, r.nodes.length);
  const tokens = query.toLowerCase().split(/\s+/).filter(Boolean);
  const named = ({ name = "", dir }: A) =>
    tokens.every((t) => `${name} ${dir}`.toLowerCase().includes(t));
  const listed = tokens.length
    ? rows.filter(
        (r) => !r.off || r.nodes.length > 0 || named(r.assistant) || keeps(r),
      )
    : limited(rows, limit > LIST_SHOWN ? limit : first, keeps);
  return {
    listed,
    waiting: listed.reduce((n, r) => n + r.wait.count, 0),
    total: rows.length,
    first,
  };
}
