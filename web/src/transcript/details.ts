import type { Block } from "./model";
import type { AskState } from "./questions";
import { firstLine, toolTitle } from "./summarize";

// The conversation without its details (docs/architecture.md#conversation-details):
// what the user wrote, the replies and what needs the user stay; the work
// in between (thinking, tools, replies on the way) folds into one row that
// says how far it is, and shows the same rows as ever when opened.

export type Work = {
  key: string;
  members: Block[];
  // The turn is still at it.
  live: boolean;
  interrupted: boolean;
  // Tool calls: what a person would call steps.
  steps: number;
  // How long the turn took, when its records say.
  durationMs?: number;
};

// One row of the timeline: a block, or the row of folded work (whose
// members follow as rows of their own while it is open).
export type Item = {
  key: string;
  kind: string;
  block?: Block;
  work?: Work;
};

type Options = {
  running: boolean;
  asks: Map<string, AskState>;
  planKey?: string;
  isOpen: (w: Work) => boolean;
};

const isReply = (b: Block) =>
  b.kind === "assistant" && !b.cutOff && !b.questions?.length && !!b.text;

const quiet = (b: Block) => b.kind === "notice" || b.kind === "turn";

// A background task's end or another session's message wakes an agent whose
// turn was over; what it said before stays said.
const wakes = (b: Block) =>
  b.kind === "notice" && (b.label === "task" || !!b.from);

// Turns, as far as the records tell them apart: from a message, after the
// end Codex records, and where something else woke the agent.
function turns(rows: Block[]): Block[][] {
  const out: Block[][] = [];
  let turn: Block[] = [];
  let ended = false;
  let last: Block | undefined;
  for (const b of rows) {
    if (
      turn.length &&
      (b.kind === "user" ||
        (ended && b.kind !== "notice" && b.kind !== "error") ||
        (wakes(b) && !!last && isReply(last) && !last.streaming))
    ) {
      out.push(turn);
      turn = [];
      ended = false;
    }
    turn.push(b);
    if (b.kind === "turn") ended = true;
    if (!quiet(b)) last = b;
  }
  if (turn.length) out.push(turn);
  return out;
}

// The turn's reply: its last one. While the turn runs only a reply nothing
// follows yet counts: once a step does, it was said on the way.
function replies(turn: Block[], live: boolean): Set<Block> {
  const out = new Set<Block>();
  let i = turn.length - 1;
  while (i >= 0 && (live ? quiet(turn[i]) : !isReply(turn[i]))) i--;
  for (; i >= 0 && isReply(turn[i]); i--) out.add(turn[i]);
  return out;
}

// What stays in sight whatever the turn did.
function stays(b: Block, before: Block | undefined, o: Options): boolean {
  if (b.key === o.planKey) return true;
  switch (b.kind) {
    case "user":
    case "error":
      return true;
    case "assistant":
      return !!b.questions?.length && o.asks.has(b.key);
    case "tool": {
      // Claude's question, once its card under the timeline is gone.
      const ask = o.asks.get(b.key);
      return !!ask && ask.status !== "pending";
    }
    case "notice":
      return (
        b.tone === "warn" ||
        (!!b.from && b.label !== "subagent") ||
        // What a command the user ran printed.
        (!!b.markdown && !b.from) ||
        (before?.kind === "user" && /^[/!]/.test(before.text ?? ""))
      );
    default:
      return false;
  }
}

function took(turn: Block[]): number | undefined {
  const own = turn.find((b) => b.kind === "turn")?.durationMs;
  if (own !== undefined) return own;
  const times = turn
    .map((b) => (b.time ? Date.parse(b.time) : NaN))
    .filter((t) => !Number.isNaN(t));
  return times.length > 1 ? times[times.length - 1] - times[0] : undefined;
}

export function withoutDetails(rows: Block[], o: Options): Item[] {
  const items: Item[] = [];
  const all = turns(rows);
  all.forEach((turn, n) => {
    const live =
      o.running && n === all.length - 1 && !turn.some((b) => b.kind === "turn");
    const reply = replies(turn, live);
    const interrupted = turn.some(
      (b) =>
        (b.kind === "turn" && b.text === "interrupted") ||
        (b.kind === "notice" && b.text === "Interrupted by user"),
    );
    const groups: (Block | Block[])[] = [];
    turn.forEach((b, i) => {
      if (b.kind === "turn" || reply.has(b) || stays(b, turn[i - 1], o))
        return groups.push(b);
      const last = groups[groups.length - 1];
      if (Array.isArray(last)) last.push(b);
      else groups.push([b]);
    });
    const durationMs = live ? undefined : took(turn);
    let first = true;
    let opened = false;
    groups.forEach((g, i) => {
      if (!Array.isArray(g)) {
        // "Worked for" is on the folded row.
        if (g.kind !== "turn" || opened)
          items.push({ key: g.key, kind: g.kind, block: g });
        return;
      }
      // A single notice is as short as the row that would fold it.
      if (g.length === 1 && g[0].kind === "notice") {
        items.push({ key: g[0].key, kind: "notice", block: g[0] });
        return;
      }
      const work: Work = {
        key: "work:" + g[0].key,
        members: g,
        live: live && !groups.slice(i + 1).some(Array.isArray),
        interrupted: first && interrupted,
        steps: g.filter((b) => b.kind === "tool").length,
        durationMs: first ? durationMs : undefined,
      };
      first = false;
      items.push({ key: work.key, kind: "work", work });
      if (!o.isOpen(work)) return;
      opened = true;
      for (const b of g) items.push({ key: b.key, kind: b.kind, block: b });
    });
  });
  return items;
}

// The row a block is in: its own, or the folded work that holds it.
export function itemOf(items: Item[], key: string): number {
  const own = items.findIndex((i) => i.block?.key === key);
  return own >= 0
    ? own
    : items.findIndex((i) => i.work?.members.some((b) => b.key === key));
}

// How far folded work is: the last thing said on the way, and the step
// that runs now.
export function progress(
  w: Work,
  cwd?: string,
): { said: string; step: string } {
  let said = "";
  let step = "";
  for (let i = w.members.length - 1; i >= 0 && !(said && step); i--) {
    const b = w.members[i];
    if (!said && b.kind === "assistant" && b.text) said = firstLine(b.text);
    if (!step && b.tool?.status === "running") {
      const t = toolTitle(b.tool, b.cwd ?? cwd);
      step = t.arg ? `${t.name}(${t.arg})` : t.name;
    }
  }
  return { said, step };
}
