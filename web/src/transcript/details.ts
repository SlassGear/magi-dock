import type { Block } from "./model";
import type { AskState } from "./questions";
import { firstLine, toolTitle } from "./summarize";

// How much of a conversation shows (docs/architecture.md#conversation-details).
// What the user wrote, the replies and what needs the user always do.
// - replies: the work in between (thinking, tools, what the agent says on
//   the way) folds into one row that says how far it is.
// - messages: whatever the agent says shows; the thinking and tools between
//   its texts fold, each stretch into a row of its own.
// - everything: nothing folds.
// An opened row shows the same rows as "everything".
export type Detail = "replies" | "messages" | "everything";

export type Work = {
  key: string;
  members: Block[];
  // The row before it, which stays while a streamed member gets the key of
  // its record.
  after?: string;
  // The turn is still at it.
  live: boolean;
  interrupted: boolean;
  // Tool calls: what a person would call steps.
  steps: number;
  // How long it took, when the records say: the turn, or among the agent's
  // texts this stretch of it.
  durationMs?: number;
  // When this stretch began, and whether the turn began before it.
  since?: number;
  later?: boolean;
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
  level: Exclude<Detail, "everything">;
  running: boolean;
  asks: Map<string, AskState>;
  planKey?: string;
  isOpen: (w: Work) => boolean;
};

const isReply = (b: Block) =>
  b.kind === "assistant" && !b.cutOff && !b.questions?.length && !!b.text;

// Antigravity's questions are a plain tool call, answered in a card under the
// timeline; no AskState follows them.
// Claude's plan is a tool call that waits for the user the same way.
const waitsForUser = (b: Block) =>
  b.tool?.name === "ask_question" || b.tool?.name === "ExitPlanMode";

// A subagent's report: part of the work, however long.
const report = (b: Block) => b.kind === "notice" && b.label === "subagent";

const stopped = (b: Block) =>
  b.kind === "notice" && b.text === "Interrupted by user";

// What a Codex turn changed so far. It and the turn's list of steps move to
// the end each time they change.
const isChanges = (b: Block) => b.tool?.nativeType === "turnDiff";
const moves = (b: Block) => isChanges(b) || (b.kind === "plan" && !!b.steps);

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
        (wakes(b) &&
          !!last &&
          (stopped(last) || (isReply(last) && !last.streaming))))
    ) {
      out.push(turn);
      turn = [];
      ended = false;
    }
    turn.push(b);
    if (b.kind === "turn") ended = true;
    if (!quiet(b) || stopped(b)) last = b;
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
  // What /diff answered.
  if (b.key === o.planKey || b.tool?.nativeType === "gitDiff") return true;
  if (o.level === "messages") {
    // Not a list of steps, which an agent keeps up to date as it works.
    if (b.text && (b.kind === "assistant" || (b.kind === "plan" && !b.steps)))
      return true;
    if (waitsForUser(b)) return b.tool?.status !== "running";
  }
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
  const times = turn.map(ended).filter((t) => !Number.isNaN(t));
  // Both ends must be known: a history without times keeps those the page
  // saw live, which may be a few tool calls in the middle.
  const known = [turn[0], [...turn].reverse().find((b) => !quiet(b))].every(
    (b) => !b || !Number.isNaN(ended(b)),
  );
  return known && times.length > 1
    ? times[times.length - 1] - times[0]
    : undefined;
}

const ended = (b?: Block) => (b?.time ? Date.parse(b.time) : NaN);
const started = (b?: Block) => (b?.began ? Date.parse(b.began) : ended(b));

// When the stretch of work from turn[from] began: at the row before it, or,
// after a question, at its own first record, since the user took their time.
function began(turn: Block[], from: number, o: Options): number {
  const before = turn[from - 1];
  const start =
    before && !o.asks.has(before.key) && !waitsForUser(before)
      ? ended(before)
      : NaN;
  // What a notice begins came after a wait, not after the row before.
  return Number.isNaN(start) || turn[from].kind === "notice"
    ? started(turn[from])
    : start;
}

export function withoutDetails(rows: Block[], o: Options): Item[] {
  const items: Item[] = [];
  const all = turns(rows);
  // The turn at work: a message sent into it starts a new one only once the
  // agent does something after it.
  let at = all.length - 1;
  while (
    at > 0 &&
    all[at][0].steered &&
    all[at].every((b, i) => !i || quiet(b))
  )
    at--;
  all.forEach((turn, n) => {
    const live = o.running && n === at && !turn.some((b) => b.kind === "turn");
    const reply = replies(turn, live);
    const interrupted = turn.some(
      (b) => (b.kind === "turn" && b.text === "interrupted") || stopped(b),
    );
    const groups: (Block | Block[])[] = [];
    turn.forEach((b, i) => {
      // The files a finished Codex turn changed, listed at its end.
      const changes = o.level === "messages" && !live && isChanges(b);
      if (
        b.kind === "turn" ||
        reply.has(b) ||
        changes ||
        stays(b, turn[i - 1], o)
      )
        return groups.push(b);
      const last = groups[groups.length - 1];
      if (Array.isArray(last)) last.push(b);
      else groups.push([b]);
    });
    const messages = o.level === "messages";
    // A single notice is as short as the row that would fold it, and notices
    // alone are no stretch of work.
    const folded = (g: Block | Block[]) =>
      Array.isArray(g) &&
      !(
        (messages ? !g.some(report) : g.length === 1) &&
        g.every((b) => b.kind === "notice")
      );
    const durationMs = live ? undefined : took(turn);
    // Whether only notices, errors and what the turn changed follow a
    // group.
    const trails = (i: number) =>
      groups
        .slice(i + 1)
        .every(
          (g) =>
            !folded(g) &&
            [g]
              .flat()
              .every((b) => quiet(b) || b.kind === "error" || isChanges(b)),
        );
    let first = true;
    // Whether the turn's own row ("Worked for") shows: with `messages` each
    // folded row is about its own stretch only; else the time is on the one
    // that holds the work.
    let opened = messages;
    groups.forEach((g, i) => {
      if (!Array.isArray(g)) {
        // "Worked for" is on the folded row.
        if (g.kind !== "turn" || opened)
          items.push({ key: g.key, kind: g.kind, block: g });
        return;
      }
      if (!folded(g)) {
        for (const b of g) items.push({ key: b.key, kind: b.kind, block: b });
        return;
      }
      const work: Work = {
        key: "work:" + g[0].key,
        members: g,
        after: turn[turn.indexOf(g[0]) - 1]?.key,
        live:
          live && (messages ? trails(i) : !groups.slice(i + 1).some(folded)),
        interrupted: interrupted && (messages ? trails(i) : first),
        steps: g.filter((b) => b.kind === "tool").length,
        durationMs: first ? durationMs : undefined,
      };
      if (messages) {
        const from = turn.indexOf(g[0]);
        const start = began(turn, from, o);
        // A message sent into the turn cut it in two here.
        const sent = all[n + 1]?.[0];
        const next =
          turn[from + g.length] ?? (sent?.steered ? sent : undefined);
        const stop = g.find(stopped);
        const end = stop
          ? ended(stop)
          : next
            ? started(next)
            : ended(g[g.length - 1]);
        work.since = Number.isNaN(start) ? undefined : start;
        work.later = from !== 1;
        work.durationMs =
          work.live || Number.isNaN(end - start)
            ? undefined
            : Math.max(0, end - start);
      }
      first = false;
      items.push({ key: work.key, kind: "work", work });
      if (!o.isOpen(work)) return;
      opened = true;
      for (const b of g) items.push({ key: b.key, kind: b.kind, block: b });
    });
  });
  return items;
}

// What tells folded work the user opened: its blocks, whichever still have
// their keys, and the row before it.
export function marksOf(w: Work): string[] {
  const own = w.members.filter((b) => !moves(b)).map((b) => b.key);
  if (w.after) own.push("after:" + w.after);
  return own.length ? own : w.members.map((b) => b.key);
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
